#!/usr/bin/env python3
"""Makes images.pdf and poppler.png, the test data of image_test.go.

    python3 -I gen.py OUTDIR

Needs Pillow (made with 13.0.0) and poppler's pdftoppm (made with 24.02.0).
images.pdf has one page for each case, W x H points, that draws one image of
its own over the whole page, so that pdftoppm at 72 dpi paints one pixel for
each sample. poppler.png is those pages below each other. The page's /Case
entry is the name of the case and /Tol how much a channel may differ:
0 or 1 for lossless data, more for JPEG, where libjpeg and image/jpeg differ
in the IDCT and in the scaling of chroma. A /Like entry names another case
whose part of poppler.png the image must match, where poppler itself is wrong
(24.02 garbles 16-bit samples with predictor 2) or refuses the image. A /Raw
entry is a stream of the CMYK samples that the image must decode to, since
poppler converts CMYK to RGB in its own way; for JPEG, Pillow (libjpeg)
decoded them.

Every pixel is made here, so the files hold nobody else's content.
"""
import io, os, struct, subprocess, sys, zlib
from PIL import Image, ImageCms

W, H = 29, 23
out = sys.argv[1]

objs = []  # bodies of objects 3, 4, ...

def obj(body):
    objs.append(body)
    return b"%d 0 R" % (len(objs) + 2)

def stream(d, data):
    return obj(b"<< %s /Length %d >>\nstream\n%s\nendstream" % (d.encode() if isinstance(d, str) else d, len(data), data))

pages = []

# A little smaller than the page: poppler widens an image to the whole pixels
# it touches, so one of W x H points would be scaled to W+1 pixels.
CM = b"%.1f 0 0 %.1f 0.25 0.25 cm " % (W - 0.5, H - 0.5)

def page(name, xobj, tol=0, content=None, like=None, raw=None):
    c = content or CM + b"/I Do"
    extra = b""
    if like:
        extra += b" /Like /" + like.encode()
    if raw is not None:
        extra += b" /Raw " + stream("/Filter /FlateDecode", zlib.compress(raw, 9))
    res = b"/XObject << /I %s >>" % xobj if xobj else b""
    pages.append(obj(b"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %d %d] /Resources << %s /ColorSpace << /Named /DeviceRGB >> >> /Contents %s /Case /%s /Tol %d%s >>"
                     % (W, H, res, stream(b"", c), name.encode(), tol, extra)))

def value(x, y, c, top):
    """A sample from 0 to top: gradients that differ in each component."""
    f = [x / (W - 1), y / (H - 1), ((x + 2 * y) % 17) / 16, ((3 * x + y) % 13) / 12][c]
    return round(f * top)

