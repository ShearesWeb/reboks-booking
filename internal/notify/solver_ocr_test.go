package notify

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// captureLog redirects the global logger to a buffer for the duration of the
// test and returns it.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	old := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(old) })
	return &buf
}

// fakeRec returns a scripted sequence of (code, err) per call, cycling the last.
type fakeRec struct {
	name  string
	calls int
	seq   []struct {
		code string
		err  error
	}
}

func (f *fakeRec) Recognize(ctx context.Context, img []byte) (string, error) {
	i := f.calls
	if i >= len(f.seq) {
		i = len(f.seq) - 1
	}
	f.calls++
	return f.seq[i].code, f.seq[i].err
}

func img() ([]byte, error) { return []byte("img"), nil }

// freshImg returns a fetcher that serves a different picture on every call, as
// REBOKS does when each wrong answer is followed by a new challenge. Use it for
// tests about per-reader attempt budgets, which assume every attempt is a new
// captcha (a repeated picture is instead routed to another reader).
func freshImg() func() ([]byte, error) {
	var n int32
	return func() ([]byte, error) {
		return []byte(fmt.Sprintf("img-%d", atomic.AddInt32(&n, 1))), nil
	}
}

// seq is a helper to build a one-element scripted response reused every call.
func seq(code string, err error) []struct {
	code string
	err  error
} {
	return []struct {
		code string
		err  error
	}{{code, err}}
}

// driveUntilAccept runs the solve/submit/invalidate loop, treating `accept` as
// the code REBOKS accepts. Returns the accepted code and the tiers' call counts.
func driveUntilAccept(t *testing.T, s CaptchaSolver, accept string, maxRounds int) string {
	t.Helper()
	for round := 0; round < maxRounds; round++ {
		code, err := s.Solve(context.Background())
		if err != nil {
			t.Fatalf("Solve: %v", err)
		}
		if code == accept {
			s.Confirm(code)
			return code
		}
		s.Invalidate(code) // REBOKS rejected it
	}
	t.Fatalf("no accepted code after %d rounds", maxRounds)
	return ""
}

func TestCascade_PrimaryHitsFirstTry(t *testing.T) {
	svtr := &fakeRec{name: "svtrv2", seq: seq("4ArFq", nil)}
	ocr := &fakeRec{name: "ocrspace", seq: seq("XXXXX", nil)}
	s := NewOCRSolver([]OCRTier{{"svtrv2", svtr, 5}, {"ocrspace", ocr, 5}}, img, nil, nil)
	if got := driveUntilAccept(t, s, "4ArFq", 3); got != "4ArFq" {
		t.Fatalf("got %q", got)
	}
	if ocr.calls != 0 {
		t.Fatalf("ocrspace should be untouched, got %d calls", ocr.calls)
	}
}

func TestCascade_PrimaryWrong5xFallsToSecondary(t *testing.T) {
	svtr := &fakeRec{name: "svtrv2", seq: seq("WRONG", nil)} // always wrong
	ocr := &fakeRec{name: "ocrspace", seq: seq("4ArFq", nil)}
	s := NewOCRSolver([]OCRTier{{"svtrv2", svtr, 5}, {"ocrspace", ocr, 5}}, freshImg(), nil, nil)
	driveUntilAccept(t, s, "4ArFq", 10)
	if svtr.calls != 5 {
		t.Fatalf("svtrv2 should get exactly 5 tries, got %d", svtr.calls)
	}
	if ocr.calls < 1 {
		t.Fatalf("ocrspace should have been reached")
	}
}

func TestCascade_SidecarErrorSkipsToSecondary(t *testing.T) {
	svtr := &fakeRec{name: "svtrv2", seq: seq("", errors.New("conn refused"))} // sidecar down
	ocr := &fakeRec{name: "ocrspace", seq: seq("4ArFq", nil)}
	s := NewOCRSolver([]OCRTier{{"svtrv2", svtr, 5}, {"ocrspace", ocr, 5}}, img, nil, nil)
	code, err := s.Solve(context.Background())
	if err != nil {
		t.Fatalf("Solve: %v", err)
	}
	if code != "4ArFq" {
		t.Fatalf("got %q, want ocrspace answer", code)
	}
	if svtr.calls != 1 {
		t.Fatalf("a sidecar error should skip the tier after ONE call, got %d", svtr.calls)
	}
}

