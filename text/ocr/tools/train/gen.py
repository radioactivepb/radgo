"""Render training samples for the radlib text/ocr character classifier.

Each sample is a 32x32 float image of one character, cut out of a text
line exactly as the Go code (text/ocr, normalize) cuts it: a band from
0.25 cap heights above the cap line to 0.35 below the baseline, scaled
to 32 pixels, centred on the character, ink = 1. Degradations imitate
phone photos and scans of plotted drawings.
"""
import numpy as np, sys, math, random
from PIL import Image, ImageDraw, ImageFont, ImageFilter

CHARS = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-.,/:()#%°+=&'\"_<>;*?!@$[]Ω±Øµ"
REJECT = len(CHARS)  # class index for "not a character"
N = 32
TOP, BOT = 0.25, 0.35  # band margins in cap heights

TTF = sys.argv[3:] if len(sys.argv) > 3 else []

def parse_jhf(path):
    glyphs = {}
    data = open(path).read().splitlines()
    # lines may wrap; join continuation lines
    recs, cur = [], ''
    for line in data:
        if cur and len(cur) >= 10:
            n = int(cur[5:8]) * 2 + 8
            if len(cur) < n:
                cur += line
                continue
            recs.append(cur)
        cur = line
    if cur: recs.append(cur)
    code = 32
    for r in recs:
        try:
            n = int(r[5:8])
        except ValueError:
            continue
        left, right = ord(r[8]) - 82, ord(r[9]) - 82
        strokes, s = [], []
        body = r[10:10 + 2 * (n - 1)]
        for i in range(0, len(body), 2):
            if body[i:i + 2] == ' R':
                if s: strokes.append(s)
                s = []
            else:
                s.append((ord(body[i]) - 82, ord(body[i + 1]) - 82))
        if s: strokes.append(s)
        glyphs[chr(code)] = (left, right, strokes)
        code += 1
    return glyphs

HERSHEY = [parse_jhf(p) for p in sys.argv[2].split(',')] if len(sys.argv) > 2 and sys.argv[2] else []

def render_ttf(path, ch, cap_px, weight):
    # render big, then downscale; returns (img float ink, cap_top_y, baseline_y, x0, x1) at target scale
    S = 4
    size = int(cap_px * S / 0.716 + 0.5)  # cap height ~0.716 em for Arial-like fonts
    f = ImageFont.truetype(path, size)
    l, t, r, b = f.getbbox('H')
    cap = b - t
    W = size * 3
    img = Image.new('L', (W, W), 0)
    d = ImageDraw.Draw(img)
    ox, oy = size, size
    d.text((ox, oy), ch, font=f, fill=255)
    if weight != 0:
        k = abs(weight) * 2 + 1
        img = img.filter(ImageFilter.MaxFilter(k) if weight > 0 else ImageFilter.MinFilter(k))
    cap_top = oy + t
    base = oy + b
    return img, cap_top, base, cap, S

def render_hershey(gl, ch, cap_px, weight):
    if ch not in gl: return None
    left, right, strokes = gl[ch]
    S = 4
    unit = cap_px * S / 21.0
    W = int(cap_px * S * 3)
    img = Image.new('L', (W, W), 0)
    d = ImageDraw.Draw(img)
    ox, oy = W / 3, W / 3
    lw = max(1, int(unit * (1.6 + weight * 0.9)))
    for s in strokes:
        pts = [(ox + x * unit, oy + y * unit) for x, y in s]
        if len(pts) > 1: d.line(pts, fill=255, width=lw, joint='curve')
        for p in pts: d.ellipse([p[0] - lw / 2, p[1] - lw / 2, p[0] + lw / 2, p[1] + lw / 2], fill=255)
    cap_top = oy - 12 * unit
    base = oy + 9 * unit
    return img, cap_top, base, 21 * unit, S

