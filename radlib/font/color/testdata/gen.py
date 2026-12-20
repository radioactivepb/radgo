"""Builds colr.ttf, a small COLR/CPAL test font, and paint.golden.txt, the
paint calls HarfBuzz (uharfbuzz) makes for each of its glyphs, in the
format of HarfBuzz's test/api/test-paint.c.

The font is made from scratch here (simple square and triangle outlines),
so it carries no third-party licence.

    python3 -m venv /tmp/v && /tmp/v/bin/pip install fonttools uharfbuzz
    /tmp/v/bin/python gen.py
"""
from fontTools.fontBuilder import FontBuilder
from fontTools.pens.ttGlyphPen import TTGlyphPen
from fontTools.colorLib.builder import buildCOLR, buildCPAL
from fontTools.ttLib.tables.otTables import PaintFormat, CompositeMode, ExtendMode
import uharfbuzz as hb

def rect(x0, y0, x1, y1):
    p = TTGlyphPen(None)
    p.moveTo((x0, y0)); p.lineTo((x0, y1)); p.lineTo((x1, y1)); p.lineTo((x1, y0)); p.closePath()
    return p.glyph()

def tri():
    p = TTGlyphPen(None)
    p.moveTo((100, 0)); p.lineTo((500, 800)); p.lineTo((900, 0)); p.closePath()
    return p.glyph()

outlines = {".notdef": rect(0, 0, 500, 700), "sq": rect(100, 100, 900, 900),
            "sm": rect(200, 200, 600, 600), "tri": tri(), "wide": rect(-200, 0, 1400, 500)}
color_glyphs = ["v0", "solid", "linear", "radial", "sweep", "transform", "translate",
                "scale", "scalec", "scaleu", "scaleuc", "rotate", "rotatec", "skew", "skewc",
                "composite", "layers", "colrglyph", "cycle", "cyclea", "unbounded", "clipped",
                "fg", "badline", "reflect", "manystops", "nested", "v0fg", "var"]
order = list(outlines) + color_glyphs
fb = FontBuilder(1000, isTTF=True)
fb.setupGlyphOrder(order)
fb.setupCharacterMap({0x41 + i: g for i, g in enumerate(order[1:])})
glyphs = dict(outlines)
for g in color_glyphs:
    glyphs[g] = rect(0, 0, 10, 10)
fb.setupGlyf(glyphs)
fb.setupHorizontalMetrics({g: (1000, 0) for g in order})
fb.setupHorizontalHeader(ascent=900, descent=-100)
fb.setupNameTable({"familyName": "ColrTest", "styleName": "Regular"})
fb.setupOS2()
fb.setupPost()

def line(stops, extend=ExtendMode.PAD):
    return {"Extend": extend, "ColorStop": [{"StopOffset": o, "PaletteIndex": i, "Alpha": a} for o, i, a in stops]}

def glyph(name, paint):
    return {"Format": PaintFormat.PaintGlyph, "Glyph": name, "Paint": paint}

def solid(i, a=1.0):
    return {"Format": PaintFormat.PaintSolid, "PaletteIndex": i, "Alpha": a}

lin = {"Format": PaintFormat.PaintLinearGradient, "ColorLine": line([(0, 0, 1), (0.5, 1, 0.5), (1, 2, 1)]),
       "x0": 100, "y0": 100, "x1": 900, "y1": 900, "x2": 900, "y2": 100}
rad = {"Format": PaintFormat.PaintRadialGradient, "ColorLine": line([(0, 2, 1), (1, 3, 1)], ExtendMode.REPEAT),
       "x0": 500, "y0": 500, "r0": 0, "x1": 500, "y1": 500, "r1": 400}
swp = {"Format": PaintFormat.PaintSweepGradient, "ColorLine": line([(0, 0, 1), (0.25, 1, 1), (1, 0, 1)]),
       "centerX": 500, "centerY": 500, "startAngle": 0, "endAngle": 360}

def wrap(fmt, **kw):
    d = {"Format": fmt, "Paint": glyph("sq", lin)}
    d.update(kw)
    return d