func TestCascade_OptionalSecondaryOmitted(t *testing.T) {
	// OCR_API_KEY absent -> only svtrv2 tier; exhausting it must not panic and
	// (with no tg) must surface as an error rather than a wrong loop.
	svtr := &fakeRec{name: "svtrv2", seq: seq("WRONG", nil)}
	s := NewOCRSolver([]OCRTier{{"svtrv2", svtr, 5}}, img, nil, nil)
	for i := 0; i < 5; i++ {
		code, err := s.Solve(context.Background())
		if err != nil {
			break // acceptable: exhausted -> human path errors with nil tg
		}
		s.Invalidate(code)
	}
	if svtr.calls > 5 {
		t.Fatalf("svtrv2 exceeded its budget: %d calls", svtr.calls)
	}
}

func TestTotalOCRAttempts(t *testing.T) {
	s := NewOCRSolver([]OCRTier{{"a", &fakeRec{}, 5}, {"b", &fakeRec{}, 5}}, img, nil, nil).(interface{ TotalOCRAttempts() int })
	if s.TotalOCRAttempts() != 10 {
		t.Fatalf("want 10, got %d", s.TotalOCRAttempts())
	}
}

// TestOCRSolverHumanSolveNilTelegramErrorsCleanly exercises the nil-tg guard
// directly: once the single tier's budget is exhausted, Solve routes to
// humanSolve, which must error cleanly (not panic on a nil *Telegram).
func TestOCRSolverHumanSolveNilTelegramErrorsCleanly(t *testing.T) {
	rec := &fakeRec{name: "svtrv2", seq: seq("WRONG", nil)}
	s := NewOCRSolver([]OCRTier{{"svtrv2", rec, 1}}, img, nil, nil)

	code, err := s.Solve(context.Background())
	if err != nil {
		t.Fatalf("Solve: %v", err)
	}
	s.Invalidate(code) // tier's only attempt used -> exhausted -> humanMode

	_, err = s.Solve(context.Background())
	if err == nil {
		t.Fatalf("Solve after exhaustion with nil Telegram: want error, got nil")
	}
	if !strings.Contains(err.Error(), "no human fallback configured") {
		t.Fatalf("Solve error = %q, want mention of missing human fallback", err)
	}
}

// newOCRTestTelegram spins up a fake Telegram Bot API server: sendPhoto is
// counted, getUpdates replies with one message carrying replyCode.
func newOCRTestTelegram(t *testing.T, replyCode string) (*Telegram, *int32) {
	var photoCalls int32
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/sendPhoto"):
			atomic.AddInt32(&photoCalls, 1)
			w.Write([]byte(`{"ok":true}`))
		case strings.HasSuffix(r.URL.Path, "/getMe"):
			w.Write([]byte(`{"ok":true,"result":{"id":42}}`))
		case strings.HasSuffix(r.URL.Path, "/getUpdates"):
			if r.URL.Query().Get("offset") == "" {
				w.Write([]byte(`{"result":[]}`))
				return
			}
			fmt.Fprintf(w, `{"result":[{"update_id":7,"message":{"chat":{"id":9001},"text":%q}}]}`, replyCode)
		default:
			w.Write([]byte(`{"ok":true}`))
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	tg := NewTelegram("T", "555", "")
	tg.base = srv.URL
	tg.httpc = srv.Client()
	return tg, &photoCalls
}

