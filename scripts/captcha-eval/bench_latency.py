#!/usr/bin/env python3
"""Latency benchmark for the SVTRv2 crop-then-recognize pipeline.

Splits the cost into the two stages a Go port has to reproduce:
  1. crop  - decode the jpg, threshold, take the ink bbox, re-encode
  2. recog - SVTRv2-B forward pass (includes the ratio-resize preprocess)

    python bench_latency.py --repeats 20 --device cpu
"""
import argparse
import statistics as st
import sys
import time
from pathlib import Path

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))

from captcha_util import list_images, tight_crop  # noqa: E402
from eval_svtrv2 import CKPT, load_model  # noqa: E402


def pct(vals, p):
    vals = sorted(vals)
    if len(vals) == 1:
        return vals[0]
    k = (len(vals) - 1) * p / 100
    lo = int(k)
    hi = min(lo + 1, len(vals) - 1)
    return vals[lo] + (vals[hi] - vals[lo]) * (k - lo)


def report(name, ms):
    print(f'{name:<26} n={len(ms):<5} mean={st.mean(ms):7.2f}  median={st.median(ms):7.2f}  '
          f'p95={pct(ms, 95):7.2f}  min={min(ms):7.2f}  max={max(ms):7.2f}   (ms)')


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('--images', default=str(HERE / 'data/raw'))
    ap.add_argument('--repeats', type=int, default=20)
    ap.add_argument('--device', default='cpu', choices=['cpu', 'mps', 'gpu'])
    ap.add_argument('--threads', type=int, default=0, help='torch intra-op threads; 0 = default')
    ap.add_argument('--ckpt', default=str(CKPT))
    args = ap.parse_args()

    images = list_images(args.images)  # resolve before load_model's chdir
    scratch = HERE / 'results' / 'bench_crops'
    scratch.mkdir(parents=True, exist_ok=True)

    model = load_model(args.device, Path(args.ckpt).resolve())
    import torch
    if args.threads:
        torch.set_num_threads(args.threads)
    from PIL import Image

    # Warm-up: the first calls pay lazy init and page-in costs.
    warm = scratch / 'warm.png'
    tight_crop(Image.open(images[0]).convert('RGB')).save(warm)
    for _ in range(3):
        model(img_path=str(warm))

    crop_ms, recog_ms, e2e_ms = [], [], []
    for _ in range(args.repeats):
        for i, path in enumerate(images):
            dst = scratch / f'b{i}.png'
            t0 = time.perf_counter()
            tight_crop(Image.open(path).convert('RGB')).save(dst)
            t1 = time.perf_counter()
            model(img_path=str(dst))
            t2 = time.perf_counter()
            crop_ms.append((t1 - t0) * 1e3)
            recog_ms.append((t2 - t1) * 1e3)
            e2e_ms.append((t2 - t0) * 1e3)

    print(f'\ndevice={args.device}  torch_threads={torch.get_num_threads()}  '
          f'images={len(images)}  repeats={args.repeats}\n')
    report('crop (decode+bbox+save)', crop_ms)
    report('recog (SVTRv2-B fwd)', recog_ms)
    report('end-to-end per captcha', e2e_ms)
    print(f'\nthroughput (sequential): {1000 / st.mean(e2e_ms):.1f} captcha/s')


if __name__ == '__main__':
    main()