v1 = {
    "solid": glyph("sq", solid(1, 0.5)),
    "linear": glyph("sq", lin),
    "radial": glyph("sq", rad),
    "sweep": glyph("tri", swp),
    "transform": {"Format": PaintFormat.PaintTransform, "Paint": glyph("sq", solid(2)),
                  "Transform": {"xx": 0.5, "yx": 0.25, "xy": -0.25, "yy": 1.5, "dx": 30, "dy": -40}},
    "translate": wrap(PaintFormat.PaintTranslate, dx=100, dy=-50),
    "scale": wrap(PaintFormat.PaintScale, scaleX=0.5, scaleY=1.25),
    "scalec": wrap(PaintFormat.PaintScaleAroundCenter, scaleX=0.5, scaleY=1.25, centerX=500, centerY=300),
    "scaleu": wrap(PaintFormat.PaintScaleUniform, scale=0.75),
    "scaleuc": wrap(PaintFormat.PaintScaleUniformAroundCenter, scale=0.75, centerX=500, centerY=500),
    "rotate": wrap(PaintFormat.PaintRotate, angle=30),
    "rotatec": wrap(PaintFormat.PaintRotateAroundCenter, angle=-45, centerX=500, centerY=500),
    "skew": wrap(PaintFormat.PaintSkew, xSkewAngle=15, ySkewAngle=-10),
    "skewc": wrap(PaintFormat.PaintSkewAroundCenter, xSkewAngle=-20, ySkewAngle=5, centerX=500, centerY=200),
    "composite": {"Format": PaintFormat.PaintComposite, "CompositeMode": CompositeMode.SRC_IN,
                  "SourcePaint": glyph("sm", solid(3)), "BackdropPaint": glyph("sq", solid(0))},
    "layers": (PaintFormat.PaintColrLayers, [glyph("sq", solid(0)), glyph("sm", rad), glyph("tri", solid(1, 0.25))]),
    "colrglyph": {"Format": PaintFormat.PaintColrGlyph, "Glyph": "layers"},
    "cycle": {"Format": PaintFormat.PaintColrGlyph, "Glyph": "cyclea"},
    "cyclea": (PaintFormat.PaintColrLayers, [glyph("sm", solid(2)), {"Format": PaintFormat.PaintColrGlyph, "Glyph": "cycle"}]),
    "unbounded": solid(1),
    "clipped": glyph("wide", solid(3)),
    "fg": glyph("tri", solid(0xFFFF, 0.5)),
    "badline": {"Format": PaintFormat.PaintGlyph, "Glyph": "sq", "Paint":
                {"Format": PaintFormat.PaintLinearGradient, "ColorLine": line([(0, 0, 1), (1, 1, 1)]),
                 "x0": 100, "y0": 100, "x1": 100, "y1": 100, "x2": 900, "y2": 100}},
    "reflect": glyph("sq", {"Format": PaintFormat.PaintLinearGradient,
                            "ColorLine": line([(1, 1, 1), (0.2, 0, 1), (0.2, 2, 1), (-0.5, 3, 1)], ExtendMode.REFLECT),
                            "x0": 0, "y0": 0, "x1": 500, "y1": 250, "x2": -250, "y2": 500}),
    "manystops": glyph("sq", {"Format": PaintFormat.PaintRadialGradient,
                              "ColorLine": line([(i / 40, i % 4, (i % 5) / 4) for i in range(41)], ExtendMode.REFLECT),
                              "x0": 300, "y0": 400, "r0": 50, "x1": 600, "y1": 500, "r1": 500}),
    "nested": {"Format": PaintFormat.PaintTranslate, "dx": 10, "dy": 20, "Paint":
               {"Format": PaintFormat.PaintRotate, "angle": 90, "Paint":
                {"Format": PaintFormat.PaintComposite, "CompositeMode": CompositeMode.MULTIPLY,
                 "SourcePaint": glyph("tri", swp), "BackdropPaint":
                 {"Format": PaintFormat.PaintColrGlyph, "Glyph": "composite"}}}},
    "var": {"Format": PaintFormat.PaintVarTranslate, "dx": 40, "dy": 60, "VarIndexBase": 0xFFFFFFFF, "Paint":
            glyph("sq", {"Format": PaintFormat.PaintVarSolid, "PaletteIndex": 2, "Alpha": 0.75, "VarIndexBase": 0xFFFFFFFF})},
}
v0 = {"v0": [("sq", 0), ("sm", 1), ("tri", 2)], "v0fg": [("sq", 0xFFFF), ("sm", 3)]}
colors = {}
colors.update(v0)
colors.update(v1)
clips = {"clipped": (0, 0, 800, 400), "solid": (50, 60, 950, 940), "layers": (0, 0, 1000, 1000)}
fb.font["COLR"] = buildCOLR(colors, glyphMap=fb.font.getReverseGlyphMap(), clipBoxes=clips)
fb.font["CPAL"] = buildCPAL([
    [(1, 0, 0, 1), (0, 1, 0, 1), (0, 0, 1, 1), (1, 1, 0, 0.5)],
    [(0.2, 0.4, 0.6, 1), (0.8, 0.6, 0.4, 0.25), (0, 0, 0, 1), (1, 1, 1, 1)],
], paletteTypes=[1, 2], paletteLabels=["Light", None], paletteEntryLabels=[None, "Accent", None, None],
    nameTable=fb.font["name"])