def degrade_and_cut(big, cap_top, base, cap_big, S, rng, xjit=0.06, partial=None):
    a = np.asarray(big, np.float32) / 255.0
    ys, xs = np.nonzero(a > 0.5)
    if len(xs) == 0:
        return None
    x0, x1 = xs.min(), xs.max() + 1
    if partial is not None:  # keep only a slice of the glyph (bad split)
        w = x1 - x0
        if partial == 0: a[:, x0 + int(w * rng.uniform(0.3, 0.6)):] = 0
        else: a[:, :x0 + int(w * rng.uniform(0.4, 0.7))] = 0
        ys, xs = np.nonzero(a > 0.5)
        if len(xs) == 0: return None
        x0, x1 = xs.min(), xs.max() + 1
    # downscale by S with area averaging
    h, w = a.shape
    a = a[:h // S * S, :w // S * S].reshape(h // S, S, w // S, S).mean((1, 3))
    cap_top, base, cap = cap_top / S, base / S, cap_big / S
    x0, x1 = x0 / S, x1 / S
    # photo degradations
    sig = rng.uniform(0.2, min(1.3, 0.3 + cap / 12))
    from scipy.ndimage import gaussian_filter
    a = gaussian_filter(a, sig)
    contrast = rng.uniform(0.35, 1.0)
    a = a * contrast + rng.normal(0, rng.uniform(0.0, 0.08), a.shape)
    # jpeg-like blockiness is skipped; random binarization half the time
    if rng.random() < 0.35:
        thr = rng.uniform(0.25, 0.6) * contrast
        a = (a > thr).astype(np.float32)
    a = np.clip(a, 0, 1)
    # normalization as in Go: contrast stretch by line ink level
    hi = np.percentile(a[a > 0.1], 90) if (a > 0.1).sum() > 3 else 1
    a = np.clip(a / max(hi, 0.2), 0, 1)
    # Go masks the line image with the character's ink components,
    # dilated by one pixel
    from scipy.ndimage import binary_dilation
    m = binary_dilation(a > 0.45, iterations=1)
    a = a * m
    a[a < 0.12] = 0
    # band with estimation jitter
    cj = cap * (1 + rng.normal(0, 0.05))
    tj = cap_top + rng.normal(0, 0.05) * cap
    top = tj - TOP * cj
    hgt = (1 + TOP + BOT) * cj
    cx = (x0 + x1) / 2 + rng.normal(0, xjit) * cap
    wid = max(hgt, (x1 - x0) * 1.15)
    # sample N x N
    xs_ = cx - wid / 2 + (np.arange(N) + 0.5) * wid / N - 0.5
    ys_ = top + (np.arange(N) + 0.5) * hgt / N - 0.5
    from scipy.ndimage import map_coordinates
    Y, X = np.meshgrid(ys_, xs_, indexing='ij')
    out = map_coordinates(a, [Y, X], order=1, cval=0)
    return out.astype(np.float32)

def reject_sample(rng, cap_px):
    S = 4
    W = int(cap_px * S * 3)
    img = Image.new('L', (W, W), 0)
    d = ImageDraw.Draw(img)
    ox, oy = W / 3, W / 3
    cap = cap_px * S
    lw = max(1, int(cap * rng.uniform(0.07, 0.16)))
    k = rng.integers(0, 6)
    if k == 0:  # ring (terminal circle)
        r = cap * rng.uniform(0.25, 0.7)
        c = (ox + cap * 0.4, oy + cap * 0.5)
        d.ellipse([c[0] - r, c[1] - r, c[0] + r, c[1] + r], outline=255, width=lw)
    elif k == 1:  # dot
        r = cap * rng.uniform(0.15, 0.4)
        c = (ox + cap * 0.4, oy + cap * rng.uniform(0.2, 0.9))
        d.ellipse([c[0] - r, c[1] - r, c[0] + r, c[1] + r], fill=255)
    elif k == 2:  # long line through the band
        y = oy + cap * rng.uniform(-0.2, 1.2)
        d.line([(ox - cap, y), (ox + cap * 2, y + cap * rng.uniform(-0.1, 0.1))], fill=255, width=lw)
    elif k == 3:  # tall vertical line beyond the band
        x = ox + cap * 0.4
        d.line([(x, oy - cap), (x, oy + cap * 2)], fill=255, width=lw)
    elif k == 4:  # random scribble
        pts = [(ox + rng.uniform(-0.2, 1) * cap, oy + rng.uniform(-0.3, 1.3) * cap) for _ in range(rng.integers(3, 6))]
        d.line(pts, fill=255, width=lw)
    else:  # contact symbol fragments / crosses
        x = ox + cap * 0.4
        d.line([(x, oy - 0.3 * cap), (x, oy + 1.3 * cap)], fill=255, width=lw)
        d.line([(x - 0.5 * cap, oy + 0.5 * cap), (x + 0.5 * cap, oy + 0.5 * cap)], fill=255, width=lw)
    return degrade_and_cut(img, oy, oy + cap, cap, S, rng, xjit=0.2)

def main():
    seed = int(sys.argv[1])
    rng = np.random.default_rng(seed)
    n = int(__import__("os").environ.get("NS", "60000"))
    X = np.zeros((n, N, N), np.uint8)
    Y = np.zeros(n, np.int16)
    i = 0
    while i < n:
        cap_px = rng.uniform(7, 34)
        r = rng.random()
        if r < 0.10:
            s = reject_sample(rng, cap_px)
            lab = REJECT
        else:
            ci = rng.integers(0, len(CHARS))
            ch = CHARS[ci]
            weight = int(rng.integers(-1, 3)) if cap_px > 14 else int(rng.integers(0, 2))
            if HERSHEY and rng.random() < 0.3:
                res = render_hershey(HERSHEY[rng.integers(0, len(HERSHEY))], ch, cap_px, rng.uniform(-0.5, 1.5))
            else:
                res = render_ttf(TTF[rng.integers(0, len(TTF))], ch, cap_px, weight)
            if res is None:
                continue
            img, ct, bs, cap, S = res
            # horizontal squeeze/stretch (narrow fonts)
            sx = rng.uniform(0.8, 1.15)
            if abs(sx - 1) > 0.02:
                img = img.resize((int(img.width * sx), img.height))
            # slight italic/rotation
            ang = rng.normal(0, 1.2)
            img = img.rotate(ang, resample=Image.BILINEAR, center=(img.width / 2, (ct + bs) / 2))
            partial = None
            lab = ci
            if rng.random() < 0.06 and ch not in ".,'-:;":
                partial = int(rng.integers(0, 2)); lab = REJECT
            s = degrade_and_cut(img, ct, bs, cap, S, rng, partial=partial)
        if s is None:
            continue
        X[i] = (s * 255).astype(np.uint8)
        Y[i] = lab
        i += 1
    np.savez_compressed(f'data_{seed}.npz', X=X, Y=Y)

if __name__ == '__main__':
    main()