// TestOCRSolverSingleFlightOneRecognize ports the pre-cascade singleflight
// guarantee to the new []OCRTier constructor: a burst of concurrent Solve
// calls collapses into exactly one Recognize call.
func TestOCRSolverSingleFlightOneRecognize(t *testing.T) {
	tg, _ := newOCRTestTelegram(t, "UNUSED")
	rec := &fakeRec{name: "ocrspace", seq: seq("OCR1", nil)}
	s := NewOCRSolver([]OCRTier{{"ocrspace", rec, 5}}, img, tg, []string{"9001"})

	const N = 50
	var wg sync.WaitGroup
	wg.Add(N)
	for i := 0; i < N; i++ {
		go func() { defer wg.Done(); s.Solve(context.Background()) }()
	}
	wg.Wait()
	if got := rec.calls; got != 1 {
		t.Fatalf("Recognize called %d times across a burst, want 1 (single-flight + cache)", got)
	}
}

// TestOCRSolverInvalidateBurstCounts documents the dedup guarantee: N concurrent
// Invalidate calls for the same cached code advance the attempt counter exactly
// once (the `s.solved == code` guard), preserved by the cascade rewrite.
// Run with -race.
func TestOCRSolverInvalidateBurstCounts(t *testing.T) {
	s := NewOCRSolver([]OCRTier{{"ocrspace", &fakeRec{seq: seq("BAD", nil)}, 5}}, img, nil, nil).(*ocrSolver)
	s.solved = "BAD"

	const N = 100
	var wg sync.WaitGroup
	wg.Add(N)
	for i := 0; i < N; i++ {
		go func() { defer wg.Done(); s.Invalidate("BAD") }()
	}
	wg.Wait()

	s.mu.Lock()
	got := s.attempts
	s.mu.Unlock()
	if got != 1 {
		t.Fatalf("attempts = %d after %d concurrent Invalidate calls, want 1", got, N)
	}
}

// TestOCRSolverFallsBackToHumanAfterMax ports the real-Telegram human-handoff
// coverage to the new constructor: a single tier exhausts its budget, then the
// next Solve must escalate to humans and return the Telegram reply. The
// cascade tests all pass tg=nil, so this is the only test that still exercises
// actual photo delivery.
func TestOCRSolverFallsBackToHumanAfterMax(t *testing.T) {
	tg, photoCalls := newOCRTestTelegram(t, "HUM9")
	rec := &fakeRec{name: "ocrspace", seq: seq("BAD", nil)}
	ids := []string{"9001", "9002"}
	s := NewOCRSolver([]OCRTier{{"ocrspace", rec, 5}}, freshImg(), tg, ids)

	// 5 OCR attempts, each rejected by reboks (Invalidate).
	for i := 0; i < 5; i++ {
		code, err := s.Solve(context.Background())
		if err != nil || code != "BAD" {
			t.Fatalf("attempt %d: Solve = %q err=%v, want BAD", i, code, err)
		}
		s.Invalidate("BAD")
	}
	// 6th solve must escalate to humans.
	code, err := s.Solve(context.Background())
	if err != nil || code != "HUM9" {
		t.Fatalf("after 5 fails: Solve = %q err=%v, want HUM9 (human)", code, err)
	}
	// One photo to the channel + one per fallback recipient.
	want := int32(1 + len(ids))
	if got := atomic.LoadInt32(photoCalls); got != want {
		t.Fatalf("sendPhoto called %d times, want %d (channel + %d fallback DMs)", got, want, len(ids))
	}
}

// TestOCRSolverLogsOCRSuccess asserts the new per-tier log line format.
func TestOCRSolverLogsOCRSuccess(t *testing.T) {
	buf := captureLog(t)
	tg, _ := newOCRTestTelegram(t, "UNUSED")
	rec := &fakeRec{name: "ocrspace", seq: seq("XK29", nil)}
	s := NewOCRSolver([]OCRTier{{"ocrspace", rec, 5}}, img, tg, []string{"9001"})

	if _, err := s.Solve(context.Background()); err != nil {
		t.Fatalf("Solve: %v", err)
	}
	s.Confirm("XK29")

	out := buf.String()
	if !strings.Contains(out, `ocrspace attempt 1/5 read "XK29"`) {
		t.Errorf("missing tier read log line; got:\n%s", out)
	}
	if !strings.Contains(out, `accepted (OCR)`) {
		t.Errorf("missing OCR accepted log line; got:\n%s", out)
	}
}