fb.save("colr.ttf")

# Golden paint traces.
blob = hb.Blob.from_file_path("colr.ttf")
face = hb.Face(blob)

def g3(v):
    v = 0.0 if v == 0 else v
    s = "%.3g" % v
    return s

def trace(font, gid, palette, slant):
    out, level = [], [0]
    def p(s):
        out.append("  " * level[0] + s)
    def push_transform(xx, yx, xy, yy, dx, dy, _):
        p("start transform %s %s %s %s %s %s" % tuple(g3(v) for v in (xx, yx, xy, yy, dx, dy))); level[0] += 1
    def pop_transform(_):
        level[0] -= 1; p("end transform")
    def color_glyph(g, _):
        p("paint color glyph %d; acting as failed" % g); return False
    def fill_glyph(g, c, fg, _):
        p("fill glyph %d solid %d %d %d %d" % (g, c.red, c.green, c.blue, c.alpha))
    def push_clip_glyph(g, _):
        p("start clip glyph %d" % g); level[0] += 1
    def push_clip_rect(a, b, c, d, _):
        p("start clip rectangle %s %s %s %s" % (g3(a), g3(b), g3(c), g3(d))); level[0] += 1
    def pop_clip(_):
        level[0] -= 1; p("end clip")
    def color(c, fg, _):
        p("solid %d %d %d %d" % (c.red, c.green, c.blue, c.alpha))
    def stops(cl):
        p("colors %d" % int(cl.extend)); level[0] += 1
        for s in cl.color_stops:
            c = s.color
            p("%s %d %d %d %d" % (g3(s.offset), c.red, c.green, c.blue, c.alpha))
        level[0] -= 1
    def linear(cl, x0, y0, x1, y1, x2, y2, _):
        # Reduce and normalize as test-paint.c does (hb_paint_reduce_linear_anchors
        # and hb_paint_normalize_color_line, written out in float64 here).
        q2x, q2y, q1x, q1y = x2 - x0, y2 - y0, x1 - x0, y1 - y0
        s = q2x * q2x + q2y * q2y
        if s < 1e-6:
            a, b, c2, d = x0, y0, x1, y1
        elif q1x * q2y == q1y * q2x:
            a, b, c2, d = x0, y0, x0, y0
        else:
            k = (q2x * q1x + q2y * q1y) / s
            a, b, c2, d = x0, y0, x1 - k * q2x, y1 - k * q2y
        st = sorted(cl.color_stops, key=lambda s: s.offset)
        lo, hi = st[0].offset, st[-1].offset
        p("linear gradient"); level[0] += 1
        p("p0 %s %s" % (g3(a + lo * (c2 - a)), g3(b + lo * (d - b))))
        p("p1 %s %s" % (g3(a + hi * (c2 - a)), g3(b + hi * (d - b))))
        p("colors %d" % int(cl.extend)); level[0] += 1
        for s in st:
            o = (s.offset - lo) / (hi - lo) if hi != lo else s.offset
            c = s.color
            p("%s %d %d %d %d" % (g3(o), c.red, c.green, c.blue, c.alpha))
        level[0] -= 2
    def radial(cl, x0, y0, r0, x1, y1, r1, _):
        p("radial gradient"); level[0] += 1
        p("p0 %s %s radius %s" % (g3(x0), g3(y0), g3(r0)))
        p("p1 %s %s radius %s" % (g3(x1), g3(y1), g3(r1)))
        stops(cl); level[0] -= 1
    def sweep(cl, cx, cy, a0, a1, _):
        p("sweep gradient"); level[0] += 1
        p("center %s %s" % (g3(cx), g3(cy)))
        p("angles %s %s" % (g3(a0), g3(a1)))
        stops(cl); level[0] -= 1
    def push_group(_):
        p("push group"); level[0] += 1
    def pop_group(mode, _):
        level[0] -= 1; p("pop group mode %d" % int(mode))
    f = hb.PaintFuncs()
    f.set_push_transform_func(push_transform); f.set_pop_transform_func(pop_transform)
    f.set_color_glyph_func(color_glyph); f.set_fill_glyph_func(fill_glyph)
    f.set_push_clip_glyph_func(push_clip_glyph); f.set_push_clip_rectangle_func(push_clip_rect)
    f.set_pop_clip_func(pop_clip); f.set_color_func(color)
    f.set_linear_gradient_func(linear); f.set_radial_gradient_func(radial)
    f.set_sweep_gradient_func(sweep); f.set_push_group_func(push_group); f.set_pop_group_func(pop_group)
    font.synthetic_slant = slant
    font.paint_glyph(gid, f, None, palette, hb.Color(0, 0, 0, 255))
    return "\n".join(out)

