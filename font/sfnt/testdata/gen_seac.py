# Writes seac.otf, a small CFF font whose glyphs use the Type 1 leftovers
# that installed fonts rarely use (seac accents through endchar, and
# dotsection), and seac.golden.json with HarfBuzz's outline of every glyph
# (control bounds and signed area, from hb_font_draw_glyph). Regenerate
# with:
#   python3 -I gen_seac.py
# (needs fontTools and uharfbuzz).
import json
from fontTools.fontBuilder import FontBuilder
from fontTools.misc.psCharStrings import T2CharString
import uharfbuzz as hb

def cs(*program):
    return T2CharString(program=list(program))

order = ['.notdef', 'A', 'grave', 'E', 'Agrave', 'Egrave', 'dotted', 'badseac', 'nestseac']
charstrings = {
    '.notdef': cs('endchar'),
    # A box from (100,0) to (500,600).
    'A': cs(100, 0, 'rmoveto', 400, 600, -400, 'hlineto', 'endchar'),
    'grave': cs(0, 0, 'rmoveto', 100, 100, -100, 'hlineto', 'endchar'),
    'E': cs(50, 0, 'rmoveto', 300, 500, -300, 'hlineto', 'endchar'),
    # seac: A, then grave moved by (250, 650).
    'Agrave': cs(250, 650, 65, 193, 'endchar'),
    # The same with a width operand first, and a stem hint before it.
    'Egrave': cs(520, 0, 50, 'hstem', 120, 550, 69, 193, 'endchar'),
    # dotsection (12 0, "ignore" to fontTools) is a deprecated no-op.
    'dotted': cs(100, 0, 'rmoveto', 'ignore', 200, 300, -200, 'hlineto', 'ignore', 'endchar'),
    # The base (code 66, B) is not in the font.
    'badseac': cs(0, 0, 66, 193, 'endchar'),
    # The base is a seac glyph itself (code 0xE1 is AE, mapped below).
    'nestseac': cs(0, 0, 0xE1, 193, 'endchar'),
}
order.append('AE')
charstrings['AE'] = cs(0, 0, 65, 193, 'endchar')
fb = FontBuilder(1000, isTTF=False)
fb.setupGlyphOrder(order)
fb.setupCharacterMap({0x41 + i: n for i, n in enumerate(order[1:])})
fb.setupCFF('SeacTest', {'FullName': 'Seac Test'}, charstrings, {})
fb.setupHorizontalMetrics({n: (600, 0) for n in order})
fb.setupHorizontalHeader(ascent=800, descent=-200)
fb.setupNameTable({'familyName': 'Seac Test', 'styleName': 'Regular'})
fb.setupOS2()
fb.setupPost()
fb.save('seac.otf')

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

font = hb.Font(hb.Face(hb.Blob.from_file_path('seac.otf')))
out = {}
for gid, name in enumerate(order):
    pen = Pen()
    font.draw_glyph_with_pen(gid, pen)
    pen._close()
    xs = [p[0] for p in pen.pts]; ys = [p[1] for p in pen.pts]
    out[name] = {'gid': gid, 'area': pen.a,
                 'bounds': [min(xs), min(ys), max(xs), max(ys)] if xs else None}
json.dump(out, open('seac.golden.json', 'w'), indent=1, sort_keys=True)
