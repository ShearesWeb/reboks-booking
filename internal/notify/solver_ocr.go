package notify

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

// OCRRecognizer is the subset of *OCRClient the solver depends on (fakeable).
type OCRRecognizer interface {
	Recognize(ctx context.Context, img []byte) (string, error)
}

// ocrSolver solves the captcha with OCR first and escalates to human Telegram
// DMs after ocrMax reboks rejections. It implements CaptchaSolver.
type ocrSolver struct {
	ocr         OCRRecognizer
	fetchImage  func() ([]byte, error)
	tg          *Telegram
	fallbackIDs []string
	ocrMax      int

	sf singleflight.Group
	mu sync.Mutex

	solved        string
	lastImageHash string
	attempts      int
	humanMode     bool
	humanCode     string
}

// NewOCRSolver builds the OCR-first solver. ocrMax is the number of OCR attempts
// (reboks rejections) before the human DM fallback; values < 1 are clamped to 1.
func NewOCRSolver(ocr OCRRecognizer, fetchImage func() ([]byte, error), tg *Telegram, fallbackIDs []string, ocrMax int) CaptchaSolver {
	if ocrMax < 1 {
		ocrMax = 1
	}
	return &ocrSolver{ocr: ocr, fetchImage: fetchImage, tg: tg, fallbackIDs: fallbackIDs, ocrMax: ocrMax}
}

func (s *ocrSolver) Solve(ctx context.Context) (string, error) {
	for {
		s.mu.Lock()
		if s.solved != "" {
			code := s.solved
			s.mu.Unlock()
			return code, nil
		}
		s.mu.Unlock()

		v, err, _ := s.sf.Do("captcha", func() (any, error) {
			s.mu.Lock()
			if s.solved != "" {
				code := s.solved
				s.mu.Unlock()
				return code, nil
			}
			human := s.humanMode || s.attempts >= s.ocrMax
			s.mu.Unlock()
			if human {
				return s.humanSolve(ctx)
			}
			return s.ocrSolve(ctx)
		})
		if err != nil {
			// The flight runs on the FIRST caller's ctx (see captchaSolver.Solve):
			// a keepalive-owned flight killed by kaCancel() at fire time must not
			// fail a live hot-path waiter — re-run the solve on our own ctx.
			if ctx.Err() == nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
				continue
			}
			return "", err
		}
		return v.(string), nil
	}
}

// ocrSolve fetches the live image and recognizes it. A transport/API error
// escalates to humans immediately (don't burn rounds on a dead API) — except a
// context cancellation, which is the CALLER dying (the pre-warm keepalive
// aborted at fire time), not the OCR API: latching humanMode there would
// permanently disable OCR for the whole 9:00 run.
func (s *ocrSolver) ocrSolve(ctx context.Context) (string, error) {
	tFetch := time.Now()
	img, err := s.fetchImage()
	fetchMs := time.Since(tFetch).Milliseconds()
	if err != nil {
		return "", err
	}
	tOCR := time.Now()
	code, err := s.ocr.Recognize(ctx, img)
	ocrMs := time.Since(tOCR).Milliseconds()
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return "", err
	}
	if err != nil {
		log.Printf("captcha: OCR request failed (%v) — handing off to humans (channel + DMs)", err)
		s.mu.Lock()
		s.humanMode = true
		s.mu.Unlock()
		return s.humanSolve(ctx)
	}
	s.mu.Lock()
	s.solved = code
	attempt, max := s.attempts+1, s.ocrMax
	s.mu.Unlock()
	// TIMING: fetch = captcha-image download (competes for the throttled request
	// budget), ocr = OCR.space API latency. Splits the fire-time captcha cost so
	// we can see whether the ~7s solve is image-download starvation or OCR.
	log.Printf("captcha: OCR attempt %d/%d read %q (fetch=%dms ocr=%dms)", attempt, max, code, fetchMs, ocrMs)
	return code, nil
}

