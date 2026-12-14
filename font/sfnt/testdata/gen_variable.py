# Writes variable.golden.json: HarfBuzz's view of the two variable test
# fonts at several instances (normalized coordinates, advances with and
# without HVAR, MVAR-adjusted metrics, and every glyph's outline drawn by
# hb_font_draw_glyph), and notosansmono-vf-w700-wd80.ttf, a static
# instance cut by fontTools' instancer, an independent second reference.
# Regenerate with:
#   python3 -I gen_variable.py
# (needs fontTools and uharfbuzz; the fonts are fontTools subsets, see
# README.md).
import io, json
from fontTools.ttLib import TTFont
from fontTools.varLib import instancer
import uharfbuzz as hb

FONTS = {
    'notosansmono-vf-subset.ttf': [
        {}, {'wght': 700}, {'wght': 100, 'wdth': 62.5}, {'wght': 650, 'wdth': 80},
        {'wght': 2000, 'wdth': 10}, {'wdth': 75},
    ],
    'jetbrainsmono-vf-subset.ttf': [
        {}, {'wght': 800}, {'wght': 250},
    ],
}


def num(v):
    v = round(v, 3)
    return int(v) if v == int(v) else v


class Pen:
    def __init__(s): s.segs = []
    # Points are flattened and rounded to 1/1000 unit to keep the file
    # small; the test compares within 1/500.
    def add(s, op, *ps): s.segs.append([op] + [num(v) for p in ps for v in p])
    def moveTo(s, p): s.add('M', p)
    def lineTo(s, p): s.add('L', p)
    def qCurveTo(s, *ps):
        # HarfBuzz's pen gets one quadratic per call.
        assert len(ps) == 2, ps
        s.add('Q', *ps)
    def curveTo(s, *ps): s.add('C', *ps)
    def closePath(s): pass


def without(data, table):
    f = TTFont(io.BytesIO(data))
    del f[table]
    b = io.BytesIO()
    f.save(b)
    return b.getvalue()


def hbfont(data, loc):
    font = hb.Font(hb.Face(hb.Blob(data)))
    if loc:
        font.set_variations(loc)
    return font


def metrics(font):
    T = hb.OTMetricsTag
    out = {}
    for k, t in [('ascent', T.HORIZONTAL_ASCENDER), ('descent', T.HORIZONTAL_DESCENDER),
                 ('lineGap', T.HORIZONTAL_LINE_GAP), ('xHeight', T.X_HEIGHT), ('capHeight', T.CAP_HEIGHT)]:
        out[k] = font.get_metric_position(t)
    return out


out = {}
for name, locs in FONTS.items():
    data = open(name, 'rb').read()
    nohvar = without(data, 'HVAR')
    tt = TTFont(name)
    n = tt['maxp'].numGlyphs
    cases = []
    for loc in locs:
        font = hbfont(data, loc)
        nfont = hbfont(nohvar, loc)
        glyphs = []
        for g in range(n):
            pen = Pen()
            font.draw_glyph_with_pen(g, pen)
            glyphs.append({'adv': font.get_glyph_h_advance(g),
                           'advNoHVAR': nfont.get_glyph_h_advance(g),
                           'segs': pen.segs})
        cases.append({'loc': loc, 'coords': list(font.get_var_coords_normalized()),
                      'metrics': metrics(font), 'glyphs': glyphs})
    out[name] = cases
# avar version 2: Noto Sans Mono's avar with a variation store added
# that moves wdth with wght and wght with wdth. Only the table is kept;
# the test swaps it into the font.
from fontTools.ttLib.tables import otTables as ot
from fontTools.varLib import builder
f = TTFont('notosansmono-vf-subset.ttf')
av = f['avar']
av.majorVersion = 2
t = ot.avar()
t.Version = 0x00020000
reg = builder.buildVarRegionList([{'wght': (0, 1.0, 1.0)}, {'wdth': (-1.0, -1.0, 0)}], ['wght', 'wdth'])
vd = builder.buildVarData([0, 1], [[-8192, 0], [0, 3000]], optimize=False)
t.VarStore = builder.buildVarStore(reg, [vd])
t.VarIdxMap = builder.buildDeltaSetIndexMap([0x00000001, 0x00000000])
av.table = t
b = io.BytesIO()
f.save(b)
data = b.getvalue()
avar2 = {'table': TTFont(io.BytesIO(data)).reader['avar'].hex(), 'cases': []}
for loc in [{}, {'wght': 900}, {'wght': 650, 'wdth': 80}, {'wdth': 62.5}, {'wght': 900, 'wdth': 62.5}, {'wght': 200, 'wdth': 90}]:
    font = hbfont(data, loc)
    avar2['cases'].append({'loc': loc, 'coords': list(font.get_var_coords_normalized())})
out['avar2'] = avar2
json.dump(out, open('variable.golden.json', 'w'), indent=None, separators=(',', ':'), sort_keys=True)

f = TTFont('notosansmono-vf-subset.ttf')
s = instancer.instantiateVariableFont(f, {'wght': 700, 'wdth': 80})
s.save('notosansmono-vf-w700-wd80.ttf')
