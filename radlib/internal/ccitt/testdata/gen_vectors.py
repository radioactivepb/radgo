#!/usr/bin/env python3
"""Generate CCITT test vectors for radlib/internal/ccitt.

Needs Pillow built with libtiff. Draws bitonal test pages, saves each as a
TIFF with libtiff's CCITT encoders (compression 2, 3 1D, 3 2D and 4), and
writes the strip's compressed bytes (NAME.bin), the expected packed rows
(NAME.raw, 0 = black, as PDF's default) and vectors.json with the decode
parameters. The pages are made here, so the files carry no outside licence.

Run from this directory: python3 gen_vectors.py
"""
import io, json, random
from PIL import Image, ImageDraw, TiffImagePlugin

def page(w, h, seed):
    rnd = random.Random(seed)
    im = Image.new("1", (w, h), 1)
    d = ImageDraw.Draw(im)
    for _ in range(40):
        x0, y0 = rnd.randrange(w), rnd.randrange(h)
        x1, y1 = x0 + rnd.randrange(1, max(2, w // 3)), y0 + rnd.randrange(1, max(2, h // 4))
        if rnd.random() < 0.5:
            d.rectangle([x0, y0, x1, y1], fill=0)
        else:
            d.ellipse([x0, y0, x1, y1], outline=0, width=rnd.randrange(1, 4))
    for _ in range(20):
        d.text((rnd.randrange(w), rnd.randrange(h)), "Fax 1234 radgo", fill=0)
    # Single isolated pixels and a black edge column exercise short runs.
    for _ in range(50):
        im.putpixel((rnd.randrange(w), rnd.randrange(h)), 0)
    for y in range(0, h, 3):
        im.putpixel((0, y), 0)
        im.putpixel((w - 1, y), 0)
    return im

def strip(data):
    im = Image.open(io.BytesIO(data))
    offs = im.tag_v2[273]
    counts = im.tag_v2[279]
    return b"".join(data[o:o + c] for o, c in zip(offs, counts))

cases = [
    # name, width, height, seed, compression, T4Options, params
    ("g4_small", 61, 40, 1, "group4", None, dict(K=-1)),
    ("g4_page", 400, 300, 2, "group4", None, dict(K=-1)),
    ("g4_wide", 3000, 24, 3, "group4", None, dict(K=-1)),
    ("g3_1d", 400, 300, 4, "group3", 0, dict(K=0, EndOfLine=True)),
    ("g3_2d", 400, 300, 5, "group3", 1, dict(K=4, EndOfLine=True)),
    ("g3_1d_wide", 3000, 20, 6, "group3", 0, dict(K=0, EndOfLine=True)),
    ("mh_aligned", 203, 90, 7, "tiff_ccitt", None, dict(K=0, ByteAlign=True)),
]

meta = []
for name, w, h, seed, comp, t4, params in cases:
    im = page(w, h, seed)
    buf = io.BytesIO()
    info = TiffImagePlugin.ImageFileDirectory_v2()
    info[278] = h  # one strip
    if t4 is not None:
        info[292] = t4
    # Through Pillow, libtiff codes Pillow's 1 bits (white) as black runs:
    # save the inverse so that the coded page is the page drawn.
    inv = Image.frombytes("1", im.size, bytes(b ^ 0xFF for b in im.tobytes()))
    inv.save(buf, "TIFF", compression=comp, tiffinfo=info)
    data = strip(buf.getvalue())
    open(name + ".bin", "wb").write(data)
    # Expected rows: 0 = black, unused bits at a row's end white (1).
    raw = bytearray(im.tobytes())
    stride = (w + 7) // 8
    if w % 8:
        pad = 0xFF >> (w % 8)
        for y in range(h):
            raw[y * stride + stride - 1] |= pad
    open(name + ".raw", "wb").write(bytes(raw))
    p = dict(Columns=w, Rows=h)
    p.update(params)
    meta.append(dict(name=name, params=p))
json.dump(meta, open("vectors.json", "w"), indent=1)