// humanSolve DMs the captcha image to each fallback recipient (deduped by image
// hash) and waits for the first reply from any of them.
func (s *ocrSolver) humanSolve(ctx context.Context) (string, error) {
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
		log.Printf("captcha: posting captcha to channel + %d DM recipient(s) for human solve", len(s.fallbackIDs))
		caption := "REBOKS captcha — OCR failed, need a human. Reply with the code."
		delivered := 0
		// Post to the channel so anyone online can answer (the old behavior)...
		if err := s.tg.SendPhoto(img, caption); err == nil {
			delivered++
		} else {
			log.Printf("captcha: channel photo send failed: %v", err)
		}
		// ...and DM the configured fallback recipients too. Non-fatal per
		// recipient: one who never /started the bot errors; the others (and the
		// channel) still get it.
		for _, id := range s.fallbackIDs {
			if err := s.tg.SendPhotoTo(id, img, caption); err == nil {
				delivered++
			} else {
				log.Printf("captcha: DM photo send to %s failed: %v", id, err)
			}
		}
		if delivered == 0 {
			// Nobody received the photo — waiting 120s for a reply to an
			// undelivered image is pure loss. Re-arm the dedup so the next
			// attempt re-sends.
			s.mu.Lock()
			s.lastImageHash = ""
			s.mu.Unlock()
			return "", fmt.Errorf("captcha photo delivery failed to channel and all %d DM recipient(s)", len(s.fallbackIDs))
		}
	}
	// Accept the human code from the channel/linked chat OR any fallback DM.
	code, err := s.tg.AwaitReplyChannelOr(ctx, captchaReplyTimeout, s.fallbackIDs)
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
	return code, nil
}

// Invalidate counts one reboks rejection of the currently-cached code (the
// `s.solved == code` guard dedups concurrent burst rejections of the same code).
// At ocrMax rejections it flips to human mode.
func (s *ocrSolver) Invalidate(code string) {
	s.mu.Lock()
	var rejected, exhausted, humanReject bool
	var attempts, max int
	if s.solved == code {
		wasHuman := s.humanMode
		s.solved = ""
		s.lastImageHash = ""
		s.attempts++
		attempts, max = s.attempts, s.ocrMax
		switch {
		case wasHuman:
			humanReject = true
		case s.attempts >= s.ocrMax:
			s.humanMode = true
			rejected, exhausted = true, true
		default:
			rejected = true
		}
	}
	s.mu.Unlock()

	switch {
	case humanReject:
		log.Printf("captcha: human code %q rejected", code)
	case rejected:
		log.Printf("captcha: OCR code %q rejected (%d/%d attempts used)", code, attempts, max)
		if exhausted {
			log.Printf("captcha: OCR exhausted %d attempts — handing off to humans (channel + DMs)", max)
		}
	}
}

// Confirm logs acceptance (distinguishing OCR vs human) and echoes a Telegram
// message only for a human-provided code (OCR successes stay silent on Telegram
// — no group noise on the happy path; the log line is the observability signal).
// It also evicts the accepted code (a later captcha page is a NEW challenge the
// stale code can never satisfy) and resets the OCR rejection budget: attempts
// count consecutive failures against ONE challenge, and letting them accumulate
// across cleared challenges would eventually latch permanent human mode even
// though OCR keeps working.
func (s *ocrSolver) Confirm(code string) {
	s.mu.Lock()
	if s.solved == code {
		s.solved = ""
		s.lastImageHash = ""
	}
	s.attempts = 0
	isHuman := s.humanCode == code
	if isHuman {
		s.humanCode = ""
	}
	s.mu.Unlock()

	source := "OCR"
	if isHuman {
		source = "human"
	}
	log.Printf("captcha: code %q accepted (%s)", code, source)
	if isHuman {
		_ = s.tg.SendMessage(`✅ Captcha accepted — "<code>` + escapeHTML(code) + `</code>" worked.`)
	}
}