// TestOCRSolverLogsCascadeExhaustionAndHumanFallback drives a two-tier cascade
// to full exhaustion and into the human handoff, asserting every new log
// string: per-tier rejection, per-tier exhaustion/advance, and final
// all-tiers-exhausted handoff.
func TestOCRSolverLogsCascadeExhaustionAndHumanFallback(t *testing.T) {
	buf := captureLog(t)
	tg, _ := newOCRTestTelegram(t, "HUM9")
	svtr := &fakeRec{name: "svtrv2", seq: seq("BAD", nil)}
	ocr := &fakeRec{name: "ocrspace", seq: seq("BAD", nil)}
	s := NewOCRSolver([]OCRTier{{"svtrv2", svtr, 1}, {"ocrspace", ocr, 1}}, img, tg, []string{"9001"})

	for i := 0; i < 2; i++ {
		if _, err := s.Solve(context.Background()); err != nil {
			t.Fatalf("Solve %d: %v", i, err)
		}
		s.Invalidate("BAD")
	}
	if _, err := s.Solve(context.Background()); err != nil { // human fallback
		t.Fatalf("human Solve: %v", err)
	}

	out := buf.String()
	for _, want := range []string{
		`svtrv2 code "BAD" rejected`,
		"svtrv2 exhausted — advancing to next OCR tier",
		`ocrspace code "BAD" rejected`,
		"all OCR tiers exhausted — handing off to humans (channel + DMs)",
		"posting captcha to channel + 1 DM recipient(s) for human solve",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing log line %q; got:\n%s", want, out)
		}
	}
}

func sameImg() ([]byte, error) { return []byte("the-same-picture"), nil }

// A deterministic reader given the same picture returns the same wrong code.
// After a rejection, the SAME image must go to a different reader, not back to
// the one that just failed (2026-09-29: svtrv2 read "v91SR" three times).
func TestSolver_sameImageAfterRejectionGetsSecondOpinion(t *testing.T) {
	svtr := &fakeRec{name: "svtrv2", seq: seq("WRONG", nil)}
	ocr := &fakeRec{name: "ocrspace", seq: seq("RIGHT", nil)}
	s := NewOCRSolver([]OCRTier{{"svtrv2", svtr, 5}, {"ocrspace", ocr, 5}}, sameImg, nil, nil)
	code, err := s.Solve(context.Background())
	if err != nil || code != "WRONG" {
		t.Fatalf("first read: %q %v", code, err)
	}
	s.Invalidate(code)
	code, err = s.Solve(context.Background())
	if err != nil || code != "RIGHT" {
		t.Fatalf("second read: %q %v, want the second reader's answer", code, err)
	}
	if svtr.calls != 1 || ocr.calls != 1 {
		t.Fatalf("svtrv2 calls=%d ocrspace calls=%d, want 1 and 1 (never re-read the same image with svtrv2)", svtr.calls, ocr.calls)
	}
}

// Once every reader has failed on this exact image, re-reading is pointless:
// the solver reports ErrSameImage so the caller can fetch a new challenge.
func TestSolver_sameImageAllReadersTriedReturnsErrSameImage(t *testing.T) {
	svtr := &fakeRec{name: "svtrv2", seq: seq("WRONG", nil)}
	s := NewOCRSolver([]OCRTier{{"svtrv2", svtr, 5}}, sameImg, nil, nil)
	code, _ := s.Solve(context.Background())
	s.Invalidate(code)
	if _, err := s.Solve(context.Background()); !errors.Is(err, ErrSameImage) {
		t.Fatalf("err = %v, want ErrSameImage", err)
	}
	if svtr.calls != 1 {
		t.Fatalf("svtrv2 calls = %d, want 1", svtr.calls)
	}
}

