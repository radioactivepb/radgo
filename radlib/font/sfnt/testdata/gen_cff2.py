# Writes the CFF2 test fonts and cff2.golden.json:
#   cff2-vf.otf        a variable font built by fontTools' varLib from three
#                      synthetic masters (shapes made for these tests): a
#                      wght axis 100-900 with default 100 (thin, as in Noto
#                      Sans CJK's variable build), an avar map, two
#                      variation regions, CFF2 blends and HVAR advances.
#   cantarell-cff2.otf cantarell-subset.otf converted to CFF2 by fontTools
#                      (local and global subroutines, no variations).
# The golden file holds HarfBuzz's outline (every point, through
# hb_font_draw_glyph) and advance of each glyph at several wght values,
# each checked against fontTools' own instancing. Regenerate with:
#   python3 -I gen_cff2.py
# (needs fontTools and uharfbuzz; the masters go to a temporary directory).
import json, os, tempfile
from fontTools.fontBuilder import FontBuilder
from fontTools.pens.t2CharStringPen import T2CharStringPen
from fontTools.pens.recordingPen import RecordingPen
from fontTools.designspaceLib import DesignSpaceDocument, AxisDescriptor, SourceDescriptor
from fontTools import varLib
from fontTools.ttLib import TTFont
from fontTools.cffLib.CFFToCFF2 import convertCFFToCFF2
import uharfbuzz as hb

glyphs = ['.notdef', 'A', 'B', 'uni65E5']

def shapes(w):
    def notdef(p):
        p.moveTo((50, 0)); p.lineTo((450, 0)); p.lineTo((450, 700)); p.lineTo((50, 700)); p.closePath()
    def A(p):
        p.moveTo((0, 0)); p.lineTo((w, 0)); p.lineTo((300, 650 - w)); p.lineTo((600 - w, 0))
        p.lineTo((600, 0)); p.lineTo((300, 700)); p.closePath()
    def B(p):
        p.moveTo((80, 0)); p.lineTo((300, 0)); p.curveTo((450, 0), (520, 90), (520, 180))
        p.curveTo((520, 300), (440, 350), (300, 360))
        p.lineTo((80 + w, 360)); p.lineTo((80 + w, 700)); p.lineTo((80, 700)); p.closePath()
    def ri(p):  # a box character like U+65E5
        for (x0, y0, x1, y1) in [(100, 0, 100 + w, 800), (900 - w, 0, 900, 800), (100, 800 - w, 900, 800),
                                 (100, 400 - w // 2, 900, 400 + w // 2), (100, 0, 900, w)]:
            p.moveTo((x0, y0)); p.lineTo((x1, y0)); p.lineTo((x1, y1)); p.lineTo((x0, y1)); p.closePath()
    return {'.notdef': notdef, 'A': A, 'B': B, 'uni65E5': ri}

def master(dir, name, w, extra, weight):
    fb = FontBuilder(1000, isTTF=False)
    fb.setupGlyphOrder(glyphs)
    fb.setupCharacterMap({0x41: 'A', 0x42: 'B', 0x65E5: 'uni65E5'})
    adv = {'.notdef': 500, 'A': 600 + extra, 'B': 560 + extra, 'uni65E5': 1000}
    cs = {}
    for g, draw in shapes(w).items():
        pen = T2CharStringPen(adv[g], None)
        draw(pen)
        cs[g] = pen.getCharString()
    fb.setupCFF('TestCFF2VF-' + name, {'FullName': 'Test CFF2 VF'}, cs, {})
    fb.setupHorizontalMetrics({g: (adv[g], 0) for g in glyphs})
    fb.setupHorizontalHeader(ascent=880, descent=-120)
    fb.setupNameTable({'familyName': 'Test CFF2 VF', 'styleName': name})
    fb.setupOS2(usWeightClass=weight)
    fb.setupPost()
    path = os.path.join(dir, name + '.otf')
    fb.save(path)
    return path

with tempfile.TemporaryDirectory() as tmp:
    ds = DesignSpaceDocument()
    ax = AxisDescriptor()
    ax.tag, ax.name, ax.minimum, ax.default, ax.maximum = 'wght', 'Weight', 100, 100, 900
    ax.map = [(100, 100), (400, 300), (900, 900)]
    ds.addAxis(ax)
    for name, w, extra, weight, loc in [('Thin', 20, 0, 100, 100), ('Regular', 80, 30, 400, 300), ('Black', 200, 80, 900, 900)]:
        s = SourceDescriptor()
        s.path, s.name, s.location = master(tmp, name, w, extra, weight), name, {'Weight': loc}
        ds.addSource(s)
    vf, _, _ = varLib.build(ds)
    vf.save('cff2-vf.otf')

f = TTFont('cantarell-subset.otf')
convertCFFToCFF2(f)
f.save('cantarell-cff2.otf')

def hb_outline(font, gid):
    # HarfBuzz closes each contour with a line back to its start; that line
    # is dropped, as fontTools and this package leave the closing implicit.
    rec = []
    start = []
    class Pen:
        def moveTo(s, p): rec.append(['M', [list(p)]]); start[:] = [list(p)]
        def lineTo(s, p): rec.append(['L', [list(p)]])
        def curveTo(s, a, b, c): rec.append(['C', [list(a), list(b), list(c)]])
        def qCurveTo(s, *ps): raise ValueError('no quadratic curves in CFF2')
        def closePath(s):
            if rec and rec[-1] == ['L', start]:
                rec.pop()
    font.draw_glyph_with_pen(gid, Pen())
    return rec

def ft_outline(gs, name):
    pen = RecordingPen()
    gs[name].draw(pen)
    out = []
    for op, args in pen.value:
        if op in ('closePath', 'endPath'):
            continue
        out.append([{'moveTo': 'M', 'lineTo': 'L', 'curveTo': 'C'}[op], [list(p) for p in args]])
    return out

golden = {}
for file, locs in [('cff2-vf.otf', [None, 100, 250, 400, 650, 900, 1000, 50]), ('cantarell-cff2.otf', [None])]:
    tt = TTFont(file)
    order = tt.getGlyphOrder()
    face = hb.Face(hb.Blob.from_file_path(file))
    per = {}
    for loc in locs:
        font = hb.Font(face)
        if loc is not None:
            font.set_variations({'wght': loc})
        gs = tt.getGlyphSet(location=None if loc is None else {'wght': loc})
        gl = []
        for gid, name in enumerate(order):
            ops = hb_outline(font, gid)
            adv = font.get_glyph_h_advance(gid)
            if ops != ft_outline(gs, name) or adv != round(gs[name].width):
                print(ops, ft_outline(gs, name), adv, gs[name].width)
                raise SystemExit('HarfBuzz and fontTools differ: %s %s %s' % (file, loc, name))
            gl.append({'name': name, 'advance': adv, 'outline': ops})
        per['default' if loc is None else str(loc)] = gl
    golden[file] = per
json.dump(golden, open('cff2.golden.json', 'w'), indent=None, separators=(',', ':'), sort_keys=True)