font = hb.Font(face)
with open("paint.golden.txt", "w") as w:
    # Not compared: "badline", whose degenerate linear gradient HarfBuzz
    # main skips but the HarfBuzz in uharfbuzz still paints, and slanted
    # non-colour glyphs, which Paint leaves untouched (HarfBuzz pushes and
    # pops the slant around nothing).
    for name in color_glyphs + ["sq"]:
        if name == "badline":
            continue
        gid = order.index(name)
        for palette, slant in ((0, 0.0), (1, 0.0), (0, 0.25)):
            if name == "sq" and slant:
                continue
            w.write("glyph %d palette %d slant %s\n" % (gid, palette, g3(slant)))
            w.write(trace(font, gid, palette, slant) + "\n\n")

# Glyph extents of the colour glyphs (hb_font_get_glyph_extents).
with open("extents.golden.txt", "w") as w:
    for name in color_glyphs:
        if name == "badline":
            continue  # see above
        e = font.get_glyph_extents(order.index(name))
        w.write("%d %d %d %d %d\n" % (order.index(name), e.x_bearing, e.y_bearing, e.width, e.height))

# bitmap.ttf: an sbix-only font (no outlines), two strikes, with PNG,
# 'dupe' and JPEG glyphs.
import struct, zlib
from fontTools.ttLib import newTable
from fontTools.ttLib.tables import sbixStrike, sbixGlyph

def png(w, h, rgba):
    raw = b"".join(b"\0" + bytes(rgba) * w for _ in range(h))
    def chunk(t, d):
        return struct.pack(">I", len(d)) + t + d + struct.pack(">I", zlib.crc32(t + d))
    return (b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", struct.pack(">IIBBBBB", w, h, 8, 6, 0, 0, 0)) +
            chunk(b"IDAT", zlib.compress(raw)) + chunk(b"IEND", b""))

border = [".notdef", "red", "green", "dupe", "jpeg", "none", "dupedupe"]
fb = FontBuilder(2048, isTTF=False)
fb.setupGlyphOrder(border)
fb.setupCharacterMap({0x41 + i: g for i, g in enumerate(border[1:])})
fb.setupHorizontalMetrics({g: (2048, 0) for g in border})
fb.setupHorizontalHeader(ascent=1800, descent=-248)
fb.setupNameTable({"familyName": "SbixTest", "styleName": "Regular"})
fb.setupOS2()
fb.setupPost()
fb.font["maxp"] = newTable("maxp")
fb.font["maxp"].tableVersion = 0x5000
fb.font["maxp"].numGlyphs = len(border)
fb.font["head"].glyphDataFormat = 0
sbix = newTable("sbix")
sbix.version, sbix.flags = 1, 1
sbix.strikes = {}
for ppem, scale in ((20, 1), (64, 3)):
    st = sbixStrike.Strike(ppem=ppem, resolution=72)
    def add(name, gtype, data, x=0, y=0, ref=None):
        g = sbixGlyph.Glyph(glyphName=name, graphicType=gtype, imageData=data, originOffsetX=x, originOffsetY=y)
        g.referenceGlyphName = ref
        st.glyphs[name] = g
    add("red", "png ", png(2 * scale, 3 * scale, (255, 0, 0, 255)), x=1, y=-2)
    add("green", "png ", png(4 * scale, 4 * scale, (0, 255, 0, 128)), x=-1, y=3)
    add("dupe", "dupe", None, ref="red")
    add("jpeg", "jpg ", b"\xff\xd8\xff\xd9")
    add("dupedupe", "dupe", None, ref="dupe")
    sbix.strikes[ppem] = st
fb.font["sbix"] = sbix
fb.save("bitmap.ttf")

face2 = hb.Face(hb.Blob.from_file_path("bitmap.ttf"))
with open("bitmap.golden.txt", "w") as w:
    for ppem in (0, 20, 21, 64, 100):
        f2 = hb.Font(face2)
        if ppem:
            f2.ppem = (ppem, ppem)
        for gid in range(len(border)):
            data = f2.get_glyph_color_png(gid).data
            e = f2.get_glyph_extents(gid)
            ext = (e.x_bearing, e.y_bearing, e.width, e.height) if e else (0, 0, 0, 0)
            w.write("%d %d %d %d %d %d %d %s\n" % ((ppem, gid, len(data)) + ext + (zlib.crc32(data),)))
