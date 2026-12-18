import sys, os
sys.path.insert(0, '/root/work/fmt/py/site')
from PIL import Image, ImageSequence
import numpy as np
D = '/root/work/fmt/corp/img/'
n = bad = 0
stats = {}
for line in open(D + 'manifest.tsv'):
    name, fmt, desc = line.rstrip('\n').split('\t')
    if not os.path.exists(D + name + '.raw'): continue
    raw = open(D + name + '.raw', 'rb').read()
    n += 1
    if raw.startswith(b'ERR'):
        bad += 1; print('ERR', name, fmt, desc[:120], raw[:100]); continue
    nl = raw.index(b'\n'); w, h, nf, loop = map(int, raw[:nl].split()); p = nl + 1
    try:
        im = Image.open(D + name)
        frames = []
        durs = []
        for f in ImageSequence.Iterator(im):
            frames.append(np.array(f.convert('RGBA')))
            durs.append(f.info.get('duration', 0))
    except Exception as e:
        print('PILFAIL', name, repr(e)[:100]); continue
    if (im.width, im.height) != (w, h) or len(frames) != nf:
        bad += 1; print('SHAPE', name, fmt, desc[:150], (im.width, im.height, len(frames)), (w, h, nf)); continue
    if fmt in ('gif','apng') or 'I;16' in desc: continue
    lossless = fmt in ('png', 'apng', 'gif') or ("'lossless': True" in desc)
    tol = 0 if lossless else (3 if fmt.startswith('avif') else 0)
    if fmt == 'webpanim': tol = 1
    if fmt == 'webpanim' and "'allow_mixed': True" in desc: tol = 0
    for k in range(nf):
        dur = int.from_bytes(raw[p:p + 4], 'little'); p += 4
        got = np.frombuffer(raw[p:p + w * h * 4], dtype=np.uint8).reshape(h, w, 4); p += w * h * 4
        want = frames[k]
        g = got.astype(np.int32); wn = want.astype(np.int32)
        # ignore colour of fully transparent pixels
        mask = (g[..., 3] == 0) & (wn[..., 3] == 0)
        diff = np.abs(g - wn); diff[mask] = 0
        if fmt.startswith('avif'): diff[..., :3] = diff[..., :3] * np.minimum(g[..., 3:4], wn[..., 3:4]) // 255; diff[:, -1] = 0
        m = int(diff.max()) if diff.size else 0
        stats.setdefault(fmt, []).append(m)
        if m > tol:
            bad += 1; ys, xs = np.nonzero(diff.max(-1) > tol)
            print('DIFF', name, fmt, 'frame', k, 'max', m, 'npix', len(ys), 'first', (int(xs[0]), int(ys[0])), got[ys[0], xs[0]], want[ys[0], xs[0]], desc[:200]); break
        if fmt != 'avifanim' and dur != durs[k] and not (fmt == 'gif' and nf == 1):
            print('DUR', name, fmt, k, dur, durs[k], desc[:100])
print(n, 'files', bad, 'bad', {k: (len(v), max(v)) for k, v in stats.items()})
