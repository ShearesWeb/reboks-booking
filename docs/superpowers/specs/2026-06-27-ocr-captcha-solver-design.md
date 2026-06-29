# OCR Captcha Solver (OCR-first, human DM fallback) — Design Spec

_2026-06-27_

## Goal

Add an opt-in feature to the `book` command that solves the REBOKS securimage captcha
**automatically via the OCR.space API first**, and only escalates to a **human via Telegram
direct messages** if OCR fails. The toggle, API key, and fallback recipients are all configured
through environment variables (SSM in prod). The existing Telegram-group solver remains the
behavior when the flag is off.

The whole feature drops into the existing `CaptchaSolver` interface seam: `fire.go` already calls
only `Solve` / `Invalidate` / `Confirm` (`internal/booking/fire.go:62`), and the solver is
constructed in exactly one place (`cmd/reboks/book.go:84`). No fire-loop logic changes.

## Decisions (locked)

- **OCR-first, human-DM fallback.** OCR attempts the captcha up to **5 times**; on the 5th failure
  it hands off to humans via Telegram DMs.
- **"5 retries" = 5 reboks rejections.** Each OCR guess is submitted by the existing
  `searchWithCaptcha` loop; a rejection drives `Invalidate`, which increments the attempt counter.
  After 5 rejections the solver switches to human mode.
- **`OCREngine=3` is hardcoded** on every OCR.space request (hard requirement).
- **Config via env/SSM:** `OCR_ENABLED` (bool), `OCR_API_KEY` (SSM SecureString),
  `OCR_FALLBACK_CHAT_IDS` (comma-separated numeric chat IDs).
- **Fallback = channel + DMs.** On handoff, `sendPhoto` is posted to the **channel** (so anyone
  online can answer — the original behavior) **and** DM'd to each configured fallback chat ID. A
  reply is accepted from the channel / linked discussion chat OR any fallback DM. (Each DM recipient
  must have `/start`-ed the bot once; Telegram bots cannot cold-DM. The channel needs no `/start`.)
- **New composing `ocrSolver`** implementing `CaptchaSolver` (Approach A). The existing
  `captchaSolver` is untouched and still used when `OCR_ENABLED` is false.

---

## 1. `internal/notify/ocr.go` — OCR.space client (new)

Single-purpose HTTP client.

```go
type OCRClient struct {
    apiKey string
    http   *http.Client
}

func NewOCRClient(apiKey string, httpClient *http.Client) *OCRClient

// Recognize POSTs the image to OCR.space and returns the parsed captcha text.
func (o *OCRClient) Recognize(ctx context.Context, img []byte) (string, error)
```

- Multipart POST, file field `file` (filename `captcha.png`), to
  `https://api.ocr.space/parse/image`.
- Query params: **`OCREngine=3`** (hardcoded), `apikey=<key>`, `language=eng`, `scale=true`,
  `isOverlayRequired=false`.
- Parses the documented response shape; returns `ParsedResults[0].ParsedText` trimmed.
- Returns an error when: `IsErroredOnProcessing == true`, `OCRExitCode != 1`, or
  `ParsedResults` is empty. An empty-but-successful `ParsedText` returns `("", nil)` (the caller
  treats an empty guess as a used attempt — it gets submitted, rejected, and counted).

**Response shape (verified against a live sample):**

```json
{
  "ParsedResults": [{ "ParsedText": "3JnJX", "FileParseExitCode": 1, "ErrorMessage": "" }],
  "OCRExitCode": 1,
  "IsErroredOnProcessing": false
}
```

---

## 2. `internal/notify/solver_ocr.go` — `ocrSolver` (new, implements `CaptchaSolver`)

State machine composing the OCR client + Telegram client. Mirrors the single-flight + image-hash
dedup discipline of the existing `captchaSolver` so a concurrent burst sends at most one
photo/round-trip.

```go
type ocrSolver struct {
    ocr        *OCRClient
    fetchImage func() ([]byte, error)
    tg         *Telegram
    fallbackIDs []string
    ocrMax     int            // 5

    sf  singleflight.Group
    mu  sync.Mutex
    solved        string
    lastImageHash string
    attempts      int
    humanMode     bool
    humanCode     string
}

func NewOCRSolver(ocr *OCRClient, fetchImage func() ([]byte, error),
    tg *Telegram, fallbackIDs []string, ocrMax int) CaptchaSolver
```

### `Solve(ctx)`
1. If a cached `solved` code exists, return it (burst reuse — same as the Telegram solver).
2. Single-flight (`sf.Do("captcha", ...)`), double-check cache inside the flight.
3. **OCR path** (`!humanMode && attempts < ocrMax`): `fetchImage()` → `ocr.Recognize()` → cache +
   return the guess. If `Recognize` returns a **transport error** (API unreachable), flip to human
   mode immediately and fall through to the human path in the same call (don't burn rounds on a
   dead API). An empty parse returns `""` (submitted → rejected → counted).
4. **Human path** (`humanMode || attempts >= ocrMax`): dedup by sha256 image hash; `SendPhotoTo`
   each `fallbackIDs` chat with a "OCR failed — need a human" caption; `AwaitReply` accepting any
   fallback chat ID; cache + return the human code.

### `Invalidate(code)`
- `attempts++`; clear `solved` (and `lastImageHash` so the next challenge re-sends/re-OCRs).
- When `attempts >= ocrMax` and not already in human mode: set `humanMode = true` and post a
  one-time "OCR gave up after N tries, pinging humans" notice.
