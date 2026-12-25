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
import ctypes, json, os, subprocess, sys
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

def fax_page(w, h):
    """A page of short and long runs, blank rows and black edges, as packed
    rows with 1 for black."""
    rows = []
    for y in range(h):
        row = bytearray((w + 7) // 8)
        for x in range(w):
            on = (x * x // 40 + y * y // 9) % 11 < 3 or (x // 20 + y // 6) % 4 == 0 or x == w - 1 and y % 3 == 0
            if y % 16 == 5 or not on and (x * 7 + y * 3) % 41:
                continue
            row[x // 8] |= 0x80 >> x % 8
        rows.append(bytes(row))
    return rows

def fax(name, comp, w=203, h=60, photometric=0, fill=1, rows_per_strip=None, tile=None, t4=None):
    """Writes a CCITT page with libtiff itself, which Pillow and ImageMagick
    do not let choose all the options."""
    lib = ctypes.CDLL("libtiff.so.6")
    lib.TIFFOpen.restype = ctypes.c_void_p
    for f in ("TIFFWriteEncodedStrip", "TIFFWriteEncodedTile"):
        getattr(lib, f).argtypes = [ctypes.c_void_p, ctypes.c_uint32, ctypes.c_char_p, ctypes.c_ssize_t]
        getattr(lib, f).restype = ctypes.c_ssize_t
    lib.TIFFClose.argtypes = [ctypes.c_void_p]
    t = ctypes.c_void_p(lib.TIFFOpen(name.encode(), b"w"))
    def tag(n, v):
        assert lib.TIFFSetField(t, ctypes.c_uint32(n), ctypes.c_uint32(v)) == 1, n
    for n, v in [(256, w), (257, h), (258, 1), (259, comp), (262, photometric), (266, fill), (277, 1), (284, 1)]:
        tag(n, v)
    if t4 is not None:
        tag(292, t4)
    rows = fax_page(w, h)
    if photometric == 1:  # a 1 is white: invert, so that every page looks the same
        rows = [bytes(b ^ 0xFF for b in r) for r in rows]
    def write(f, n, data):
        assert f(t, n, data, len(data)) >= 0
    if tile:
        tag(322, tile)
        tag(323, tile)
        n = 0
        for y0 in range(0, h, tile):
            for x0 in range(0, w, tile):
                data = b""
                for y in range(y0, y0 + tile):
                    r = rows[y] if y < h else b""
                    data += r[x0 // 8:(x0 + tile) // 8].ljust(tile // 8, b"\0")
                write(lib.TIFFWriteEncodedTile, n, data)
                n += 1
    else:
        rps = rows_per_strip or h
        tag(278, rps)
        for n in range((h + rps - 1) // rps):
            write(lib.TIFFWriteEncodedStrip, n, b"".join(rows[n * rps:(n + 1) * rps]))
    lib.TIFFClose(t)
    expect(name)

def libtiff(name, tags):
    """Opens a new file with libtiff itself and sets its tags; returns the
    library and the handle."""
    lib = ctypes.CDLL("libtiff.so.6")
    lib.TIFFOpen.restype = ctypes.c_void_p
    for f in ("TIFFWriteEncodedStrip", "TIFFWriteRawStrip"):
        getattr(lib, f).argtypes = [ctypes.c_void_p, ctypes.c_uint32, ctypes.c_char_p, ctypes.c_ssize_t]
        getattr(lib, f).restype = ctypes.c_ssize_t
    lib.TIFFClose.argtypes = [ctypes.c_void_p]
    t = ctypes.c_void_p(lib.TIFFOpen(name.encode(), b"w"))
    for n, v in tags:
        assert lib.TIFFSetField(t, ctypes.c_uint32(n), ctypes.c_uint32(v)) == 1, n
    return lib, t

def jpeg_white_is_zero(name):
    """A grey JPEG page where 0 is white."""
    data = src().convert("L").tobytes()
    lib, t = libtiff(name, [(256, W), (257, H), (258, 8), (259, 7), (262, 0), (277, 1), (278, H), (284, 1)])
    assert lib.TIFFWriteEncodedStrip(t, 0, data, len(data)) >= 0
    lib.TIFFClose(t)
    expect(name, tol=1)

def fax_empty_runs(name):
    """A Group 4 page with the empty runs some writers code, which libtiff
    keeps: a row that starts with two of them, a next row whose pass steps
    over them, and a vertical code that ends a run where it began."""
    H_, V0, VL1, P, EOL = "001", "1", "010", "0001", "000000000001"
    w0, w1, w2, w5 = "00110101", "000111", "0111", "1100"
    b0, b2 = "0000110111", "11"
    rows = [H_ + w0 + b0 + H_ + w2 + b2 + V0,
            P + H_ + w1 + b2 + V0,
            H_ + w5 + b2 + V0,
            H_ + w2 + b2 + VL1 + V0 + V0]
    bits = "".join(rows) + EOL + EOL
    bits += "0" * (-len(bits) % 8)
    data = bytes(int(bits[i:i + 8], 2) for i in range(0, len(bits), 8))
    lib, t = libtiff(name, [(256, 8), (257, len(rows)), (258, 1), (259, 4), (262, 0), (277, 1), (278, len(rows))])
    assert lib.TIFFWriteRawStrip(t, 0, data, len(data)) == len(data)
    lib.TIFFClose(t)
    expect(name)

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
# JPEG pages with four components, which libtiff writes with no Adobe
# marker to say what they are.
rgb.convert("CMYK").save("pil-cmyk-jpeg.tif", compression="jpeg", quality=95)
expect("pil-cmyk-jpeg.tif", tol=1)
src(True).save("pil-rgba-jpeg.tif", compression="jpeg", quality=95)
expect("pil-rgba-jpeg.tif", tol=1)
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

# libtiff's CCITT encoders.
fax("fax-rle.tif", 2)
fax("fax-rle-strips-fill2-ph1.tif", 2, photometric=1, fill=2, rows_per_strip=7)
fax("fax-g3-1d.tif", 3, t4=0, rows_per_strip=25)
fax("fax-g3-2d-align.tif", 3, t4=5, rows_per_strip=25)
fax("fax-g3-2d-fill2-ph1.tif", 3, photometric=1, fill=2, t4=1)
fax("fax-g4.tif", 4)
fax("fax-g4-strips-fill2.tif", 4, fill=2, rows_per_strip=16)
fax("fax-g4-ph1.tif", 4, photometric=1)
fax("fax-g4-wide.tif", 4, w=6000, h=6)
fax("fax-g4-tiles.tif", 4, tile=64)

# What libtiff reads and other writers do not make.
jpeg_white_is_zero("lt-jpeg-gray-ph0.tif")
fax_empty_runs("fax-g4-empty-runs.tif")

json.dump(manifest, open("manifest.json", "w"), indent=1, sort_keys=True)
