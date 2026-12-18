# Regenerates the BMP test files and their expected images.
#
#   python3 -I gen.py   (in this directory; needs Pillow and ImageMagick's convert)
#
# Every file here is made by this script from a procedural 13x7 image, so
# it carries no third-party content. The expected image for each file,
# <name>.png, is that file decoded by Pillow and converted to RGBA (by
# expect_bitfields for the 16-bit bit-field files, see there); the Go test
# decodes <name>.bmp and compares. Pillow 13.0.0 and ImageMagick
# 6.9.12 were used for the checked-in files.
import os, subprocess
from PIL import Image

W, H = 13, 7

def src(colors=None, alpha=False):
    im = Image.new("RGBA", (W, H))
    for y in range(H):
        for x in range(W):
            r, g, b = (x * 19) % 256, (y * 37) % 256, ((x + y) * 23) % 256
            a = 255 if not alpha else (x * 20 + y * 3) % 256
            im.putpixel((x, y), (r, g, b, a))
    if colors:
        im = im.convert("RGB").quantize(colors).convert("RGBA")
    return im

def expect(name):
    Image.open(name + ".bmp").convert("RGBA").save(name + ".png")

def expect_bitfields(name):
    # Pillow and ImageMagick scale an n-bit field to 8 bits by shifting
    # (4 -> 32 for 5 bits); browsers (Chromium BMPImageReader) round
    # v*255/(2^n-1) (4 -> 33), and read a 1-bit alpha as 0 or 255. So for
    # 16-bit bit-field files the expected image comes from this small
    # independent reader of the V5 masks, written from the rule, not from
    # the Go code.
    import struct
    b = open(name + ".bmp", "rb").read()
    off = struct.unpack("<I", b[10:14])[0]
    w, h = struct.unpack("<ii", b[18:26])
    masks = struct.unpack("<IIII", b[54:70])
    def chan(v, m):
        if m == 0:
            return None
        s = (m & -m).bit_length() - 1
        n = (m >> s).bit_length()
        return round(((v & m) >> s) * 255 / ((1 << n) - 1))
    stride = (w * 16 + 31) // 32 * 4
    im = Image.new("RGBA", (w, h))
    vals = []
    for y in range(h):
        for x in range(w):
            v = struct.unpack("<H", b[off + y * stride + 2 * x:][:2])[0]
            vals.append((x, h - 1 - y, [chan(v, m) for m in masks]))
    any_alpha = any(c[3] for _, _, c in vals if c[3] is not None)
    for x, y, c in vals:
        a = 255 if c[3] is None or not any_alpha else c[3]
        im.putpixel((x, y), (c[0], c[1], c[2], a))
    im.save(name + ".png")

def magick(name, im, fmt, *args, oracle=expect):
    im.save("_src.png")
    subprocess.run(["convert", "_src.png", *args, fmt + ":" + name + ".bmp"], check=True)
    os.remove("_src.png")
    oracle(name)

# Pillow writers.
src(2).convert("1").save("pil-1bit.bmp"); expect("pil-1bit")
src(200).convert("L").save("pil-gray8.bmp"); expect("pil-gray8")
src(16).convert("RGB").quantize(16).save("pil-pal4.bmp"); expect("pil-pal4")
src(200).convert("RGB").quantize(200).save("pil-pal8.bmp"); expect("pil-pal8")
src().convert("RGB").save("pil-rgb24.bmp"); expect("pil-rgb24")

# ImageMagick writers: OS/2 1.x (BMP2), BITMAPINFOHEADER (BMP3), V5 (BMP).
magick("im-os2-pal8", src(200).convert("RGB"), "BMP2", "-type", "Palette")
magick("im-os2-rgb24", src().convert("RGB"), "BMP2", "-type", "TrueColor")
magick("im-bmp3-pal4", src(12).convert("RGB"), "BMP3", "-colors", "12", "-type", "Palette")
magick("im-bmp3-rle8", src(200).convert("RGB"), "BMP3", "-type", "Palette", "-compress", "RLE")
magick("im-bmp3-rgb24", src().convert("RGB"), "BMP3", "-type", "TrueColor")
magick("im-v5-rgba32", src(alpha=True), "BMP", "-type", "TrueColorAlpha")
magick("im-v5-rgb565", src().convert("RGB"), "BMP", "-define", "bmp:subtype=RGB565", oracle=expect_bitfields)
magick("im-v5-argb4444", src(alpha=True), "BMP", "-define", "bmp:subtype=ARGB4444", oracle=expect_bitfields)
magick("im-v5-argb1555", src(alpha=True), "BMP", "-define", "bmp:subtype=ARGB1555", oracle=expect_bitfields)
magick("im-bmp3-1bit", src(2).convert("RGB"), "BMP3", "-type", "Bilevel")
