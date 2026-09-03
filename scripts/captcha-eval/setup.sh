#!/usr/bin/env bash
# One-shot setup for the SVTRv2 captcha eval. Idempotent: safe to re-run, and it
# skips any step whose output already exists.
#
#   ./setup.sh
#
# Creates, all inside this directory and all gitignored:
#   vendor/OpenOCR/     upstream clone, pinned to OPENOCR_COMMIT
#   .venv/              virtualenv with the pinned requirements
#   ckpt/svtrv2_b_en/   SVTRv2-B English checkpoint (~84 MB, from Google Drive)
#   data/raw, data/pre  the 15 labelled samples, unpacked from testdata/captcha.zip
set -euo pipefail

cd "$(dirname "$0")"
HERE="$PWD"

# Pinned so the reported accuracy is reproducible. Bumping this can change
# preprocessing behaviour, so re-run the eval if you move it.
OPENOCR_COMMIT="0d522801ec6dc1df852c6b6d4ed6a08f5127ed97"

# The SVTRv2-B (English, Union14M-L-Filter) row of
# https://github.com/Topdu/OpenOCR/blob/main/configs/rec/svtrv2/readme.md
# Note: the ckpt links in docs/svtrv2.md itself are still "(TODO)"; these are the
# working ones.
CKPT_FOLDER="https://drive.google.com/drive/folders/11u11ptDzQ4BF9RRsOYdZnXl6ell2h4jN"

# Published SVTRv2-B average over the six common benchmarks. The checkpoint
# ships its own results csv; we assert against this to prove we got the right
# weights rather than a same-named file.
EXPECT_BENCH="96.56"

say() { printf '\n==> %s\n' "$*"; }
die() { printf 'error: %s\n' "$*" >&2; exit 1; }

for tool in git curl unzip; do
  command -v "$tool" >/dev/null || die "missing required tool: $tool"
done

# ---------------------------------------------------------------- python venv
if command -v uv >/dev/null; then
  PY_SETUP="uv"
else
  PY_SETUP="pip"
  command -v python3 >/dev/null || die "need python3 (3.10+) or uv"
fi

if [[ ! -x .venv/bin/python ]]; then
  say "creating .venv ($PY_SETUP)"
  if [[ $PY_SETUP == uv ]]; then
    uv venv --python 3.12 .venv
  else
    python3 -m venv .venv
  fi
else
  say ".venv exists, skipping"
fi
PY="$HERE/.venv/bin/python"

# torch's default PyPI wheel drags in the entire CUDA stack (nvidia-* / cuda-*
# packages) through UNPINNED transitive deps -- several GB that nothing here can
# use: Fargate has no GPU, and the macOS wheels ship no CUDA at all. On Linux we
# install the same pinned versions from PyTorch's CPU index FIRST, so the
# requirements install below finds them already satisfied and never reaches for
# the CUDA wheels.
#
# Not hypothetical: on 2026-09-03 a fresh cu13 release grew that stack past the
# GitHub runner's disk and killed the OCR sidecar build with
#   ERROR: Could not install packages due to an OSError: [Errno 28] No space left on device
# while torch itself was still pinned to the version that had built fine a week
# earlier. Pinning torch is not enough; its CUDA deps float.
#
# TORCH_CPU_ONLY=1 forces this, =0 skips it, unset auto-detects Linux (so a Mac
# checkout behaves exactly as before).
TORCH_CPU_ONLY="${TORCH_CPU_ONLY:-$([[ "$(uname -s)" == Linux ]] && echo 1 || echo 0)}"

say "installing requirements (torch is ~250 MB, this is the slow step)"
[[ $PY_SETUP == uv ]] || "$PY" -m pip install --upgrade pip
if [[ $TORCH_CPU_ONLY == 1 ]]; then
  # Versions come straight from requirements.txt so there is one place to bump.
  # Unquoted on purpose: the grep yields two lines that must become two args.
  TORCH_PINS=$(grep -E '^(torch|torchvision)==' requirements.txt)
  [[ -n $TORCH_PINS ]] || die "no torch/torchvision pins in requirements.txt"
  say "pre-installing CPU-only: $(echo $TORCH_PINS | tr '\n' ' ')"
  if [[ $PY_SETUP == uv ]]; then
    VIRTUAL_ENV="$HERE/.venv" uv pip install \
      --index-url https://download.pytorch.org/whl/cpu $TORCH_PINS
  else
    "$PY" -m pip install --no-cache-dir \
      --index-url https://download.pytorch.org/whl/cpu $TORCH_PINS
  fi
