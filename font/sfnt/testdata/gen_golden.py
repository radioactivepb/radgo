# Writes <font>.golden.json for the sfnt tests from fontTools (outlines,
# metrics, cmap) and HarfBuzz hb-shape (kerning). Regenerate with:
#   python3 -I gen_golden.py
# The subset fonts were made with fontTools.subset from DejaVu Sans 2.37,
# Inter 4.0 and Cantarell 0.303 (see README.md).
import json, subprocess
from fontTools.ttLib import TTFont
from fontTools.pens.areaPen import AreaPen
from fontTools.pens.boundsPen import ControlBoundsPen

TEXT = 'Hello, World! AVATAR Typography fiﬁ éßü€ 0123456789 Wavy "quotes" ÆØÅ ĀŁ'
KERN_CHARS = sorted(set('AVTWYoyaerl.,'))

def golden(path, out, index=0):
    f = TTFont(path, fontNumber=index)
    gs = f.getGlyphSet()
    order = f.getGlyphOrder()
    cmap = f.getBestCmap()
    hhea, os2, head = f['hhea'], f['OS/2'], f['head']
    g = {
        'unitsPerEm': head.unitsPerEm,
        'numGlyphs': f['maxp'].numGlyphs,
        'ascent': hhea.ascent, 'descent': hhea.descent, 'lineGap': hhea.lineGap,
        'useTypo': bool(os2.fsSelection & (1 << 7)),
        'typo': [os2.sTypoAscender, os2.sTypoDescender, os2.sTypoLineGap],
        'xHeight': getattr(os2, 'sxHeight', 0), 'capHeight': getattr(os2, 'sCapHeight', 0),
        'weight': os2.usWeightClass,
        'family': f['name'].getDebugName(1),
        'cmap': {}, 'glyphs': [], 'kern': {},
    }
    for ch in sorted(set(TEXT)) + ['一', '\U0001F600']:
        g['cmap'][str(ord(ch))] = order.index(cmap[ord(ch)]) if ord(ch) in cmap else 0
    for gid, name in enumerate(order):
        ap, bp = AreaPen(gs), ControlBoundsPen(gs)
        gs[name].draw(ap)
        gs[name].draw(bp)
        adv, lsb = f['hmtx'][name]
        g['glyphs'].append({'adv': adv, 'lsb': lsb, 'area': ap.value,
                            'bounds': list(bp.bounds) if bp.bounds else None})
    for a in KERN_CHARS:
        for b in KERN_CHARS:
            if ord(a) not in cmap or ord(b) not in cmap:
                continue
            r = subprocess.run(['hb-shape', '--features=-liga,-clig,-dlig,-calt,-ccmp,-locl,-rlig,kern',
                                '--font-funcs=ot', '--face-index=%d' % index, '--output-format=json',
                                path, a + b], capture_output=True, text=True, check=True)
            gl = json.loads(r.stdout)
            if len(gl) != 2:
                continue
            g1 = order.index(cmap[ord(a)])
            k = gl[0]['ax'] + gl[1]['dx'] - f['hmtx'][order[g1]][0]
            if k:
                g['kern'][a + b] = k
    json.dump(g, open(out, 'w'), indent=0, sort_keys=True)

golden('dejavu-subset.ttf', 'dejavu-subset.golden.json')
golden('dejavu-kern.ttf', 'dejavu-kern.golden.json')
golden('inter-subset.otf', 'inter-subset.golden.json')
golden('cantarell-subset.otf', 'cantarell-subset.golden.json')
golden('pair.ttc', 'pair-1.golden.json', index=1)
