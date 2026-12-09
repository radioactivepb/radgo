# Writes composite.ttf, a small TrueType font of composite glyphs that the
# installed fonts rarely or never exercise, and composite.golden.json with
# HarfBuzz's outline of every glyph (control bounds and signed area, from
# hb_font_draw_glyph). Regenerate with:
#   python3 -I gen_composite.py
# (needs fontTools and uharfbuzz).
import json, struct
from fontTools.fontBuilder import FontBuilder
from fontTools.pens.ttGlyphPen import TTGlyphPen
from fontTools.ttLib.tables._g_l_y_f import Glyph, GlyphComponent
import uharfbuzz as hb

def square(x0, y0, x1, y1):
    p = TTGlyphPen(None)
    p.moveTo((x0, y0)); p.lineTo((x1, y0)); p.lineTo((x1, y1)); p.lineTo((x0, y1)); p.closePath()
    return p.glyph()

def comp(name, x=0, y=0, flags=0, scale=None, points=None):
    c = GlyphComponent()
    c.glyphName = name
    c.flags = flags
    if points:
        c.firstPt, c.secondPt = points
    else:
        c.x, c.y = x, y
    if scale:
        c.transform = [[scale, 0], [0, scale]]
    return c

def composite(*cs):
    g = Glyph()
    g.numberOfContours = -1
    g.components = list(cs)
    return g

def raw(header_bbox, records):
    """A composite glyph from raw records (flags, gid, args bytes)."""
    b = struct.pack('>hhhhh', -1, *header_bbox)
    for flags, gid, rest in records:
        b += struct.pack('>HH', flags, gid) + rest
    return Glyph(b)

MORE, XY, WORDS, SCALE, METRICS = 0x20, 0x2, 0x1, 0x8, 0x200
order = ['.notdef', 'base', 'shifted', 'dot', 'metrics', 'anchored', 'scaledanchor',
         'nested', 'cycle', 'outofrange', 'truncated', 'deepmetrics', 'zzz']
gid = {n: i for i, n in enumerate(order)}
glyphs = {
    '.notdef': Glyph(),
    'base': square(100, 0, 500, 400),
    'shifted': square(50, 0, 250, 200),  # hmtx says lsb 80: shifted by +30
    'dot': square(0, 0, 50, 50),
    # USE_MY_METRICS on 'shifted': the composite takes its phantom points,
    # so the outline moves by shifted's +30, not by its own lsb.
    'metrics': composite(comp('base'), comp('shifted', 300, 0, METRICS)),
    # Point matching: dot's point 0 lands on base's point 2 (500,400).
    'anchored': composite(comp('base'), comp('dot', points=(2, 0))),
    # The matched point is taken after the component's scale.
    'scaledanchor': composite(comp('base'), comp('dot', scale=1.5, points=(1, 2))),
    # Indices count the points of nested components.
    'nested': composite(comp('anchored', 10, 20), comp('dot', points=(5, 3))),
}
rawGlyphs = {
    'cycle': raw((100, 0, 500, 400), [(XY | MORE, 1, b'\0\0'), (XY | MORE, 8, b'\0\0'), (XY, 3, b'\x0a\x0a')]),
    'outofrange': raw((100, 0, 500, 400), [(XY | MORE, 1, b'\0\0'), (XY | MORE, 12, b'\0\0'), (XY, 3, b'\x0a\x0a')]),
    # The second record is cut off after its glyph index.
    'truncated': raw((100, 0, 500, 400), [(XY | MORE, 1, b'\0\0'), (XY | WORDS | SCALE, 3, b'')]),
}
glyphs.update({
    # USE_MY_METRICS through two levels: metrics' phantom is shifted's.
    'deepmetrics': composite(comp('dot'), comp('metrics', 100, 0, METRICS)),
    'zzz': square(0, 0, 10, 10),
})
for n in rawGlyphs:
    glyphs[n] = Glyph()
fb = FontBuilder(1000, isTTF=True)
fb.setupGlyphOrder(order)
fb.setupCharacterMap({0x41 + i: n for i, n in enumerate(order[1:])})
fb.font.recalcBBoxes = False
fb.setupGlyf(glyphs)
glyf = fb.font['glyf']
glyf.glyphs.update(rawGlyphs)
for n in ['base', 'shifted', 'dot', 'zzz', 'metrics', 'anchored', 'scaledanchor', 'nested', 'deepmetrics']:
    glyf[n].recalcBounds(glyf)
metrics = {n: (600, 100) for n in order}
metrics.update({'.notdef': (500, 0), 'shifted': (300, 80), 'dot': (50, 0), 'metrics': (600, 90),
                'deepmetrics': (700, 7), 'zzz': (10, 0)})
fb.setupHorizontalMetrics(metrics)
fb.setupHorizontalHeader(ascent=800, descent=-200)
fb.setupNameTable({'familyName': 'Composite Test', 'styleName': 'Regular'})
fb.setupOS2()
fb.setupPost()
fb.font['head'].indexToLocFormat = 1
fb.save('composite.ttf')

# 'zzz' is outside the font: maxp says one glyph fewer.
b = bytearray(open('composite.ttf', 'rb').read())
n = struct.unpack('>H', b[4:6])[0]
for i in range(n):
    tag, _, off, ln = struct.unpack('>4sIII', b[12 + 16 * i:28 + 16 * i])
    if tag == b'maxp':
        struct.pack_into('>H', b, off + 4, len(order) - 1)
        # maxp's checksum is not checked by HarfBuzz or sfnt.
open('composite.ttf', 'wb').write(bytes(b))

class Pen:
    def __init__(s): s.a = 0.0; s.pts = []; s.start = s.cur = None
    def _close(s):
        if s.start is not None:
            s.a += (s.cur[0] * s.start[1] - s.start[0] * s.cur[1]) / 2
        s.start = None
    def moveTo(s, p): s._close(); s.start = s.cur = p; s.pts.append(p)
    def lineTo(s, p):
        s.a += (s.cur[0] * p[1] - p[0] * s.cur[1]) / 2; s.cur = p; s.pts.append(p)
    def qCurveTo(s, *ps): raise ValueError('no curves expected')
    def curveTo(s, *ps): raise ValueError('no curves expected')
    def closePath(s): s._close()

font = hb.Font(hb.Face(hb.Blob(bytes(b))))
out = {}
for name in order[:-1]:
    pen = Pen()
    font.draw_glyph_with_pen(gid[name], pen)
    pen._close()
    xs = [p[0] for p in pen.pts]; ys = [p[1] for p in pen.pts]
    out[name] = {'gid': gid[name], 'area': pen.a,
                 'bounds': [min(xs), min(ys), max(xs), max(ys)] if xs else None}
json.dump(out, open('composite.golden.json', 'w'), indent=1, sort_keys=True)
