# Regenerates the TIFF test files and what Pillow decodes from them.
#
#   python3 -I gen.py          (in this directory; needs Pillow and ImageMagick's convert)
#   python3 -I gen.py check DIR  (Pillow decodes every .tif the Go test wrote to DIR)
#
# Every file is made here from a procedural 23x17 image, so none holds
# third-party content. Pillow 13.0.0 (with libtiff 4.5) and ImageMagick
# 6.9.12 (libtiff 4.5.1) wrote the checked-in files. For each file and
# page, <name>.<page>.png is Pillow's decode converted to RGBA (16-bit
# grey kept as 16-bit grey), or for CMYK pages <name>.<page>.cmyk is Pillow's raw CMYK bytes. manifest.json
# lists the files with the tolerance per channel the Go test allows:
# 0 for lossless data, 1 where Pillow reduces 16-bit samples or
# unpremultiplies, more for JPEG (libjpeg and image/jpeg differ in IDCT
# and upsampling).
import json, os, subprocess, sys
from PIL import Image

W, H = 23, 17

def src(alpha=False):
    im = Image.new("RGBA", (W, H))
    px = im.load()
    for y in range(H):
        for x in range(W):
            a = 255 if not alpha else (x * 11 + y * 5) % 256
            px[x, y] = ((x * 11) % 256, (y * 15) % 256, ((x + y) * 7) % 256, a)
    return im

manifest = {}

def expect(name, tol=0):
    im = Image.open(name)
    pages = 0
    while True:
        if im.mode == "CMYK":
            open("%s.%d.cmyk" % (name, pages), "wb").write(im.tobytes())
        elif im.mode.startswith("I;16"):
            # Pillow's I;16 to RGBA clips at 255; keep the 16-bit grey.
            im.save("%s.%d.png" % (name, pages))
        else:
            im.convert("RGBA").save("%s.%d.png" % (name, pages))
        pages += 1
        try:
            im.seek(pages)
        except EOFError:
            break
    manifest[name] = {"pages": pages, "tol": tol}

def magick(name, im, *args, tol=0, inputs=None):
    im.save("_src.png")
    subprocess.run(["convert", *(inputs or ["_src.png"]), *args, name], check=True)
    os.remove("_src.png")
    expect(name, tol)

def check(dir):
    for f in sorted(os.listdir(dir)):
        if f.endswith(".tif"):
            im = Image.open(os.path.join(dir, f))
            im.load()
            print(f, im.mode, im.size)

if len(sys.argv) > 2 and sys.argv[1] == "check":
    check(sys.argv[2])
    sys.exit(0)

rgb = src().convert("RGB")
# Pillow (libtiff) writers.
for comp in ["raw", "tiff_lzw", "tiff_adobe_deflate", "packbits"]:
    n = "pil-rgb-%s.tif" % comp
    rgb.save(n, compression=comp)
    expect(n)
rgb.save("pil-rgb-jpeg.tif", compression="jpeg", quality=90)
expect("pil-rgb-jpeg.tif", tol=12)
src(True).save("pil-rgba-lzw.tif", compression="tiff_lzw")
expect("pil-rgba-lzw.tif")
rgb.convert("L").save("pil-gray-deflate.tif", compression="tiff_adobe_deflate")
expect("pil-gray-deflate.tif")
rgb.convert("1").save("pil-bilevel.tif")
expect("pil-bilevel.tif")
rgb.quantize(40).save("pil-palette-lzw.tif", compression="tiff_lzw")
expect("pil-palette-lzw.tif")

# ImageMagick writers: tiles, predictor, planar, fill order, depths,
# CMYK, associated alpha, big-endian, several pages.
magick("im-tiles-lzw.tif", rgb, "-compress", "LZW", "-define", "tiff:tile-geometry=16x16")
magick("im-tiles-zip-pred.tif", rgb, "-compress", "Zip", "-define", "tiff:predictor=2", "-define", "tiff:tile-geometry=16x16")
magick("im-strips-lzw-pred.tif", rgb, "-compress", "LZW", "-define", "tiff:predictor=2", "-define", "tiff:rows-per-strip=3")
magick("im-planar-lzw.tif", rgb, "-compress", "LZW", "-interlace", "Plane")
magick("im-msb.tif", rgb, "-define", "tiff:endian=msb", "-compress", "None")
magick("im-gray4.tif", rgb, "-colorspace", "Gray", "-depth", "4", "-compress", "None")
magick("im-gray16-lzw.tif", rgb, "-colorspace", "Gray", "-depth", "16", "-compress", "LZW", "-define", "tiff:predictor=2", tol=1)
magick("im-rgb16-zip.tif", rgb, "-depth", "16", "-compress", "Zip", tol=1)
magick("im-cmyk.tif", rgb, "-colorspace", "CMYK", "-compress", "LZW")
magick("im-rgba-assoc.tif", src(True), "-define", "tiff:alpha=associated", "-compress", "LZW", tol=1)
magick("im-bilevel-fill2.tif", rgb, "-type", "Bilevel", "-depth", "1", "-define", "tiff:fill-order=lsb", "-compress", "None")
magick("im-palette4.tif", rgb, "-colors", "12", "-type", "Palette", "-compress", "RLE")
magick("im-pages.tif", rgb, "-compress", "LZW", inputs=["_src.png", "-negate", "_src.png", "-flip"])

json.dump(manifest, open("manifest.json", "w"), indent=1, sort_keys=True)
