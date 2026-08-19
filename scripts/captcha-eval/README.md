# Captcha recognition eval: local SVTRv2 vs OCR.space

Measures how well [OpenOCR](https://github.com/Topdu/OpenOCR)'s **SVTRv2-B
(English)** reads REBOKS securimage captchas, against the **OCR.space** path the
booking loop uses today (`internal/notify.OCRClient`, `OCREngine=3`).

Nothing here runs in CI or in production. It is a bench for deciding whether a
local model is worth wiring into the `CaptchaSolver` seam.

## Headline

15 labelled samples, `exact_match` = the prediction matches the label byte for byte,
which is the only thing REBOKS accepts.

| Engine | Input | Exact | Case-insens. | Homoglyph-folded | Char acc | Latency/captcha |
|---|---|---|---|---|---|---|
| SVTRv2-B | raw `.jpg` | 6.67 | 13.33 | 13.33 | 25.33 | 20.9 ms |
| SVTRv2-B | raw `.jpg` **+ crop** | **93.33** | 93.33 | 100.0 | 98.67 | **20.9 ms** |
| SVTRv2-B | `.pre.png` | 66.67 | 73.33 | 86.67 | 93.33 | — |
| SVTRv2-B | `.pre.png` **+ crop** | **93.33** | 93.33 | 100.0 | 98.67 | — |
| OCR.space engine 3 | either, ± crop | not run — needs `OCR_API_KEY`, see below | | | | |

`char acc` is `1 - (total edit distance / total characters)`. Latency is on an
Apple M4 Max, CPU, batch 1, 300 timed calls.

### What the numbers say

**Cropping is the finding.** SVTRv2 is trained on tight word crops. Fed the whole
161x75 captcha frame with its wide margins, the glyphs come out tiny after the
model's aspect-ratio resize and it emits 0-3 characters at ~0.3 confidence. A
tight ink-bbox crop takes the raw jpgs from 6.67% to 93.33% — 87 points for
0.6 ms, about 3% of the latency budget.

**The pre-processed `.pre.png` rendition earns nothing once you crop.** Both
cropped variants land on the same 93.33%. The striped background was never the
problem; the framing was.

**One error survives, and it is the honest kind.** `0UpKE` reads as `OUpKE` —
digit zero against capital O, all but identical in this font. That single
substitution is why the homoglyph-folded column reads 100%, and why that column
is a diagnostic ceiling rather than a score: the solver has to type its answer
back to REBOKS, which will not accept `O` for `0`.

**MPS is a wash.** 20.99 ms end-to-end on MPS against 20.88 ms on CPU. The model
is too small for the GPU to pay for its dispatch overhead. Run on CPU.

**Sample size is 15.** Treat 93.33% as "roughly 9 in 10", not as a fourth
significant figure. The 5-retry budget in the locked design spec
(`docs/superpowers/specs/2026-06-27-ocr-captcha-solver-design.md`) is what makes
a per-attempt rate in this range workable.

## Setup

Needs `git`, `curl`, `unzip`, and either [uv](https://docs.astral.sh/uv/) or
`python3` 3.10+. About 1.5 GB on disk and a few minutes, almost all of it torch.

```bash
cd scripts/captcha-eval
./setup.sh
```

`setup.sh` is idempotent — re-run it freely, it skips whatever already exists. It:

1. creates `.venv` from the pinned `requirements.txt`;
2. clones OpenOCR into `vendor/OpenOCR`, pinned to commit `0d52280`;
3. downloads the SVTRv2-B English checkpoint (~84 MB) into `ckpt/svtrv2_b_en/`;
4. **verifies the checkpoint** — the download ships its own benchmark csv, and
   setup asserts its common-benchmark average is 96.56, the published SVTRv2-B
   score. A mismatch aborts, so you cannot silently bench the wrong weights;
5. unpacks `testdata/captcha.zip` into `data/raw` (15 jpg) and `data/pre` (15 png),
   asserting both counts.

Everything it creates is gitignored. Only `testdata/captcha.zip` and the scripts
are tracked.

### Checkpoint provenance

The `(TODO)` next to the ckpt links in
[`docs/svtrv2.md`](https://github.com/Topdu/OpenOCR/blob/main/docs/svtrv2.md#results-benchmark--configs--checkpoints)
is not an oversight you can work around — those links are genuinely empty
upstream. The working ones are in
[`configs/rec/svtrv2/readme.md`](https://github.com/Topdu/OpenOCR/blob/main/configs/rec/svtrv2/readme.md#11-models-and-results);
`setup.sh` pulls the SVTRv2-B row from there.

Config: `configs/rec/svtrv2/svtrv2_smtr_gtc_rctc_infer.yml`. Charset:
`tools/utils/EN_symbol_dict.txt`, 94 characters, **case sensitive** — which is
what mixed-case captchas like `iSbzQ` require. A 36-character lowercase charset,
as most scene-text benchmarks use, could not represent these labels at all.

## Running it

```bash
cd scripts/captcha-eval

# The recommended configuration.
./.venv/bin/python eval_svtrv2.py --images data/raw --variant raw --crop

# The other three cells of the table.
./.venv/bin/python eval_svtrv2.py --images data/raw --variant raw
./.venv/bin/python eval_svtrv2.py --images data/pre --variant pre
./.venv/bin/python eval_svtrv2.py --images data/pre --variant pre --crop

# Latency split by stage.
./.venv/bin/python bench_latency.py --repeats 20
```

Each run prints a per-sample table (`.` exact, `~` right characters wrong case,
`X` wrong) and writes `results/svtrv2_<tag>.{csv,json}`.

### The OCR.space baseline

Runs the same samples through the **production** client, so the comparison is
against real current behaviour rather than a reimplementation:

```bash
# from the repo root
export OCR_API_KEY=...   # or put it in .env
go run ./scripts/captcha-eval/ocrspace --images scripts/captcha-eval/data/raw
go run ./scripts/captcha-eval/ocrspace --images scripts/captcha-eval/data/raw --crop
```

It reports the identical metric set, so the rows drop straight into the table
above. **These numbers are absent because no `OCR_API_KEY` was available on the
machine that produced this PR — the baseline is wired and tested but unrun.**
Whoever has a key should fill in the two rows.

Worth knowing before you run it: each invocation spends real quota, one call per
sample, and `--delay` (default 250 ms) keeps it under the free-tier rate limit.
The `--crop` run is the interesting one — if cropping lifts OCR.space too, that
is a cheap production win regardless of whether SVTRv2 ever ships.

## Layout

| Path | Tracked | What |
|---|---|---|
| `setup.sh` | yes | one-shot, idempotent environment setup |
| `eval_svtrv2.py` | yes | SVTRv2 accuracy harness |
| `bench_latency.py` | yes | crop / recognize / end-to-end latency split |
| `captcha_util.py` | yes | labels, crop, metric definitions shared by the harnesses |
| `ocrspace/` | yes | Go baseline over `internal/notify.OCRClient`, plus `TightCrop` and its tests |
| `testdata/captcha.zip` | yes | the 15 labelled samples |
| `requirements.txt` | yes | pinned Python deps |
| `.venv/`, `vendor/`, `ckpt/`, `data/`, `results/` | no | generated by `setup.sh` |

`ocrspace/crop.go` and `captcha_util.tight_crop` implement the same algorithm in
both languages and agree on these samples. `go test ./scripts/captcha-eval/...`
covers the Go one — including that the metric definitions match the Python
side — and needs no network, no API key, and no `setup.sh`.

## If this goes to production

`TightCrop` in `ocrspace/crop.go` is the piece to move; `internal/notify` is
where it belongs, called on the captcha image before it reaches whichever
recognizer wins. It has no dependencies outside the standard library.

Deciding to ship SVTRv2 itself is a bigger question this bench does not answer:
it is a Python/torch dependency next to a Go binary, so it means either a sidecar
or an ONNX export driven from Go. The upside is no per-call quota, no network in
the booking hot path, and ~21 ms instead of a round-trip against a 30 s timeout.

## Upstream bug worth knowing

`vendor/OpenOCR/tools/infer_rec.py` has a stray trailing comma:

```python
self.ceil = cfg['Eval']['dataset'].get('ceil', False),
```

That makes `self.ceil` the tuple `(False,)`, which is truthy, so the `ceil`
aspect-ratio branch always wins regardless of config. Harmless for these
samples — both branches pick the same `base_shape` — but it will bite anyone
tuning the resize, and it is why `setup.sh` pins the commit.