- In human mode: also clear `humanCode` so the next `Solve` re-DMs/awaits.

### `Confirm(code)`
- Notify once that the code worked; reset transient state.

**Attempt-counting invariant:** the counter advances **only** on `Invalidate` (one per reboks
rejection), except the transport-error shortcut which jumps straight to human mode. This keeps the
"5 OCR tries" semantics unambiguous and decoupled from OCR's own parse quality.

---

## 3. `internal/notify/telegram.go` — additions

- `SendPhotoTo(chatID string, img []byte, caption string) error` — send a photo to one specific
  chat ID (the DM fallback). Factor the existing `SendPhoto` multipart body over a chat-id param.
- Reply acceptance widened to an **allowlist** of fallback chat IDs so `AwaitReply` accepts a
  human's DM reply, reusing the existing newest-first scan + the existing automatic-forward /
  `777000` / channel / self filters. Either extend `AwaitReply` with an allowed-IDs set or add
  `AwaitReplyFrom(ctx, timeout, allowed []string)`.

**Constraint (documented, not enforced):** each fallback recipient must have `/start`-ed the bot
once; otherwise `sendPhoto` to their chat ID returns a Telegram error (logged, non-fatal — other
recipients still receive it).

---

## 4. `internal/config/env.go` — new env

Add to `Env`:

```go
OCREnabled         bool     // OCR_ENABLED
OCRAPIKey          string   // OCR_API_KEY  (SSM SecureString)
OCRFallbackChatIDs []string // OCR_FALLBACK_CHAT_IDS (comma-separated)
```

Validation: if `OCREnabled`, `OCRAPIKey` is required (error if empty). Empty
`OCRFallbackChatIDs` is a logged warning, not an error (OCR still runs; the human fallback just has
no recipients). Comma-split trims whitespace and drops empties.

---

## 5. `cmd/reboks/book.go` — solver selection

Replace the single `solver := notify.NewCaptchaSolver(...)` with a branch:

```go
var solver notify.CaptchaSolver
if env.OCREnabled {
    solver = notify.NewOCRSolver(
        notify.NewOCRClient(env.OCRAPIKey, http.DefaultClient),
        fetchImage, tg, env.OCRFallbackChatIDs, ocrMaxAttempts, // 5
    )
} else {
    solver = notify.NewCaptchaSolver(tg, fetchImage) // unchanged
}
```

`fetchImage` is the existing closure (`book.go:79`); both solvers share it.

---

## 6. `internal/booking/fire.go` — raise the submit cap

`captchaRetries = 4` is too low for 5 OCR tries plus human tries. The outer loop cap becomes a
safety bound; the **solver owns the real give-up decision**.

- Flag **off**: cap stays `4` (current behavior, byte-for-byte).
- Flag **on**: cap = `ocrMax + humanRetries` (e.g. `5 + 4 = 9`).

Thread the cap into `searchWithCaptcha` (parameter or struct field) rather than a package const, so
`booking.Run` can set it from whether OCR is enabled. No other fire-loop change.

---

## 7. Infra + `.env.example`

- `infra/locals.tf`: add `OCR_API_KEY` to `ssm_secrets`; add `OCR_ENABLED` and
  `OCR_FALLBACK_CHAT_IDS` to `ssm_params`. The existing `ecs.tf` `secrets`/`environment` loops
  inject them into the Fargate task automatically — no `ecs.tf` edit needed.
- `.env.example`: document `OCR_ENABLED`, `OCR_API_KEY`, `OCR_FALLBACK_CHAT_IDS`.

---

## 8. Testing

- **`ocr.go`** — `httptest` server returning the sample JSON: success parse; `IsErroredOnProcessing`
  true; `OCRExitCode != 1`; empty `ParsedResults`; transport error. No live OCR.space calls.
- **`ocrSolver`** — table tests with a fake OCR func + fake Telegram:
  - OCR succeeds first try → no human contact.
  - 5 `Invalidate`s → flips to human mode → DMs fallback IDs → awaits reply.
  - OCR transport error → immediate human handoff.
  - Single-flight under a concurrent burst → exactly one photo / one OCR call per challenge.
  - `Confirm` / `Invalidate` state transitions; image-hash dedup.
- **`telegram.go`** — `SendPhotoTo` body + allowlisted reply scan accepts a fallback DM, still
  rejects auto-forwards / `777000` / channel / self.
- **`config/env.go`** — OCR fields parse; enabled-without-key errors; chat-id split.

---

## Risks (flagged, not blockers)

- **OCR accuracy on securimage is likely low** — the images are deliberately distorted. OCR is a
  best-effort fast path; the human DM fallback is what makes the feature safe.
- **Image regeneration** — re-fetching the captcha image may rotate the server-side answer. The OCR
  path reuses the same `fetchImage` closure as the human path, inheriting whatever semantics already
  work; verify with a `--dry-run` before relying on it in prod.
- **Free-tier OCR.space key** — daily/rate caps; Engine 3 is heavier. Adequate for dozens of
  captchas per run; a 429/quota error surfaces as a transport error → immediate human handoff.

## Out of scope

- Training/hosting a custom captcha model.
- Changing the flag-off Telegram-group solver behavior.
- Auto-retrying OCR on the *same* image (pointless — deterministic; new images only appear after a
  reboks rejection).
