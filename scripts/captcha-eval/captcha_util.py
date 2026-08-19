"""Shared helpers for the captcha eval harnesses.

Ground truth lives in the filename: `EeicC.jpg` -> "EeicC". The sample zip ships
two renditions per captcha:

  * `<label>.jpg`     - the raw captcha as REBOKS serves it (161x75, striped)
  * `<label>.pre.png` - a pre-processed rendition (322x150, grayscale)
"""
from pathlib import Path

# Glyph pairs that are near-identical in the REBOKS captcha font. Folding them
# gives a diagnostic upper bound, NOT a usable score: the solver has to type the
# answer back to REBOKS, which does not accept a homoglyph.
HOMOGLYPHS = str.maketrans({
    'O': '0', 'o': '0', 'D': '0', 'Q': '0',
    'I': '1', 'l': '1', 'i': '1', 'L': '1',
    'S': '5', 's': '5',
    'Z': '2', 'z': '2',
    'B': '8',
    'G': '6',
})

IMAGE_SUFFIXES = {'.jpg', '.jpeg', '.png'}


def label_of(path: Path) -> str:
    """`4K4Oc.pre.png` -> `4K4Oc`; `4K4Oc.jpg` -> `4K4Oc`."""
    name = path.name
    for suffix in ('.pre.png', '.png', '.jpg', '.jpeg'):
        if name.endswith(suffix):
            return name[:-len(suffix)]
    return path.stem


def list_images(directory) -> list:
    """Labelled sample images, sorted, skipping macOS resource-fork junk."""
    return sorted(p.resolve() for p in Path(directory).resolve().iterdir()
                  if p.suffix.lower() in IMAGE_SUFFIXES and not p.name.startswith('.'))


def tight_crop(img, pad=6, thresh=128):
    """Crop to the ink bounding box so the word fills the frame.

    This is the single highest-impact step in the pipeline. Scene-text
    recognizers are trained on tight word crops; fed the full captcha frame with
    its wide margins, the glyphs come out tiny after the aspect-ratio resize and
    SVTRv2 emits 0-3 characters at ~0.3 confidence. See README for the numbers.

    `pad` keeps a small margin so glyph edges are not clipped. `thresh` picks
    ink on the assumption of dark text on a light ground, which holds for both
    the raw jpg and the pre-processed png.
    """
    import numpy as np

    gray = np.array(img.convert('L'))
    ink = gray < thresh
    if not ink.any():
        return img  # nothing found: hand back the original rather than a 0x0 crop
    rows = np.where(ink.any(axis=1))[0]
    cols = np.where(ink.any(axis=0))[0]
    y0, y1 = int(rows[0]), int(rows[-1])
    x0, x1 = int(cols[0]), int(cols[-1])
    h, w = gray.shape
    return img.crop((max(0, x0 - pad), max(0, y0 - pad),
                     min(w, x1 + 1 + pad), min(h, y1 + 1 + pad)))


def edit_distance(a: str, b: str) -> int:
    """Levenshtein distance, iterative two-row form."""
    prev = list(range(len(b) + 1))
    for i, ca in enumerate(a, 1):
        cur = [i]
        for j, cb in enumerate(b, 1):
            cur.append(min(prev[j] + 1, cur[j - 1] + 1, prev[j - 1] + (ca != cb)))
        prev = cur
    return prev[-1]


def score_row(gt: str, pred: str) -> dict:
    """Per-sample verdicts shared by every harness, so numbers are comparable."""
    return {
        'exact': int(pred == gt),
        'exact_ci': int(pred.lower() == gt.lower()),
        'exact_homoglyph': int(pred.translate(HOMOGLYPHS).lower()
                               == gt.translate(HOMOGLYPHS).lower()),
        'edit': edit_distance(pred, gt),
        'len': len(gt),
    }


def summarize(rows: list, **extra) -> dict:
    """Aggregate `score_row` outputs into the reported metric set."""
    n = len(rows)
    total_chars = sum(r['len'] for r in rows)
    total_edits = sum(r['edit'] for r in rows)
    out = dict(extra)
    out.update({
        'samples': n,
        'exact_match': round(100 * sum(r['exact'] for r in rows) / n, 2),
        'exact_match_case_insensitive': round(100 * sum(r['exact_ci'] for r in rows) / n, 2),
        'exact_match_homoglyph_folded': round(100 * sum(r['exact_homoglyph'] for r in rows) / n, 2),
        'char_accuracy_1_minus_ner': round(100 * (1 - total_edits / total_chars), 2),
        'total_edit_distance': total_edits,
    })
    if all('score' in r for r in rows):
        out['mean_confidence'] = round(sum(r['score'] for r in rows) / n, 4)
    return out


def print_table(tag: str, rows: list, summary: dict) -> None:
    width = max(len(r['file']) for r in rows)
    has_conf = all('score' in r for r in rows)
    print(f'\n=== {tag} ===')
    header = f"{'file':<{width}}  {'gt':<8} {'pred':<8}"
    print(header + (f"{'conf':>7}  ok" if has_conf else '  ok'))
    for r in rows:
        # '.' exact, '~' right characters but wrong case, 'X' wrong
        mark = '.' if r['exact'] else ('~' if r['exact_ci'] else 'X')
        line = f"{r['file']:<{width}}  {r['gt']:<8} {r['pred']:<8}"
        print(line + (f"{r['score']:>7.3f}  {mark}" if has_conf else f'  {mark}'))
    print()
    for k, v in summary.items():
        print(f'{k:<38} {v}')
