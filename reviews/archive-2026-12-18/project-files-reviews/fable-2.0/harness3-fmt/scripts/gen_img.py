import sys, random, os, io
sys.path.insert(0, '/root/work/fmt/py/site')
from PIL import Image, ImageDraw
import numpy as np
seed = int(sys.argv[1]); N = int(sys.argv[2])
rnd = random.Random(seed); nr = np.random.default_rng(seed)
D = '/root/work/fmt/corp/img/'
man = open(D + 'manifest.tsv', 'a')
def mkimg(w, h, alpha, kind=None):
    kind = kind or rnd.choice(['noise', 'grad', 'flat', 'shapes', 'photo', 'fewcolors'])
    if kind == 'noise': a = nr.integers(0, 256, (h, w, 4), dtype=np.uint8)
    elif kind == 'flat': a = np.full((h, w, 4), [rnd.randrange(256) for _ in range(4)], dtype=np.uint8)
    elif kind == 'fewcolors':
        pal = nr.integers(0, 256, (rnd.choice([2, 3, 5, 16, 40]), 4), dtype=np.uint8)
        a = pal[nr.integers(0, len(pal), (h, w))]
        if rnd.random() < .5: a = np.repeat(np.repeat(a[::4, ::4], 4, 0), 4, 1)[:h, :w]
    else:
        y, x = np.mgrid[0:h, 0:w]
        a = np.stack([(x * 255 // max(1, w - 1)), (y * 255 // max(1, h - 1)), ((x + y) * 7 % 256), (255 - x * 200 // max(1, w - 1))], -1).astype(np.uint8)
        if kind == 'photo':
            a = (a.astype(np.int32) + nr.integers(-12, 13, a.shape)).clip(0, 255).astype(np.uint8)
    im = Image.fromarray(a, 'RGBA')
    if kind == 'shapes':
        d = ImageDraw.Draw(im)
        for _ in range(rnd.randint(1, 12)):
            x0, y0 = rnd.randrange(w), rnd.randrange(h)
            c = tuple(rnd.randrange(256) for _ in range(4))
            if rnd.random() < .5: d.rectangle([x0, y0, x0 + rnd.randrange(1, w + 1), y0 + rnd.randrange(1, h + 1)], fill=c)
            else: d.ellipse([x0, y0, x0 + rnd.randrange(1, w + 1), y0 + rnd.randrange(1, h + 1)], fill=c)
    if alpha == 'none': im = im.convert('RGB')
    elif alpha == 'binary':
        a = np.array(im); a[..., 3] = np.where(a[..., 3] > 128, 255, 0); im = Image.fromarray(a, 'RGBA')
    elif alpha == 'zeroes':
        a = np.array(im); a[..., 3] = np.where(nr.random((h, w)) > .5, 0, a[..., 3]); im = Image.fromarray(a, 'RGBA')
    return im
for i in range(N):
    name = f'{seed}_{i:05d}'
    w = rnd.choice([1, 2, 3, 7, 15, 16, 17, 31, 32, 33, 64, 100, 129, 255, 256, 257, 400, 513])
    h = rnd.choice([1, 2, 3, 8, 15, 16, 17, 33, 64, 77, 128, 130, 255, 300])
    alpha = rnd.choice(['none', 'none', 'full', 'binary', 'zeroes'])
    fmt = rnd.choice(['webp', 'webp', 'webp', 'webpanim', 'webpanim', 'apng', 'png', 'gif', 'avif', 'avif', 'avifanim'])
    desc = ''
    try:
        if fmt == 'webp':
            im = mkimg(w, h, alpha)
            kw = dict(lossless=rnd.random() < .5, quality=rnd.choice([0, 10, 50, 75, 90, 100]), method=rnd.randint(0, 6), exact=rnd.random() < .5, alpha_quality=rnd.choice([0, 50, 100]))
            if rnd.random() < .2 and not kw['lossless']: kw['quality'] = 100; kw['sharp_yuv'] = True if False else None; kw.pop('sharp_yuv')
            im.save(D + name + '.webp', **kw); desc = str(kw); ext = 'webp'
        elif fmt == 'webpanim':
            nf = rnd.randint(2, 8)
            base = mkimg(w, h, alpha)
            frames = [base]
            for _ in range(nf - 1):
                f = frames[-1].copy() if rnd.random() < .7 else mkimg(w, h, alpha)
                if rnd.random() < .8:
                    patch = mkimg(rnd.randint(1, w), rnd.randint(1, h), alpha)
                    f.paste(patch, (rnd.randrange(w), rnd.randrange(h)))
                frames.append(f)
            kw = dict(lossless=rnd.random() < .5, quality=rnd.choice([10, 50, 90]), method=rnd.randint(0, 4), minimize_size=rnd.random() < .5, allow_mixed=rnd.random() < .4, loop=rnd.choice([0, 1, 5]), duration=[rnd.choice([0, 10, 40, 100, 1000]) for _ in range(nf)], kmin=rnd.choice([0, 1, 3]), kmax=rnd.choice([0, 2, 5]), exact=rnd.random() < .5)
            if rnd.random() < .3: kw['background'] = tuple(rnd.randrange(256) for _ in range(4))
            frames[0].save(D + name + '.webp', save_all=True, append_images=frames[1:], **kw); desc = str(kw); ext = 'webp'
        elif fmt in ('apng', 'png'):
            mode = rnd.choice(['RGBA', 'RGB', 'P', 'L', 'LA', 'I;16', '1', 'Ptrans'])
            def conv(im):
                if mode == 'Ptrans':
                    p = im.convert('RGB').quantize(rnd.choice([2, 4, 16, 256])); p.info['transparency'] = rnd.randrange(2); return p
                if mode == 'P': return im.convert('RGB').quantize(rnd.choice([2, 4, 16, 200]))
                if mode == 'I;16': return im.convert('L').convert('I;16')
                return im.convert(mode)
            if fmt == 'png':
                conv(mkimg(w, h, alpha)).save(D + name + '.png', optimize=rnd.random() < .3); desc = mode
            else:
                if mode in ('I;16', '1'): mode = 'RGBA'
                nf = rnd.randint(2, 7)
                frames = [conv(mkimg(w, h, alpha)) for _ in range(nf)]
                kw = dict(duration=[rnd.choice([0, 10, 40, 100]) for _ in range(nf)], loop=rnd.choice([0, 3]), disposal=[rnd.choice([0, 1, 2]) for _ in range(nf)], blend=[rnd.choice([0, 1]) for _ in range(nf)])
                if rnd.random() < .3: kw['default_image'] = True
                frames[0].save(D + name + '.png', save_all=True, append_images=frames[1:], **kw); desc = mode + ' ' + str(kw)
            ext = 'png'
        elif fmt == 'gif':
            nf = rnd.randint(1, 7)
            frames = [mkimg(w, h, rnd.choice(['none', 'binary'])) for _ in range(nf)]
            kw = dict(duration=[rnd.choice([0, 20, 100]) for _ in range(nf)], disposal=[rnd.choice([0, 1, 2, 3]) for _ in range(nf)], loop=rnd.choice([0, 2]), optimize=rnd.random() < .5, interlace=rnd.random() < .3)
            if nf == 1: kw = dict(interlace=rnd.random() < .5)
            frames[0].save(D + name + '.gif', save_all=nf > 1, append_images=frames[1:], **kw); desc = str(kw); ext = 'gif'
        elif fmt in ('avif', 'avifanim'):
            kw = dict(quality=rnd.choice([10, 50, 80, 100]), subsampling=rnd.choice(['4:2:0', '4:2:2', '4:4:4', '4:0:0']), speed=rnd.randint(6, 10), range=rnd.choice(['full', 'limited']), codec='aom')
            if rnd.random() < .3: kw['tile_rows'] = 1; kw['tile_cols'] = 1
            if rnd.random() < .2: kw['alpha_premultiplied'] = True
            if rnd.random() < .2: kw['autotiling'] = True
            if w < 8 or h < 8: w, h = max(w, 8), max(h, 8)
            if fmt == 'avif':
                mkimg(w, h, alpha).save(D + name + '.avif', **kw)
            else:
                nf = rnd.randint(2, 5)
                fr = [mkimg(w, h, alpha, 'photo') for _ in range(nf)]
                fr[0].save(D + name + '.avif', save_all=True, append_images=fr[1:], duration=rnd.choice([40, 100]), **kw)
            desc = str(kw); ext = 'avif'
    except Exception as e:
        print('genfail', fmt, repr(e)[:150]); continue
    man.write(f'{name}.{ext}\t{fmt}\t{w}x{h} {alpha} {desc}\n')
