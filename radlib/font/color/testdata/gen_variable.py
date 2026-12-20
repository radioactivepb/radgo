"""Builds colrvar.ttf and colrvar-nomap.ttf, small variable COLR version 1
test fonts, and paint-variable.golden.txt, the paint calls HarfBuzz
(uharfbuzz) makes for each colour glyph at several instances, plus the
glyph extents (variable clip boxes), in the format of gen.py.

Every variable paint format, VarColorStop and ClipBox format 2 are used,
with deltas from an item variation store over two axes. colrvar.ttf maps
its variation indices through a DeltaSetIndexMap (reversed, so a missing
map would give wrong deltas); colrvar-nomap.ttf has the same paints with
direct indices. The fonts are made from scratch here, so they carry no
third-party licence.

    python3 -I gen_variable.py   (needs fontTools and uharfbuzz)

With two arguments, a HarfBuzz checkout's test/api directory and an
output path, it instead writes the same kind of golden file for HarfBuzz's
own test_glyphs-glyf_colr_1_variable.ttf (from googlefonts/color-fonts;
not copied here) at several instances of its 44 axes. TestHarfBuzzVariable
reads it when RADLIB_HB_API and RADLIB_HB_VF_GOLDEN are set:

    python3 -I gen_variable.py ~/harfbuzz/test/api /tmp/hbvf.golden.txt
"""
import sys
from fontTools.fontBuilder import FontBuilder
from fontTools.pens.ttGlyphPen import TTGlyphPen
from fontTools.colorLib.builder import buildCOLR, buildCPAL
from fontTools.ttLib.tables.otTables import PaintFormat, ExtendMode
from fontTools.varLib import builder as vb
import uharfbuzz as hb


def rect(x0, y0, x1, y1):
    p = TTGlyphPen(None)
    p.moveTo((x0, y0)); p.lineTo((x0, y1)); p.lineTo((x1, y1)); p.lineTo((x1, y0)); p.closePath()
    return p.glyph()


outlines = {".notdef": rect(0, 0, 500, 700), "sq": rect(100, 100, 900, 900), "sm": rect(200, 200, 600, 600)}
color_glyphs = ["solid", "linear", "radial", "sweep", "transform", "translate", "scale", "scalec",
                "scaleu", "scaleuc", "rotate", "rotatec", "skew", "skewc", "clipped", "novar", "nested"]
order = list(outlines) + color_glyphs

# Deltas: one item per variation index, over three regions: wght up,
# wght down, wdth down. Each value kind gets deltas of a sensible size in
# its own units (F2Dot14 and 16.16 raw units, or font units), odd so that
# instances between the extremes give fractions.
REGIONS = [{"wght": (0, 1.0, 1.0)}, {"wght": (-1.0, -1.0, 0)}, {"wdth": (-1.0, -1.0, 0)}]
SIZES = {"fword": (37, -23, 51), "f2": (2731, -1365, 911), "fixed": (8193, -4097, 3001),
         "alpha": (-6553, 3277, -4915), "offset": (1639, -819, 1229), "clip": (41, -17, 29)}
deltas = []


def alloc(*kinds):
    base = len(deltas)
    for k in kinds:
        a, b, c = SIZES[k]
        s = 1 + (len(deltas) % 3) * 0.5
        deltas.append([round(a * s), round(b * s), round(c * s)])
    return base


def vline(stops, extend=ExtendMode.PAD):
    return {"Extend": extend, "ColorStop": [
        {"StopOffset": o, "PaletteIndex": i, "Alpha": a, "VarIndexBase": alloc("offset", "alpha")} for o, i, a in stops]}


def glyph(name, paint):
    return {"Format": PaintFormat.PaintGlyph, "Glyph": name, "Paint": paint}


def vsolid(i, a=1.0):
    return {"Format": PaintFormat.PaintVarSolid, "PaletteIndex": i, "Alpha": a, "VarIndexBase": alloc("alpha")}


