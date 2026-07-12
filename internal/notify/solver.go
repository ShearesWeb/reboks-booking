package notify

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

const captchaReplyTimeout = 120 * time.Second

// CaptchaSolver is a sticky single-flight gate over one Telegram round-trip.
type CaptchaSolver interface {
	// Solve returns the captcha code. Concurrent callers join the SAME in-flight
	// solve (one photo, one reply); once solved, the code is cached and handed to
	// every later caller until Invalidate drops it.
	Solve(ctx context.Context) (string, error)
	// Invalidate reports that code was rejected: drop the cached code + image hash
	// so the next Solve re-arms; echo the rejection to the human (once).
	Invalidate(code string)
	// Confirm reports that code cleared the captcha: echo acceptance (once).
	Confirm(code string)
}

type captchaSolver struct {
	tg         *Telegram
	fetchImage func() ([]byte, error)
	sf         singleflight.Group

	mu            sync.Mutex
	solved        string
	lastImageHash string
	humanCode     string
}

// NewCaptchaSolver builds the shared solver. fetchImage returns the current
// captcha PNG bytes (caller fetches from the live page via the reboks client).
func NewCaptchaSolver(t *Telegram, fetchImage func() ([]byte, error)) CaptchaSolver {
	return &captchaSolver{tg: t, fetchImage: fetchImage}
}

func (s *captchaSolver) Solve(ctx context.Context) (string, error) {
	for {
		s.mu.Lock()
		if s.solved != "" {
			code := s.solved
			s.mu.Unlock()
			return code, nil
		}
		s.mu.Unlock()

		v, err, _ := s.sf.Do("captcha", func() (any, error) {
			// Double-check inside the flight: a prior flight may have just solved it.
			s.mu.Lock()
			if s.solved != "" {
				code := s.solved
				s.mu.Unlock()
				return code, nil
			}
			s.mu.Unlock()
			return s.run(ctx)
		})
		if err != nil {
			// The flight runs on the FIRST caller's ctx. If that caller was the
			// pre-warm keepalive, kaCancel() at fire time kills the flight and every
			// joined waiter — including the hot path's solo prime — sees the
			// context error. A waiter whose own ctx is still live must re-run the
			// solve on its ctx, not fail the shot.
			if ctx.Err() == nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
				continue
			}
			return "", err
		}
		return v.(string), nil
	}
}

func (s *captchaSolver) run(ctx context.Context) (string, error) {
	img, err := s.fetchImage()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(img)
	hash := hex.EncodeToString(sum[:])

	s.mu.Lock()
	send := hash != s.lastImageHash
	if send {
		s.lastImageHash = hash
	}
	s.mu.Unlock()

	if send {
		if err := s.tg.SendPhoto(img, "REBOKS captcha — reply with the code"); err != nil {
			return "", err
		}
	}
	code, err := s.tg.AwaitReply(ctx, captchaReplyTimeout)
	if err != nil {
		return "", err
	}
	if code == "" {
		return "", fmt.Errorf("no captcha code received from Telegram within timeout")
	}
	s.mu.Lock()
	s.solved = code
	s.humanCode = code
	s.mu.Unlock()
	// Acknowledge so the human can spot a mistyped code.
	_ = s.tg.SendMessage(`📥 Got captcha code "<code>` + escapeHTML(code) + `</code>" — submitting…`)
	return code, nil
}

func (s *captchaSolver) Invalidate(code string) {
	s.mu.Lock()
	if s.solved == code {
		s.solved = ""
		s.lastImageHash = ""
	}
	notify := s.humanCode == code
	if notify {
		s.humanCode = ""
	}
	s.mu.Unlock()
	if notify {
		_ = s.tg.SendMessage(`❌ Captcha code "<code>` + escapeHTML(code) + `</code>" was rejected — please reply with a new one.`)
	}
}

func (s *captchaSolver) Confirm(code string) {
	s.mu.Lock()
	// The accepted code cleared the session's challenge, so it can never
	// satisfy a LATER captcha page (that page is a new challenge). Evict it so
	// the next Solve re-fetches and re-solves instead of replaying a stale
	// code (a guaranteed rejected round-trip). Concurrent same-challenge
	// callers are unaffected: they already hold the code from Solve.
	if s.solved == code {
		s.solved = ""
		s.lastImageHash = ""
	}
	notify := s.humanCode == code
	if notify {
		s.humanCode = ""
	}
	s.mu.Unlock()
	if notify {
		_ = s.tg.SendMessage(`✅ Captcha accepted — "<code>` + escapeHTML(code) + `</code>" worked.`)
	}
}
