# Regenerates the ICO and CUR test files and their expected images.
#
#   python3 -I gen.py   (in this directory; needs Pillow and ImageMagick's convert)
#
# Every file is made by this script from a procedural image, so it holds
# no third-party content. For each file, <name>.<i>.png is entry i as
# Pillow decodes it (IcoFile.frame), converted to RGBA; the Go test
# decodes each entry with DecodeEntry and compares. Pillow 13.0.0 and
# ImageMagick 6.9.12 made the checked-in files.
import os, subprocess
from PIL import Image, IcoImagePlugin

def src(n, alpha=True):
    im = Image.new("RGBA", (n, n))
    px = im.load()
    for y in range(n):
        for x in range(n):
            a = 255
            if alpha:
                a = 0 if (x + y) % 7 == 0 else (x * 255 // max(1, n - 1))
            px[x, y] = ((x * 7) % 256, (y * 11) % 256, ((x ^ y) * 5) % 256, a)
    return im

def expect(name):
    import struct
    data = open(name, "rb").read()
    n = struct.unpack("<H", data[4:6])[0]
    offsets = [struct.unpack("<I", data[18 + 16 * i:22 + 16 * i])[0] for i in range(n)]
    with open(name, "rb") as f:
        ico = IcoImagePlugin.IcoFile(f)
        # Pillow sorts its entries; name the PNGs by directory index.
        for j, e in enumerate(ico.entry):
            i = offsets.index(e.offset)
            ico.frame(j).convert("RGBA").save("%s.%d.png" % (name, i))

src(48).save("pil-png.ico", sizes=[(16, 16), (32, 32), (48, 48)])
expect("pil-png.ico")
src(32).save("pil-bmp.ico", sizes=[(16, 16), (32, 32)], bitmap_format="bmp")
expect("pil-bmp.ico")

src(256).save("_src.png")
subprocess.run(["convert", "_src.png", "-define", "icon:auto-resize=256,48,16", "im-multi.ico"], check=True)
expect("im-multi.ico")
os.remove("_src.png")