def vlin():
    return {"Format": PaintFormat.PaintVarLinearGradient,
            "ColorLine": vline([(0, 0, 1), (0.5, 1, 0.5), (1, 2, 1)]),
            "x0": 100, "y0": 100, "x1": 900, "y1": 900, "x2": 900, "y2": 100,
            "VarIndexBase": alloc(*["fword"] * 6)}


def wrap(fmt, kinds, **kw):
    d = {"Format": fmt, "Paint": glyph("sq", vsolid(2, 0.75))}
    d.update(kw)
    d["VarIndexBase"] = alloc(*kinds)
    return d


v1 = {
    "solid": glyph("sq", vsolid(1, 0.5)),
    "linear": glyph("sq", vlin()),
    "radial": glyph("sq", {"Format": PaintFormat.PaintVarRadialGradient,
                           "ColorLine": vline([(0, 2, 1), (1, 3, 1)], ExtendMode.REPEAT),
                           "x0": 500, "y0": 500, "r0": 10, "x1": 520, "y1": 480, "r1": 400,
                           "VarIndexBase": alloc(*["fword"] * 6)}),
    "sweep": glyph("sq", {"Format": PaintFormat.PaintVarSweepGradient,
                          "ColorLine": vline([(0, 0, 1), (0.25, 1, 1), (1, 0, 1)]),
                          "centerX": 500, "centerY": 500, "startAngle": 10, "endAngle": 300,
                          "VarIndexBase": alloc("fword", "fword", "f2", "f2")}),
    "transform": {"Format": PaintFormat.PaintVarTransform, "Paint": glyph("sq", vsolid(2)),
                  "Transform": {"xx": 0.5, "yx": 0.25, "xy": -0.25, "yy": 1.5, "dx": 30, "dy": -40,
                                "VarIndexBase": alloc(*["fixed"] * 4 + ["fixed"] * 2)}},
    "translate": wrap(PaintFormat.PaintVarTranslate, ["fword"] * 2, dx=100, dy=-50),
    "scale": wrap(PaintFormat.PaintVarScale, ["f2"] * 2, scaleX=0.5, scaleY=1.25),
    "scalec": wrap(PaintFormat.PaintVarScaleAroundCenter, ["f2", "f2", "fword", "fword"],
                   scaleX=0.5, scaleY=1.25, centerX=500, centerY=300),
    "scaleu": wrap(PaintFormat.PaintVarScaleUniform, ["f2"], scale=0.75),
    "scaleuc": wrap(PaintFormat.PaintVarScaleUniformAroundCenter, ["f2", "fword", "fword"],
                    scale=0.75, centerX=500, centerY=500),
    "rotate": wrap(PaintFormat.PaintVarRotate, ["f2"], angle=30),
    "rotatec": wrap(PaintFormat.PaintVarRotateAroundCenter, ["f2", "fword", "fword"],
                    angle=-45, centerX=500, centerY=500),
    "skew": wrap(PaintFormat.PaintVarSkew, ["f2", "f2"], xSkewAngle=15, ySkewAngle=-10),
    "skewc": wrap(PaintFormat.PaintVarSkewAroundCenter, ["f2", "f2", "fword", "fword"],
                  xSkewAngle=-20, ySkewAngle=5, centerX=500, centerY=200),
    "clipped": glyph("sq", vsolid(3)),
    # Variable formats whose VarIndexBase is NO_VARIATION do not vary.
    "novar": {"Format": PaintFormat.PaintVarTranslate, "dx": 40, "dy": 60, "VarIndexBase": 0xFFFFFFFF,
              "Paint": glyph("sm", {"Format": PaintFormat.PaintVarSolid, "PaletteIndex": 2, "Alpha": 0.75,
                                    "VarIndexBase": 0xFFFFFFFF})},
    "nested": wrap(PaintFormat.PaintVarRotate, ["f2"], angle=90,
                   Paint={"Format": PaintFormat.PaintColrGlyph, "Glyph": "linear"}),
}
clips = {"clipped": (0, 0, 800, 400, alloc(*["clip"] * 4)), "solid": (50, 60, 950, 940, alloc(*["clip"] * 4)),
         "translate": (0, 0, 1000, 1000)}

N = len(deltas)