// A genuinely new picture is read by the current reader as normal.
func TestSolver_newImageIsReadByCurrentReader(t *testing.T) {
	n := 0
	fresh := func() ([]byte, error) { n++; return []byte(fmt.Sprintf("picture-%d", n)), nil }
	svtr := &fakeRec{name: "svtrv2", seq: seq("WRONG", nil)}
	ocr := &fakeRec{name: "ocrspace", seq: seq("RIGHT", nil)}
	s := NewOCRSolver([]OCRTier{{"svtrv2", svtr, 5}, {"ocrspace", ocr, 5}}, fresh, nil, nil)
	code, _ := s.Solve(context.Background())
	s.Invalidate(code)
	if _, err := s.Solve(context.Background()); err != nil {
		t.Fatal(err)
	}
	if svtr.calls != 2 || ocr.calls != 0 {
		t.Fatalf("svtrv2 calls=%d ocrspace calls=%d, want 2 and 0", svtr.calls, ocr.calls)
	}
}

func TestSolver_attemptLogIncludesImageFingerprint(t *testing.T) {
	buf := captureLog(t)
	svtr := &fakeRec{name: "svtrv2", seq: seq("CODE1", nil)}
	s := NewOCRSolver([]OCRTier{{"svtrv2", svtr, 5}}, sameImg, nil, nil)
	if _, err := s.Solve(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "img="+imageFingerprint([]byte("the-same-picture"))) {
		t.Fatalf("attempt log %q lacks the image fingerprint", buf.String())
	}
}

// pictures serves the given pictures in order, repeating the last.
func pictures(names ...string) func() ([]byte, error) {
	i := 0
	return func() ([]byte, error) {
		n := names[min(i, len(names)-1)]
		i++
		return []byte(n), nil
	}
}

// A rejected second opinion is charged to the reader that gave it, not to the
// primary (Codex P2 on #54): otherwise repeated pictures exhaust the primary
// after fewer than Max of its own reads.
func TestSolver_secondOpinionRejectionChargesItsOwnReader(t *testing.T) {
	svtr := &fakeRec{name: "svtrv2", seq: seq("WRONG1", nil)}
	ocr := &fakeRec{name: "ocrspace", seq: seq("WRONG2", nil)}
	cs := NewOCRSolver([]OCRTier{{"svtrv2", svtr, 5}, {"ocrspace", ocr, 5}}, pictures("A", "A", "B"), nil, nil)
	s := cs.(*ocrSolver)

	code, _ := s.Solve(context.Background()) // svtrv2 reads A
	s.Invalidate(code)
	code, _ = s.Solve(context.Background()) // A again: ocrspace second opinion
	if code != "WRONG2" {
		t.Fatalf("second read = %q, want the second opinion", code)
	}
	s.Invalidate(code)

	if s.attempts != 1 || s.tierIdx != 0 {
		t.Fatalf("primary attempts=%d tierIdx=%d, want 1 and 0 (only its own read counts)", s.attempts, s.tierIdx)
	}
	if got := s.rejectsOf(1); got != 1 {
		t.Fatalf("ocrspace rejections = %d, want 1", got)
	}
}

// A tier that used up its budget on second opinions is skipped when the
// primary is exhausted, instead of being handed more reads.
func TestSolver_tierSpentOnSecondOpinionsIsSkipped(t *testing.T) {
	svtr := &fakeRec{name: "svtrv2", seq: seq("WRONG1", nil)}
	ocr := &fakeRec{name: "ocrspace", seq: seq("WRONG2", nil)}
	// Picture A twice (primary, then second opinion), then fresh pictures.
	cs := NewOCRSolver([]OCRTier{{"svtrv2", svtr, 3}, {"ocrspace", ocr, 1}}, pictures("A", "A", "B", "C", "D"), nil, nil)
	s := cs.(*ocrSolver)

	for i := 0; i < 4; i++ { // svtrv2 A, ocrspace A, svtrv2 B, svtrv2 C
		code, err := s.Solve(context.Background())
		if err != nil {
			t.Fatalf("solve %d: %v", i, err)
		}
		s.Invalidate(code)
	}
	if ocr.calls != 1 {
		t.Fatalf("ocrspace calls = %d, want 1 (its whole budget, as a second opinion)", ocr.calls)
	}
	if !s.humanMode || s.tierIdx < len(s.tiers) {
		t.Fatalf("humanMode=%v tierIdx=%d, want human mode: svtrv2 used 3/3, ocrspace 1/1", s.humanMode, s.tierIdx)
	}
}
