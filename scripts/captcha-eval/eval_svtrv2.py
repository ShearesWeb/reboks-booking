#!/usr/bin/env python3
"""Evaluate OpenOCR's SVTRv2-B (English) on the labelled REBOKS captcha samples.

This is the local-model alternative to the OCR.space path that `reboks ocr-test`
exercises. See README.md for setup; run `setup.sh` first.

    python eval_svtrv2.py --images data/raw --variant raw --crop

Everything the model needs is resolved relative to this directory:
  vendor/OpenOCR      upstream clone
  ckpt/svtrv2_b_en/   best.pth + config.yml
"""
import argparse
import csv
import json
import os
import sys
from pathlib import Path

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
REPO = HERE / 'vendor/OpenOCR'
sys.path.insert(0, str(REPO))

from captcha_util import (label_of, list_images, print_table,  # noqa: E402
                          score_row, summarize, tight_crop)

CKPT = HERE / 'ckpt/svtrv2_b_en/best.pth'
CFG = REPO / 'configs/rec/svtrv2/svtrv2_smtr_gtc_rctc_infer.yml'


def load_model(device: str, ckpt: Path):
    """Build an OpenRecognizer for SVTRv2-B.

    The config resolves its charset dict relative to the OpenOCR repo root, so
    the chdir is load-bearing. Callers must resolve any input paths first.
    """
    if not ckpt.exists():
        sys.exit(f'checkpoint missing: {ckpt}\nrun ./setup.sh first')
    os.chdir(REPO)
    from tools.engine.config import Config
    from tools.infer_rec import OpenRecognizer

    cfg = Config(str(CFG)).cfg
    cfg['Global']['pretrained_model'] = str(ckpt)
    cfg['Global']['device'] = device
    return OpenRecognizer(config=cfg, use_gpu='false' if device == 'cpu' else 'true')


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('--images', required=True, help='directory of labelled captcha images')
    ap.add_argument('--variant', default='raw', help='tag for the report and output files')
    ap.add_argument('--crop', action='store_true', help='tight-crop to the ink bbox first')
    ap.add_argument('--device', default='cpu', choices=['cpu', 'mps', 'gpu'],
                    help='cpu is the right answer on Apple silicon; mps measured identical')
    ap.add_argument('--ckpt', default=str(CKPT))
    ap.add_argument('--out', default=str(HERE / 'results'))
    args = ap.parse_args()

    images = list_images(args.images)  # resolved before the chdir in load_model
    if not images:
        sys.exit(f'no images found in {args.images}')
    out_dir = Path(args.out).resolve()
    out_dir.mkdir(parents=True, exist_ok=True)

    model = load_model(args.device, Path(args.ckpt).resolve())
    from PIL import Image

    # This config decodes with PIL (`DecodeImagePIL`) and its ratio-resize op
    # assumes a PIL image, so OpenRecognizer's `img_numpy=` entry point crashes
    # on `img.size`. Feed paths instead, materialising crops into a work dir.
    work = out_dir / f'crops_{args.variant}'
    if args.crop:
        work.mkdir(parents=True, exist_ok=True)

    rows = []
    for path in images:
        gt = label_of(path)
        feed = path
        if args.crop:
            feed = work / f'{gt}.png'
            tight_crop(Image.open(path).convert('RGB')).save(feed)
        res = model(img_path=str(feed))[0]
        pred = res['text']
        row = {'file': path.name, 'gt': gt, 'pred': pred,
               'score': round(float(res['score']), 4)}
        row.update(score_row(gt, pred))
        rows.append(row)

    tag = f"{args.variant}{'_crop' if args.crop else ''}"
    summary = summarize(rows, engine='svtrv2-b-en', variant=args.variant,
                        crop=args.crop, device=args.device)
    with open(out_dir / f'svtrv2_{tag}.csv', 'w', newline='') as fh:
        w = csv.DictWriter(fh, fieldnames=list(rows[0]))
        w.writeheader()
        w.writerows(rows)
    (out_dir / f'svtrv2_{tag}.json').write_text(json.dumps(summary, indent=2))
    print_table(f'svtrv2 {tag}', rows, summary)
    print(f"\nwrote {out_dir / f'svtrv2_{tag}.csv'}")


if __name__ == '__main__':
    main()
