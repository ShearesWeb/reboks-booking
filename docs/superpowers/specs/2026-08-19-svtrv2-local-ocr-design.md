# Local SVTRv2 Captcha OCR (torch sidecar) — Design

**Date:** 2026-08-19
**Status:** Design — pending review → plan → implement. Builds on the SVTRv2 benchmark (PR #38, `scripts/captcha-eval/`).

## Problem

REBOKS captchas are read today by the **OCR.space** HTTP API (`internal/notify.OCRClient`, `OCREngine=3`), with a human Telegram fallback after 5 failed attempts. That is an external dependency inside the booking flow: a network round-trip (30 s timeout), an API key + free-tier quota, and a third party that can be down. PR #38 benchmarked a local **SVTRv2-B** model at **93.3 % exact-match** on 15 labelled REBOKS captchas — accurate enough to solve locally. But SVTRv2 is a Python/torch model; PR #38 is a **benchmark only** (zero production code), so using it in the bot is an unbuilt integration.

## Goal

Solve REBOKS captchas with a **local, co-located** SVTRv2 model as the primary engine, with OCR.space and the human Telegram path as cascading fallbacks — so the common case has **no external dependency and no network hop**, while never regressing below today's reliability.

Primary drivers (from brainstorming): **latency on the hot path** — a mid-burst re-armed captcha blocks a fire slot; local inference is ~20-45 ms vs a 30 s-timeout round-trip — and **no external dependency** in the common path.

## Non-goals

- **ONNX / pure-Go inference.** Ruled out for now: at 4 GB Fargate the RAM saving doesn't justify a CGO onnxruntime build plus porting the CTC decoder to Go (a "won't-break-prod" risk). Reuse the exact verified Python inference instead. Revisitable later to shrink the image.
- **Deleting OCR.space.** Demoted to a middle fallback tier, not removed.
- **The other latency items** — a `GOMAXPROCS` startup log, the fire-time warming rework, and the concurrency-cap (6→8) experiment — are separate sub-projects, out of scope here.

## Design

### Architecture: co-located torch sidecar

A second container, **`ocr`**, runs in the **same Fargate task** as the Go `bot` (awsvpc network mode → they share `localhost`). It is a small Python service that loads the SVTRv2-B torch checkpoint once at startup, warms it, and serves inference over localhost HTTP.

The bot reaches it through a new Go type **`svtrv2Recognizer`** implementing the existing `internal/notify.OCRRecognizer` interface (`Recognize(ctx, img []byte) (string, error)`). Because `OCRClient` (OCR.space) already implements that interface, the recognizer drops into `ocrSolver` with **no change to its retry/human-fallback machinery** — only the choice of which recognizer(s) to build in `book.go`.

Chosen over a Python **ONNX** sidecar (whose only edge was RAM, moot at 4 GB) and **ONNX-in-Go** (which needs CGO + a Go decode-port; the torch sidecar reuses the verified Python path → lowest break-prod risk).

### Transport / contract

- **localhost HTTP**, sidecar on `127.0.0.1:8760` (configurable via `OCR_SIDECAR_ADDR`).
- `POST /recognize` — body = raw captcha bytes (`application/octet-stream`); response = `{"text": "...", "score": 0.0-1.0}`.
- `GET /healthz` — returns 200 only once the model is loaded + warmed (drives the ECS healthcheck).
- Go-side timeout ~**2 s**: inference is ~30 ms, so a slow response means the sidecar is wedged → fail fast to the next tier (vs OCR.space's 30 s, which local no longer needs).

### Sidecar service

- New top-level **`ocr-sidecar/`** dir: the Python server, its own Dockerfile, and pinned requirements.
- Startup: load the checkpoint (reusing `eval_svtrv2.py`'s `load_model`), run one warm-up inference, then flip `/healthz` green.
- Per request: reuse the **exact benchmarked path** — tight-crop → SVTRv2 → CTC decode — so output matches the 93.3 % run byte-for-byte. The crop/decode is factored to a **single source of truth** shared with the bench, so the two cannot drift.

### Startup ordering (ready-before-fire)

- The `ocr` container gets an ECS `healthCheck` on `/healthz` with `startPeriod ~40 s` (model-load headroom).
- The `bot` container declares `dependsOn: [{ containerName = "ocr", condition = "HEALTHY" }]`, so ECS won't start the bot until the model is ready. Timeline: task wakes ~08:55 → both start → sidecar loads (~few s) → healthy → bot logs in + pre-warms → 09:00 fire. **The model is guaranteed warm before any captcha is solved.**

### Fallback cascade (3 tiers)

Generalize the solver's current single-recognizer-then-human into an **ordered tier list**:

1. **SVTRv2** (local sidecar) — up to **5** attempts,
2. **OCR.space** — up to **5** attempts,
3. **Human Telegram** — the existing path, unchanged.

- Default engine = **svtrv2**. Failures cascade down; the human tier is today's code.
- **`OCR_API_KEY` is now optional** — if unset, tier 2 is skipped (`svtrv2 → human`).
- Implementation: `ocrSolver` iterates `[]tier{{recognizer, maxAttempts}}` then human, resetting the per-tier attempt budget on each new captcha challenge; `Invalidate`/`Confirm` semantics preserved.
- **Trade-off noted:** this re-introduces OCR.space as a *rare* safety net (only when the local model misses 5× in a row — rare at 93 %), trading a little "no external dependency" purity for defense-in-depth.

### Feature flag / rollback

- `OCR_ENGINE = svtrv2` (default — the cascade above) | `ocrspace` (today's `ocrspace → human`, no sidecar — instant rollback).
- Rollback is **env-only** (`terraform apply`, no image rebuild). Because the cascade backstops svtrv2 with OCR.space + human, defaulting to svtrv2 is safe; an optional canary run at `OCR_ENGINE=ocrspace` can confirm a deploy is healthy before relying on svtrv2.

### Infra (`ecs.tf` / `prd.tfvars`)

- **Second container `ocr`** in `container_definitions`: `essential = false` (its death must not kill the task — the cascade covers it), the sidecar image, the healthcheck, `memoryReservation ≈ 1024`, and the shared awslogs group with stream prefix `ocr`.
- **`bot` container:** add `dependsOn` on `ocr = HEALTHY`; **fix the existing `cpu = 8` / `memory = 32`** — a 32 MiB container hard limit becomes dangerous once there are two containers.
- **Fargate size:** `task_cpu = 2048` (2 vCPU), `task_memory = 4096` (4 GB) in `prd.tfvars` — a valid Fargate combo, ample for ≤6 concurrent searches + one torch sidecar. (4 vCPU was considered but would force ≥8 GB and buys nothing here — the search cap is REBOKS-bound, not CPU-bound.)
- **New ECR repo** for the sidecar image (`ecr.tf`), and the **deploy pipeline (`3-prd-deploy.yml`) must build/push and set BOTH container images** when registering the task def (it currently swaps only one).

### Deploy steps

1. Add the sidecar ECR repo + a build/push step in the `app` job for the `ocr` image.
2. Land the `ecs.tf` two-container change + `prd.tfvars` `2048`/`4096`.
3. Env: `OCR_ENGINE=svtrv2`; keep `OCR_API_KEY` (tier 2) + `OCR_FALLBACK_CHAT_IDS` (human).
4. Tag `vX.Y.Z`, run **Deploy to Production** (manual `workflow_dispatch`).
5. Verify: task starts → `ocr` healthy → bot `dependsOn` releases → `book --dry-run` (`OCR_ENGINE=svtrv2`) solves a captcha via the sidecar.

## Testing (TDD)

Layered, most-hermetic first; the behavior tests are written **failing before** the code.

1. **Go recognizer unit (hermetic):** `svtrv2Recognizer` vs an `httptest.Server` stub — happy path, plus 500 / malformed JSON / connection-refused / >2 s-timeout → clean error.
2. **Go cascade behavior (hermetic — core safety proof):** fake recognizers driving the tier list — svtrv2 hits on try 1 (tiers 2/3 untouched); svtrv2 ×5 fail → OCR.space resolves; both ×5 fail → human; sidecar erroring → degrades to OCR.space → human; `OCR_API_KEY` absent → tier 2 skipped. Pins "never worse than today" before implementation.
3. **Go engine-flag:** `svtrv2` builds the cascade; `ocrspace` builds the legacy path.
4. **Python parity (accuracy lock):** the 15 committed samples through the sidecar → assert exact-match `== 93.33 %` / identical predictions to the bench. Mirrors `setup.sh`'s 96.56 checkpoint guard.
5. **Python sidecar contract:** `/healthz` red before load / green after; `/recognize` → correct `{text,score}`; bad body → 4xx (not a crash).
6. **End-to-end (docker, skip-if-unavailable — the DB-testharness pattern):** real sidecar container + Go recognizer with a sample → correct text. Plus a manual `book --dry-run OCR_ENGINE=svtrv2` pre-merge smoke.

CI runs 1-3 + 5 (fast/hermetic); 4 needs the model venv; 6 needs docker. **Prod safety = layer 2 (cascade never worse than today) + layer 4 (accuracy locked).**

## Risks

- **Sidecar not ready by fire** → `dependsOn: HEALTHY` + `startPeriod`.
- **Model/sidecar failure mid-run** → cascade to OCR.space → human; `essential=false` keeps the task alive.
- **Deploy pipeline two-image gap** → the `app` job must set both images, or the sidecar never updates; called out as a required pipeline change.
- **Large Python/torch image** → acceptable at 4 GB; ONNX/pure-Go shrink is a future option.

## Rollout

Deploy behind `OCR_ENGINE`. Optional canary at `ocrspace` to confirm the deploy, then flip to `svtrv2`. Env-only rollback to `ocrspace` if the sidecar misbehaves. The cascade means a bad sidecar degrades gracefully rather than breaking bookings.
