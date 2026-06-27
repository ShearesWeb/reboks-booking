package notify

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sync"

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
		return "", err
	}
	return v.(string), nil
}

// ocrSolve fetches the live image and recognizes it. A transport/API error
// escalates to humans immediately (don't burn rounds on a dead API).
func (s *ocrSolver) ocrSolve(ctx context.Context) (string, error) {
	img, err := s.fetchImage()
	if err != nil {
		return "", err
	}
	code, err := s.ocr.Recognize(ctx, img)
	if err != nil {
		s.mu.Lock()
		s.humanMode = true
		s.mu.Unlock()
		return s.humanSolve(ctx)
	}
	s.mu.Lock()
	s.solved = code
	s.mu.Unlock()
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
		caption := "REBOKS captcha — OCR failed, need a human. Reply with the code."
		for _, id := range s.fallbackIDs {
			// Non-fatal: a recipient who never /started the bot errors; others still receive it.
			_ = s.tg.SendPhotoTo(id, img, caption)
		}
	}
	code, err := s.tg.AwaitReplyFrom(ctx, captchaReplyTimeout, s.fallbackIDs)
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
	if s.solved == code {
		s.solved = ""
		s.lastImageHash = ""
		s.attempts++
		if s.attempts >= s.ocrMax {
			s.humanMode = true
		}
	}
	s.mu.Unlock()
}

// Confirm echoes acceptance only for a human-provided code (OCR successes stay
// silent — no Telegram noise on the happy path).
func (s *ocrSolver) Confirm(code string) {
	s.mu.Lock()
	notify := s.humanCode == code
	if notify {
		s.humanCode = ""
	}
	s.mu.Unlock()
	if notify {
		_ = s.tg.SendMessage(`✅ Captcha accepted — "<code>` + escapeHTML(code) + `</code>" worked.`)
	}
}