def build(path, mapped):
    fb = FontBuilder(1000, isTTF=True)
    fb.setupGlyphOrder(order)
    fb.setupCharacterMap({0x41 + i: g for i, g in enumerate(order[1:])})
    glyphs = dict(outlines)
    for g in color_glyphs:
        glyphs[g] = rect(0, 0, 10, 10)
    fb.setupGlyf(glyphs)
    fb.setupHorizontalMetrics({g: (1000, 0) for g in order})
    fb.setupHorizontalHeader(ascent=900, descent=-100)
    fb.setupNameTable({"familyName": "ColrVarTest", "styleName": "Regular"})
    fb.setupOS2()
    fb.setupPost()
    fb.setupFvar([("wght", 100, 400, 900, "Weight"), ("wdth", 50, 100, 100, "Width")], [])
    regions = vb.buildVarRegionList(REGIONS, ["wght", "wdth"])
    # With the map, COLR index i is item N-1-i; without, item i.
    rows = [deltas[N - 1 - k] for k in range(N)] if mapped else deltas
    vd = vb.buildVarData([0, 1, 2], rows, optimize=False)
    store = vb.buildVarStore(regions, [vd])
    vmap = vb.buildDeltaSetIndexMap([N - 1 - i for i in range(N)]) if mapped else None
    fb.font["COLR"] = buildCOLR(v1, glyphMap=fb.font.getReverseGlyphMap(), clipBoxes=clips,
                                varStore=store, varIndexMap=vmap)
    fb.font["CPAL"] = buildCPAL([[(1, 0, 0, 1), (0, 1, 0, 1), (0, 0, 1, 1), (1, 1, 0, 0.5)]])
    fb.save(path)


HBVF = len(sys.argv) == 3
if not HBVF:
    build("colrvar.ttf", True)
    build("colrvar-nomap.ttf", False)


def g3(v):
    v = 0.0 if v == 0 else v
    return "%.3g" % v


def trace(font, gid):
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
        # As gen.py: test-paint.c's anchor reduction and colour line
        # normalization, in float64.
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
    font.paint_glyph(gid, f, None, 0, hb.Color(0, 0, 0, 255))
    return "\n".join(out)


def golden(w, path, name, instances, gids):
    face = hb.Face(hb.Blob.from_file_path(path))
    for loc in instances:
        font = hb.Font(face)
        if loc:
            font.set_variations(loc)
        v = ",".join("%s:%g" % kv for kv in loc.items()) or "-"
        for gid in gids:
            e = font.get_glyph_extents(gid)
            w.write("font %s var %s glyph %d extents %d %d %d %d\n" % (
                name, v, gid, e.x_bearing, e.y_bearing, e.width, e.height))
            w.write(trace(font, gid) + "\n\n")


if HBVF:
    import os
    from fontTools.ttLib import TTFont
    name = "test_glyphs-glyf_colr_1_variable.ttf"
    path = os.path.join(sys.argv[1], "fonts", name)
    tt = TTFont(path)
    axes = [a.axisTag for a in tt["fvar"].axes]
    colr = tt["COLR"].table
    gids = sorted(tt.getGlyphID(r.BaseGlyph) for r in colr.BaseGlyphList.BaseGlyphPaintRecord)
    # Every axis at once at a fraction of its range, and a few single axes
    # at their extremes.
    insts = []
    for frac in (0.3, -0.55, 1.0):
        loc = {}
        for a in tt["fvar"].axes:
            lim = a.maxValue if frac > 0 else a.minValue
            loc[a.axisTag] = a.defaultValue + abs(frac) * (lim - a.defaultValue)
        insts.append(loc)
    with open(sys.argv[2], "w") as w:
        golden(w, path, name, insts, gids)
else:
    INSTANCES = [{}, {"wght": 900}, {"wght": 100}, {"wght": 650}, {"wdth": 75},
                 {"wght": 250, "wdth": 60}, {"wght": 900, "wdth": 50}]
    with open("paint-variable.golden.txt", "w") as w:
        for path in ("colrvar.ttf", "colrvar-nomap.ttf"):
            golden(w, path, path, INSTANCES, [order.index(n) for n in color_glyphs])
