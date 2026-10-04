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

// OCRTier is one recognizer in the cascade, with its own attempt budget
// (reboks rejections) before the solver advances to the next tier.
type OCRTier struct {
	Name string
	R    OCRRecognizer
	Max  int
}

// ocrSolver solves the captcha by walking an ordered cascade of OCR tiers and
// escalates to human Telegram DMs once every tier is exhausted. Implements CaptchaSolver.
type ocrSolver struct {
	tiers       []OCRTier
	fetchImage  func() ([]byte, error)
	tg          *Telegram
	fallbackIDs []string

	sf singleflight.Group
	mu sync.Mutex

	solved        string
	lastImageHash string
	tierIdx       int // current tier; >= len(tiers) means OCR exhausted -> human
	attempts      int // rejections within the current tier
	// solvedTier is the tier that produced the cached code (a second opinion
	// comes from a tier other than tierIdx), so a rejection is charged to the
	// reader that was actually wrong.
	solvedTier int
	// rejects counts rejections per tier during the current challenge; a tier
	// at its Max is skipped, whether it got there as primary or second opinion.
	rejects   []int
	humanMode bool
	humanCode string
	// triedBy records, per image fingerprint, which tiers have already read that
	// exact picture during the current challenge. A deterministic reader given the
	// same picture returns the same code, so once it has been rejected there is no
	// point asking that reader again. Reset on Confirm.
	triedBy map[string]map[int]bool
}

// ErrSameImage means every OCR reader has already read, and had rejected, this
// exact captcha picture. Re-reading it cannot help; the caller should fetch a new
// challenge (reload the search page) and solve again.
var ErrSameImage = errors.New("captcha: every reader already failed on this exact image")

// imageFingerprint is a short, stable id for a captcha picture, for logs and for
// spotting that REBOKS served the same picture again.
func imageFingerprint(img []byte) string {
	sum := sha256.Sum256(img)
	return hex.EncodeToString(sum[:])[:8]
}

// NewOCRSolver builds the cascade solver. Each tier's Max is clamped to >= 1.
func NewOCRSolver(tiers []OCRTier, fetchImage func() ([]byte, error), tg *Telegram, fallbackIDs []string) CaptchaSolver {
	for i := range tiers {
		if tiers[i].Max < 1 {
			tiers[i].Max = 1
		}
	}
	return &ocrSolver{tiers: tiers, fetchImage: fetchImage, tg: tg, fallbackIDs: fallbackIDs}
}

// TotalOCRAttempts is the summed tier budget, used to size the booking submit cap.
func (s *ocrSolver) TotalOCRAttempts() int {
	n := 0
	for _, t := range s.tiers {
		n += t.Max
	}
	return n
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
			human := s.humanMode || s.tierIdx >= len(s.tiers)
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

// ocrSolve fetches the live image and walks the tier cascade starting at the
// current tier. A recognizer error advances to the NEXT tier immediately (a
// down sidecar must not burn its whole attempt budget) and retries the SAME
// image — except a context cancellation, which is the CALLER dying (the
// pre-warm keepalive aborted at fire time), not the recognizer: propagating
// it without advancing/latching avoids permanently disabling a tier for the
// whole 9:00 run. Once every tier is exhausted, falls through to humanSolve.
func (s *ocrSolver) ocrSolve(ctx context.Context) (string, error) {
	fetchStart := time.Now()
	img, err := s.fetchImage()
	if err != nil {
		return "", err
	}
	fetchMs := time.Since(fetchStart).Milliseconds()
	fp := imageFingerprint(img)
	for {
		s.mu.Lock()
		if s.tierIdx >= len(s.tiers) {
			s.humanMode = true
			s.mu.Unlock()
			return s.humanSolve(ctx)
		}
		idx := s.tierIdx
		if s.triedBy[fp][idx] {
			// REBOKS served the same picture this reader already got wrong. Ask a
			// reader that has not seen it yet; if none is left, say so.
			alt := -1
			for j := idx + 1; j < len(s.tiers); j++ {
				if !s.triedBy[fp][j] && s.rejectsOf(j) < s.tiers[j].Max {
					alt = j
					break
				}
			}
			if alt < 0 {
				s.mu.Unlock()
				log.Printf("captcha: image %s already failed with every reader — need a new challenge", fp)
				return "", ErrSameImage
			}
			log.Printf("captcha: image %s already failed with %s — second opinion from %s", fp, s.tiers[idx].Name, s.tiers[alt].Name)
			idx = alt
		}
		tier := s.tiers[idx]
		attempt := s.attempts
		primary := idx == s.tierIdx
		s.mu.Unlock()

		recognizeStart := time.Now()
		code, err := tier.R.Recognize(ctx, img)
		recognizeMs := time.Since(recognizeStart).Milliseconds()
		// A cancelled/expired ctx is the CALLER dying (keepalive aborted at fire
		// time), not a bad recognizer — propagate without advancing/latching.
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return "", err
		}
		if err != nil {
			log.Printf("captcha: %s recognizer failed (%v) — advancing to next tier", tier.Name, err)
			s.mu.Lock()
			if primary {
				s.advancePast()
			} else {
				s.markTried(fp, idx) // a failed second opinion counts as tried
			}
			s.mu.Unlock()
			continue // retry the SAME image with the next tier
		}
		s.mu.Lock()
		s.solved = code
		s.solvedTier = idx
		s.markTried(fp, idx)
		s.mu.Unlock()
		label := fmt.Sprintf("attempt %d/%d", attempt+1, tier.Max)
		if !primary {
			label = "second opinion"
		}
		log.Printf("captcha: %s %s read %q (fetch=%dms recognize=%dms img=%s)", tier.Name, label, code, fetchMs, recognizeMs, fp)
		return code, nil
	}
}