fi
if [[ $PY_SETUP == uv ]]; then
  VIRTUAL_ENV="$HERE/.venv" uv pip install -r requirements.txt
else
  # --no-cache-dir: the wheel cache doubles peak disk on the build runner.
  "$PY" -m pip install --no-cache-dir -r requirements.txt
fi

# ------------------------------------------------------------------- OpenOCR
if [[ ! -d vendor/OpenOCR/.git ]]; then
  say "cloning OpenOCR @ ${OPENOCR_COMMIT:0:8}"
  mkdir -p vendor
  git clone https://github.com/Topdu/OpenOCR.git vendor/OpenOCR
fi
say "pinning OpenOCR to ${OPENOCR_COMMIT:0:8}"
git -C vendor/OpenOCR fetch --quiet origin "$OPENOCR_COMMIT" 2>/dev/null || true
git -C vendor/OpenOCR checkout --quiet "$OPENOCR_COMMIT"

# ----------------------------------------------------------------- checkpoint
if [[ -f ckpt/svtrv2_b_en/best.pth ]]; then
  say "checkpoint present, skipping download"
else
  say "downloading SVTRv2-B English checkpoint (~84 MB)"
  "$HERE/.venv/bin/gdown" --folder "$CKPT_FOLDER" -O ckpt/svtrv2_b_en
fi
[[ -f ckpt/svtrv2_b_en/best.pth ]] || die "checkpoint download failed; fetch it by hand from $CKPT_FOLDER into ckpt/svtrv2_b_en/"

say "verifying checkpoint identity"
BENCH=$(cut -d, -f7 < ckpt/svtrv2_b_en/svtrv2_smtr_gtc_rctc.csv | head -1 | cut -c1-5)
if [[ $BENCH != "$EXPECT_BENCH" ]]; then
  die "checkpoint benchmark average is $BENCH, expected $EXPECT_BENCH — wrong weights?"
fi
echo "    common-benchmark average $BENCH matches the published SVTRv2-B score"

# --------------------------------------------------------------------- samples
if [[ -d data/raw && -n "$(ls -A data/raw 2>/dev/null)" ]]; then
  say "samples present, skipping unpack"
else
  say "unpacking the 15 labelled samples"
  rm -rf data/_unzip
  mkdir -p data/raw data/pre data/_unzip # unzip -d does not create missing parents
  unzip -q -o testdata/captcha.zip -d data/_unzip
  # The zip nests a `captcha/` dir and a macOS `__MACOSX/` resource-fork dir;
  # -not -path skips the latter, whose `._x.jpg` files are not images.
  find data/_unzip -type f -name '*.jpg' -not -path '*__MACOSX*' -exec cp {} data/raw/ \;
  find data/_unzip -type f -name '*.pre.png' -not -path '*__MACOSX*' -exec cp {} data/pre/ \;
  rm -rf data/_unzip
fi
RAW_N=$(find data/raw -type f -name '*.jpg' | wc -l | tr -d ' ')
PRE_N=$(find data/pre -type f -name '*.pre.png' | wc -l | tr -d ' ')
[[ $RAW_N == 15 && $PRE_N == 15 ]] || die "expected 15 raw + 15 pre samples, got $RAW_N + $PRE_N"
echo "    data/raw: $RAW_N jpg    data/pre: $PRE_N png"

say "setup complete. Next:"
cat <<'EOF'
    ./.venv/bin/python eval_svtrv2.py --images data/raw --variant raw --crop
    ./.venv/bin/python eval_svtrv2.py --images data/raw --variant raw
    ./.venv/bin/python bench_latency.py

  OCR.space baseline for comparison (needs OCR_API_KEY):
    go run ./scripts/captcha-eval/ocrspace --images scripts/captcha-eval/data/raw --crop
EOF
