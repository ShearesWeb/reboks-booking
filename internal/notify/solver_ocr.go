package notify

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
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
		log.Printf("captcha: OCR request failed (%v) — escalating to human DM", err)
		s.mu.Lock()
		s.humanMode = true
		s.mu.Unlock()
		return s.humanSolve(ctx)
	}
	s.mu.Lock()
	s.solved = code
	attempt, max := s.attempts+1, s.ocrMax
	s.mu.Unlock()
	log.Printf("captcha: OCR attempt %d/%d read %q", attempt, max, code)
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
		log.Printf("captcha: DMing %d recipient(s) for human captcha solve", len(s.fallbackIDs))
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
			log.Printf("captcha: OCR exhausted %d attempts — falling back to human DM", max)
		}
	}
}

// Confirm logs acceptance (distinguishing OCR vs human) and echoes a Telegram
// message only for a human-provided code (OCR successes stay silent on Telegram
// — no group noise on the happy path; the log line is the observability signal).
func (s *ocrSolver) Confirm(code string) {
	s.mu.Lock()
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