// rejectsOf is tier idx's rejection count this challenge. Caller holds s.mu.
func (s *ocrSolver) rejectsOf(idx int) int {
	if idx < len(s.rejects) {
		return s.rejects[idx]
	}
	return 0
}

// advancePast moves the cascade to the next tier that still has budget,
// skipping tiers already spent on second opinions. Caller holds s.mu.
func (s *ocrSolver) advancePast() {
	s.tierIdx++
	for s.tierIdx < len(s.tiers) && s.rejectsOf(s.tierIdx) >= s.tiers[s.tierIdx].Max {
		s.tierIdx++
	}
	s.attempts = s.rejectsOf(s.tierIdx)
}

// markTried records that tier idx has read the picture fp. Caller holds s.mu.
func (s *ocrSolver) markTried(fp string, idx int) {
	if s.triedBy == nil {
		s.triedBy = map[string]map[int]bool{}
	}
	if s.triedBy[fp] == nil {
		s.triedBy[fp] = map[int]bool{}
	}
	s.triedBy[fp][idx] = true
}

// humanSolve DMs the captcha image to each fallback recipient (deduped by image
// hash) and waits for the first reply from any of them.
func (s *ocrSolver) humanSolve(ctx context.Context) (string, error) {
	if s.tg == nil {
		return "", fmt.Errorf("no human fallback configured (nil Telegram)")
	}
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
// At a tier's Max rejections it advances to the next tier; exhausting the last
// tier flips to human mode.
func (s *ocrSolver) Invalidate(code string) {
	s.mu.Lock()
	var humanReject, rejected, advanced, exhausted, secondOpinion bool
	var tierName string
	if s.solved == code {
		s.solved = ""
		s.lastImageHash = ""
		if s.humanMode {
			humanReject = true
		} else {
			t := s.solvedTier
			if t < 0 || t >= len(s.tiers) {
				t = s.tierIdx
			}
			tierName = s.tiers[t].Name
			if len(s.rejects) < len(s.tiers) {
				s.rejects = append(s.rejects, make([]int, len(s.tiers)-len(s.rejects))...)
			}
			s.rejects[t]++
			rejected = true
			if t != s.tierIdx {
				// A second opinion was wrong: charge its own reader, not the
				// primary, which has not read anything new.
				secondOpinion = true
			} else if s.attempts = s.rejects[t]; s.attempts >= s.tiers[t].Max {
				s.advancePast()
				if s.tierIdx >= len(s.tiers) {
					s.humanMode = true
					exhausted = true
				} else {
					advanced = true
				}
			}
		}
	}
	s.mu.Unlock()

	switch {
	case humanReject:
		log.Printf("captcha: human code %q rejected", code)
	case rejected:
		if secondOpinion {
			log.Printf("captcha: %s second-opinion code %q rejected", tierName, code)
		} else {
			log.Printf("captcha: %s code %q rejected", tierName, code)
		}
		if advanced {
			log.Printf("captcha: %s exhausted — advancing to next OCR tier", tierName)
		}
		if exhausted {
			log.Printf("captcha: all OCR tiers exhausted — handing off to humans (channel + DMs)")
		}
	}
}

// Confirm logs acceptance (distinguishing OCR vs human) and echoes a Telegram
// message only for a human-provided code (OCR successes stay silent on Telegram
// — no group noise on the happy path; the log line is the observability signal).
// It also evicts the accepted code (a later captcha page is a NEW challenge the
// stale code can never satisfy) and resets the cascade to tier 0: attempts and
// tierIdx count consecutive failures against ONE challenge, and letting them
// accumulate across cleared challenges would eventually latch permanent human
// mode even though earlier tiers keep working.
func (s *ocrSolver) Confirm(code string) {
	s.mu.Lock()
	if s.solved == code {
		s.solved = ""
		s.lastImageHash = ""
	}
	s.tierIdx = 0
	s.attempts = 0
	s.humanMode = false
	s.triedBy = nil
	s.rejects = nil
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