def pack(bpc, n, w=W, h=H, fn=value, top=None):
    """Packed rows of n components."""
    top = (1 << bpc) - 1 if top is None else top
    rows = []
    for y in range(h):
        bits, nbits = 0, 0
        for x in range(w):
            for c in range(n):
                bits = bits << bpc | fn(x, y, c, top)
                nbits += bpc
        pad = -nbits % 8
        rows.append((bits << pad).to_bytes((nbits + pad) // 8, "big"))
    return rows

def image(space, bpc, data, more="", w=W, h=H, filt="/FlateDecode", parms="", raw=None):
    """An image object; data is the packed rows, or raw the coded data."""
    if raw is None:
        raw = zlib.compress(b"".join(data), 9)
    d = "/Type /XObject /Subtype /Image /Width %d /Height %d %s" % (w, h, more)
    if space:
        d += " /ColorSpace " + space
    if bpc:
        d += " /BitsPerComponent %d" % bpc
    if filt:
        d += " /Filter " + filt
    if parms:
        d += " /DecodeParms " + parms
    return stream(d, raw)

S = lambda ref: ref.decode()

# Bit depths, device spaces and Decode arrays.
for bpc in (1, 2, 4, 8, 16):
    tol = 1 if bpc == 16 else 0  # poppler drops the low byte
    page("gray%d" % bpc, image("/DeviceGray", bpc, pack(bpc, 1)), tol)
    page("rgb%d" % bpc, image("/DeviceRGB", bpc, pack(bpc, 3)), tol)
    page("gray%d-inverted" % bpc, image("/DeviceGray", bpc, pack(bpc, 1), "/Decode [1 0]"), tol)
    page("rgb%d-decode" % bpc, image("/DeviceRGB", bpc, pack(bpc, 3), "/Decode [0.2 0.7 1 0 -0.5 1.5]"), 1)
    page("cmyk%d" % bpc, image("/DeviceCMYK", bpc, pack(bpc, 4)),
         raw=bytes(round(value(x, y, c, (1 << bpc) - 1) * 255 / ((1 << bpc) - 1)) for y in range(H) for x in range(W) for c in range(4)))

# Indexed.
def pal(n, count):
    return bytes((i * (37 + 50 * c) + 20 * c) % 256 for i in range(count) for c in range(n))
for bpc in (1, 2, 4, 8):
    page("indexed%d" % bpc, image("[/Indexed /DeviceRGB %d <%s>]" % ((1 << bpc) - 1, pal(3, 1 << bpc).hex()), bpc, pack(bpc, 1)))
page("indexed-stream-gray", image("[/Indexed /DeviceGray 15 %s]" % S(stream("/Filter /FlateDecode", zlib.compress(pal(1, 16)))), 4, pack(4, 1)))
page("indexed-decode", image("[/Indexed /DeviceRGB 15 <%s>]" % pal(3, 16).hex(), 4, pack(4, 1), "/Decode [15 0]"))
page("indexed-past-end", image("[/Indexed /DeviceRGB 9 <%s>]" % pal(3, 10).hex(), 4, pack(4, 1)))

# CIE-based spaces, taken as device spaces.
srgb = ImageCms.ImageCmsProfile(ImageCms.createProfile("sRGB")).tobytes()
icc3 = S(stream("/N 3 /Alternate /DeviceRGB /Filter /FlateDecode", zlib.compress(srgb, 9)))
page("iccbased3", image("[/ICCBased %s]" % icc3, 8, pack(8, 3)), 2)
page("iccbased1", image("[/ICCBased %s]" % S(stream("/N 1", b"not a profile")), 8, pack(8, 1)))
page("iccbased-alternate", image("[/ICCBased %s]" % S(stream("/N 7 /Alternate /DeviceRGB", b"not a profile")), 8, pack(8, 3)), like="rgb8")
page("indexed-iccbased", image("[/Indexed [/ICCBased %s] 15 <%s>]" % (icc3, pal(3, 16).hex()), 4, pack(4, 1)), 2)
cal = "[/CalRGB << /WhitePoint [0.9505 1 1.089] /Gamma [%s] /Matrix [0.4124 0.2126 0.0193 0.3576 0.7152 0.1192 0.1805 0.0722 0.9505] >>]"
page("calrgb", image(cal % "2.2 2.2 2.2", 8, pack(8, 3)), 1)
page("calrgb-gamma1", image(cal % "1 1.4 1.8", 8, pack(8, 3)), 1)
page("calrgb16", image(cal % "2.2 2.2 2.2", 16, pack(16, 3)), 1)
page("indexed-calrgb", image("[/Indexed %s 15 <%s>]" % (cal % "1 1 1", pal(3, 16).hex()), 4, pack(4, 1)), 1)

# Predictors, LZW and the other filters.
def png(rows, bpp):
    """Each PNG filter in turn."""
    res, prev = b"", bytes(len(rows[0]))
    for y, row in enumerate(rows):
        t, line = y % 5, bytearray()
        for i, v in enumerate(row):
            a = row[i - bpp] if i >= bpp else 0
            b = prev[i]
            c = prev[i - bpp] if i >= bpp else 0
            e = a + b - c
            pa, pb, pc = abs(e - a), abs(e - b), abs(e - c)
            paeth = a if pa <= pb and pa <= pc else b if pb <= pc else c
            line.append((v - [0, a, b, (a + b) // 2, paeth][t]) & 255)
        res += bytes([t]) + bytes(line)
        prev = row
    return res

def tiffpred(bpc, n):
    top = (1 << bpc) - 1
    return b"".join(pack(bpc, n, fn=lambda x, y, c, t: (value(x, y, c, t) - (value(x - 1, y, c, t) if x else 0)) & top))

def lzw(data, early=1):
    table = {bytes([i]): i for i in range(256)}
    bits, nbits, width, nxt, cur = 0, 0, 9, 258, b""
    def put(code):
        nonlocal bits, nbits
        bits, nbits = bits << width | code, nbits + width
    put(256)
    for v in data:
        s = cur + bytes([v])
        if s in table:
            cur = s
            continue
        put(table[cur])
        table[s] = nxt
        nxt += 1
        if nxt + early > 1 << width and width < 12:
            width += 1
        if nxt >= 4094:
            put(256)
            table = {bytes([i]): i for i in range(256)}
            width, nxt = 9, 258
        cur = bytes([v])
    if cur:
        put(table[cur])
        nxt += 1
        if nxt + early > 1 << width and width < 12:
            width += 1
    put(257)
    pad = -nbits % 8
    return (bits << pad).to_bytes((nbits + pad) // 8, "big")

for bpc, n in ((8, 3), (8, 1), (16, 3), (4, 3), (1, 1)):
    space = "/DeviceRGB" if n == 3 else "/DeviceGray"
    parms = "<< /Predictor %%d /Colors %d /BitsPerComponent %d /Columns %d >>" % (n, bpc, W)
    tol = 1 if bpc == 16 else 0
    page("png%dx%d" % (n, bpc), image(space, bpc, None, parms=parms % 15, raw=zlib.compress(png(pack(bpc, n), (n * bpc + 7) // 8))), tol)
    page("tiff%dx%d" % (n, bpc), image(space, bpc, None, parms=parms % 2, raw=zlib.compress(tiffpred(bpc, n))), tol, like="rgb16" if bpc == 16 else None)
page("lzw", image("/DeviceRGB", 8, None, filt="/LZWDecode", raw=lzw(b"".join(pack(8, 3)))))
page("lzw-late", image("/DeviceRGB", 8, None, filt="/LZWDecode", parms="<< /EarlyChange 0 >>", raw=lzw(b"".join(pack(8, 3)), 0)))
page("lzw-png", image("/DeviceRGB", 8, None, filt="/LZWDecode", parms="<< /Predictor 12 /Colors 3 /Columns %d >>" % W, raw=lzw(png(pack(8, 3), 3))))
page("hex-runlength", image("/DeviceGray", 8, None, filt="[/ASCIIHexDecode /RunLengthDecode]",
                            raw=(b"".join(bytes([W - 1]) + r for r in pack(8, 1)) + b"\x80").hex().encode() + b">"))

# JPEG.
def pil(mode):
    im = Image.new(mode, (W, H))
    n = len(im.getbands())
    im.putdata([tuple(value(x // 2 * 2, y // 2 * 2, c if c != 2 else 0, 255) for c in range(n)) if n > 1 else value(x, y, 0, 255) for y in range(H) for x in range(W)])
    return im

def jpeg(im, **kw):
    b = io.BytesIO()
    im.save(b, "JPEG", quality=95, **kw)
    return b.getvalue()

def without(data, marker):
    """data without its segments of the given marker."""
    res, i = data[:2], 2
    while data[i + 1] != 0xDA:
        n = 2 + struct.unpack(">H", data[i + 2:i + 4])[0]
        if data[i + 1] != marker:
            res += data[i:i + n]
        i += n
    return res + data[i:]

DCT = dict(filt="/DCTDecode")
page("dct-gray", image("/DeviceGray", 8, None, raw=jpeg(pil("L")), **DCT), 3)
page("dct-ycc", image("/DeviceRGB", 8, None, raw=jpeg(pil("RGB"), subsampling=0), **DCT), 4)
page("dct-ycc-420", image("/DeviceRGB", 8, None, raw=jpeg(pil("RGB"), subsampling=2), **DCT), 60)
page("dct-progressive", image("/DeviceRGB", 8, None, raw=jpeg(pil("RGB"), subsampling=0, progressive=True), **DCT), 4)
page("dct-85", image("/DeviceRGB", 8, None, raw=__import__("base64").a85encode(jpeg(pil("RGB"), subsampling=0)) + b"~>", filt="[/ASCII85Decode /DCTDecode]"), 4)
page("dct-decode", image("/DeviceRGB", 8, None, "/Decode [1 0 1 0 1 0]", raw=jpeg(pil("RGB"), subsampling=0), **DCT), 4)
rgbjpeg = jpeg(pil("RGB"), subsampling=0, keep_rgb=True)
page("dct-rgb-adobe", image("/DeviceRGB", 8, None, raw=rgbjpeg, **DCT), 4)
# No marker says that this one is RGB; its component ids are 1, 2, 3.
plain = without(rgbjpeg, 0xEE)
i = plain.index(b"\xff\xc0")
ids = bytearray(plain)
for k in range(3):
    ids[i + 10 + 3 * k] = k + 1
i = plain.index(b"\xff\xda")
for k in range(3):
    ids[i + 5 + 2 * k] = k + 1
page("dct-colortransform0", image("/DeviceRGB", 8, None, raw=bytes(ids), parms="<< /ColorTransform 0 >>", **DCT), 4)

# CCITT: poppler has the fax rows as 0 for black.
def fax(comp, t4=None):
    im = Image.frombytes("1", (W, H), b"".join(bytes(b ^ 0xFF for b in r) for r in pack(1, 1, fn=blob)))
    b = io.BytesIO()
    im.save(b, "TIFF", compression=comp, tiffinfo={278: H, **({292: t4} if t4 is not None else {})})
    t = Image.open(io.BytesIO(b.getvalue()))
    o, n = t.tag_v2[273], t.tag_v2[279]
    assert len(o) == 1
    return b.getvalue()[o[0]:o[0] + n[0]]

def blob(x, y, c, top):
    """1 bits in a ring and some lines."""
    return int(30 < (x - 14) ** 2 + (y - 11) ** 2 < 90 or y % 7 == 3 and x % 3 == 0)

g4 = "<< /K -1 /Columns %d /Rows %d %%s >>" % (W, H)
page("ccitt-g4", image("/DeviceGray", 1, None, filt="/CCITTFaxDecode", parms=g4 % "", raw=fax("group4")))
page("ccitt-g4-blackis1", image("/DeviceGray", 1, None, filt="/CCITTFaxDecode", parms=g4 % "/BlackIs1 true", raw=fax("group4")))
page("ccitt-g3", image("/DeviceGray", 1, None, filt="/CCITTFaxDecode", parms="<< /K 0 /Columns %d /EndOfLine true >>" % W, raw=fax("group3", 0)))

# Stencil masks: painted in the page's colour, which is black.
page("stencil", image(None, 1, pack(1, 1, fn=blob), "/ImageMask true"))
page("stencil-inverted", image(None, 1, pack(1, 1, fn=blob), "/ImageMask true /Decode [1 0]"))
page("stencil-ccitt", image(None, 1, None, "/ImageMask true", filt="/CCITTFaxDecode", parms=g4 % "", raw=fax("group4")))
page("stencil-short", image(None, 1, pack(1, 1, fn=blob)[:9], "/ImageMask true"))

# Masks of images.
soft = lambda x, y, c, top: round(((x + y) % 24) / 23 * top)
def smask(bpc, more="", w=W, h=H, **kw):
    return "/SMask " + S(image("/DeviceGray", bpc, pack(bpc, 1, w, h, fn=soft), more, w, h, **kw))
for bpc in (1, 4, 8, 16):
    page("smask%d" % bpc, image("/DeviceRGB", 8, pack(8, 3), smask(bpc)), 2)
page("smask-decode", image("/DeviceGray", 8, pack(8, 1), smask(8, "/Decode [1 0]")), 2)
page("smask-indexed", image("[/Indexed /DeviceRGB 15 <%s>]" % pal(3, 16).hex(), 4, pack(4, 1), smask(8)), 2)
page("smask-dct", image("/DeviceRGB", 8, None, smask(8), raw=jpeg(pil("RGB"), subsampling=0), **DCT), 4)
page("smask-16bit-image", image("/DeviceRGB", 16, pack(16, 3), smask(8)), 2)
page("mask-stencil", image("/DeviceRGB", 8, pack(8, 3), "/Mask " + S(image(None, 1, pack(1, 1, fn=blob), "/ImageMask true"))))
page("mask-stencil-inverted", image("/DeviceRGB", 8, pack(8, 3), "/Mask " + S(image(None, 1, pack(1, 1, fn=blob), "/ImageMask true /Decode [1 0]"))))
page("colorkey-gray", image("/DeviceGray", 8, pack(8, 1), "/Mask [40 120]"))
page("colorkey-rgb", image("/DeviceRGB", 8, pack(8, 3), "/Mask [0 200 60 255 0 130]"))
page("colorkey-indexed", image("[/Indexed /DeviceRGB 15 <%s>]" % pal(3, 16).hex(), 4, pack(4, 1), "/Mask [3 5]"))
page("colorkey-decode", image("/DeviceGray", 4, pack(4, 1), "/Mask [3 5] /Decode [1 0]"))
# Blended with a grey matte beforehand (ISO 32000-1, 11.6.5.3).
M = 0.5
def blended(x, y, c, top):
    a = soft(x, y, 0, 255) / 255
    return round((M + a * (value(x, y, c, 255) / 255 - M)) * 255)
page("smask-matte", image("/DeviceRGB", 8, pack(8, 3, fn=blended), smask(8, "/Matte [0.5 0.5 0.5]")), 8)

# Inline images.
def inline(d, data):
    return CM + b"\nBI /W %d /H %d %s ID " % (W, H, d) + data + b"\nEI"
page("inline-gray", None, content=inline(b"/CS /G /BPC 8", b"".join(pack(8, 1))))
page("inline-indexed", None, content=inline(b"/CS [/I /RGB 3 <%s>] /BPC 2 /F /AHx" % pal(3, 4).hex().encode(), b"".join(pack(2, 1)).hex().encode() + b">"))
page("inline-named", None, content=inline(b"/CS /Named /BPC 8 /F [/AHx /Fl]", zlib.compress(b"".join(pack(8, 3))).hex().encode() + b">"))
page("inline-stencil", None, content=inline(b"/IM true /D [1 0]", b"".join(pack(1, 1, fn=blob))))

page("short", image("/DeviceRGB", 8, pack(8, 3)[:9]))

# CMYK JPEGs. Pillow inverts what it reads from any, as the Decode array of
# the first two does.
def cmyk(name, data, more=""):
    raw = Image.open(io.BytesIO(data)).tobytes()
    page(name, image("/DeviceCMYK", 8, None, more, raw=data, **DCT), 4,
         raw=raw if more else bytes(255 - v for v in raw))
adobe = jpeg(pil("CMYK"))
ycck = adobe.replace(b"Adobe\0\x64\0\0\0\0\0", b"Adobe\0\x64\0\0\0\0\x02")
assert ycck != adobe
cmyk("dct-cmyk-adobe", adobe, "/Decode [1 0 1 0 1 0 1 0]")
cmyk("dct-ycck-adobe", ycck, "/Decode [1 0 1 0 1 0 1 0]")
cmyk("dct-cmyk-plain", without(adobe, 0xEE))

body = b"%PDF-1.7\n%\xe2\xe3\xcf\xd3\n"
offs = []
for i, o in enumerate([b"<< /Type /Catalog /Pages 2 0 R >>", b"<< /Type /Pages /Count %d /Kids [%s] >>" % (len(pages), b" ".join(pages))] + objs):
    offs.append(len(body))
    body += b"%d 0 obj\n%s\nendobj\n" % (i + 1, o)
xref = len(body)
body += b"xref\n0 %d\n0000000000 65535 f \n" % (len(offs) + 1) + b"".join(b"%010d 00000 n \n" % o for o in offs)
body += b"trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n" % (len(offs) + 1, xref)
pdf = os.path.join(out, "images.pdf")
open(pdf, "wb").write(body)

ppm = subprocess.run(["pdftoppm", "-r", "72", pdf], check=True, capture_output=True).stdout
sheet, i = Image.new("RGB", (W, H * len(pages))), 0
for k in range(len(pages)):
    head = b"P6\n%d %d\n255\n" % (W, H)
    assert ppm[i:i + len(head)] == head, ppm[i:i + 20]
    i += len(head)
    sheet.paste(Image.frombytes("RGB", (W, H), ppm[i:i + 3 * W * H]), (0, H * k))
    i += 3 * W * H
sheet.save(os.path.join(out, "poppler.png"), optimize=True)
print(len(pages), "pages")
