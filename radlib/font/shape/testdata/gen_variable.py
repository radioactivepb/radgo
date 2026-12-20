"""Regenerates the variable-font shaping test data.

Run with python3 -I gen_variable.py SRC_DIR from this directory, where
SRC_DIR holds the upstream variable fonts (all SIL OFL 1.1):

  NotoSansMono[wdth,wght].ttf  google/fonts ofl/notosansmono
  NotoSans[wdth,wght].ttf      google/fonts ofl/notosans
  JetBrainsMono[wght].ttf      JetBrains/JetBrainsMono fonts/variable

Needs fontTools and uharfbuzz (dev only; never needed to build or test).
Writes small subsets that keep the layout tables (GSUB, GPOS, GDEF with
its item variation store), a copy of the Noto Sans Mono subset with
FeatureVariations added (notosansmono-vf-featvar.ttf), and
variable.golden.txt: HarfBuzz's output at several instances.

Golden line format, tab separated: font file, options, text as code
points, expected glyphs as gid=cluster@xoff,yoff+xadv,yadv joined by '|'.
Options are space-separated: var=tag:value,... and features in HarfBuzz
syntax.
"""
import os, subprocess, sys
from fontTools.ttLib import TTFont
from fontTools.ttLib.tables import otTables as ot
from fontTools.varLib.featureVars import addFeatureVariations
import uharfbuzz as hb

SRC = sys.argv[1]

MARKS = 'á ö́ ệ Ǻ i̇́ g̃ ử n̰'
FONTS = {
    'notosansmono-vf-layout.ttf': ('NotoSansMono[wdth,wght].ttf',
                                   'Aaoeéil .Wg0&Ǻ ' + MARKS),
    'notosans-vf-layout.ttf': ('NotoSans[wdth,wght].ttf',
                               'AVATAR To Ty Wa Yo LT ffi fl Pj ' + MARKS),
    'jetbrainsmono-vf-layout.ttf': ('JetBrainsMono[wght].ttf',
                                    '-> => != === <!-- ::= 0x ff fi www ' + MARKS),
}

for out, (src, text) in FONTS.items():
    subprocess.run([sys.executable, '-I', '-m', 'fontTools.subset', os.path.join(SRC, src),
                    '--text=' + text, '--layout-features=*', '--glyph-names',
                    '--no-hinting', '--notdef-outline', '--name-IDs=*',
                    '--drop-tables+=STAT,gasp', '--output-file=' + out],
                   check=True)

# FeatureVariations: rvrn (which HarfBuzz always applies) and ss01 swap
# glyphs under conditions of every format. Records are tried in order and
# the first that holds wins.
f = TTFont('notosansmono-vf-layout.ttf')
cmap = f.getBestCmap()
g = {c: cmap[ord(c)] for c in 'aoeilW0g'}
addFeatureVariations(f, [
    ([{'wght': (0.5, 1.0)}], {g['a']: g['o']}),
    ([{'wdth': (-1.0, -0.4)}], {g['e']: g['i']}),
], featureTag='rvrn')
gsub = f['GSUB'].table
fv = gsub.FeatureVariations
rvrn = next(i for i, r in enumerate(gsub.FeatureList.FeatureRecord) if r.FeatureTag == 'rvrn')


def cond1(axis, lo, hi):
    c = ot.ConditionTable()
    c.Format, c.AxisIndex, c.FilterRangeMinValue, c.FilterRangeMaxValue = 1, axis, lo, hi
    return c


def condN(fmt, subs):
    c = ot.ConditionTable()
    c.Format = fmt
    if fmt == 5:
        c.ConditionTable = subs[0]
    else:
        c.ConditionCount, c.ConditionTable = len(subs), subs
    return c


# Lookups of their own for the hand-built records: W -> 0 and l -> g.
def single(mapping):
    lk = ot.Lookup()
    lk.LookupType, lk.LookupFlag = 1, 0
    st = ot.SingleSubst()
    st.mapping = mapping
    lk.SubTable, lk.SubTableCount = [st], 1
    gsub.LookupList.Lookup.append(lk)
    gsub.LookupList.LookupCount += 1
    return gsub.LookupList.LookupCount - 1


extraA = single({g['W']: g['0']})
extraB = single({g['l']: g['g']})


def record(conds, feature_index, lookups):
    r = ot.FeatureVariationRecord()
    r.ConditionSet = ot.ConditionSet()
    r.ConditionSet.ConditionTable, r.ConditionSet.ConditionCount = conds, len(conds)
    s = ot.FeatureTableSubstitution()
    s.Version = 0x00010000
    rec = ot.FeatureTableSubstitutionRecord()
    rec.FeatureIndex = feature_index
    rec.Feature = ot.Feature()
    rec.Feature.LookupListIndex, rec.Feature.LookupCount = lookups, len(lookups)
    s.SubstitutionRecord, s.SubstitutionCount = [rec], 1
    r.FeatureTableSubstitution = s
    return r


# A value condition reads GDEF's item variation store: reuse the first
# item, whatever it varies, offset so that it holds at the default and narrow widths fail it.
var_idx = 0
# Prepended, so they win: (wght high AND NOT wdth narrow) OR wdth very
# narrow -> extra lookup; value condition -> extra lookup too.
fv.FeatureVariationRecord[:0] = [
    record([condN(4, [condN(3, [cond1(0, 0.8, 1.0), condN(5, [cond1(1, -1.0, -0.5)])]),
                      cond1(1, -1.0, -0.9)])], rvrn, [extraA]),
    record([condN(2, [])], rvrn, [extraB]),
]
c2 = fv.FeatureVariationRecord[1].ConditionSet.ConditionTable[0]
c2.DefaultValue, c2.VarIdx = 10, var_idx
fv.FeatureVariationCount = len(fv.FeatureVariationRecord)
f.save('notosansmono-vf-featvar.ttf')

INST = {
    'notosansmono-vf-layout.ttf': [{}, {'wght': 700}, {'wght': 100, 'wdth': 62.5},
                                   {'wght': 650, 'wdth': 80}, {'wght': 900}, {'wdth': 75}],
    'notosans-vf-layout.ttf': [{}, {'wght': 900}, {'wght': 100, 'wdth': 62.5},
                               {'wght': 550, 'wdth': 87.5}, {'wght': 300}],
    'jetbrainsmono-vf-layout.ttf': [{}, {'wght': 800}, {'wght': 100}, {'wght': 250}],
    'notosansmono-vf-featvar.ttf': [{}, {'wght': 700}, {'wght': 900}, {'wght': 900, 'wdth': 62.5},
                                    {'wght': 900, 'wdth': 75}, {'wdth': 62.5}, {'wdth': 65},
                                    {'wdth': 80}, {'wght': 400, 'wdth': 70}, {'wght': 200},
                                    {'wght': 600, 'wdth': 95}],
}
CASES = {
    'notosansmono-vf-layout.ttf': [('', FONTS['notosansmono-vf-layout.ttf'][1])],
    'notosans-vf-layout.ttf': [('', FONTS['notosans-vf-layout.ttf'][1]), ('-kern', 'AVATAR To Ty')],
    'jetbrainsmono-vf-layout.ttf': [('', FONTS['jetbrainsmono-vf-layout.ttf'][1]),
                                    ('dir=rtl', 'á => !=')],
    'notosansmono-vf-featvar.ttf': [('', 'aeilWo0g ' + MARKS)],
}


def shape(path, loc, opts, text):
    font = hb.Font(hb.Face(hb.Blob.from_file_path(path)))
    if loc:
        font.set_variations(loc)
    buf = hb.Buffer()
    buf.add_codepoints([ord(c) for c in text])
    feats = {}
    for o in opts.split():
        if o.startswith('dir='):
            buf.direction = o[4:]
        else:
            for x in o.split(','):
                feats[x.lstrip('+-')] = 0 if x.startswith('-') else 1
    buf.guess_segment_properties()
    hb.shape(font, buf, feats)
    return '|'.join('%d=%d@%d,%d+%d,%d' % (i.codepoint, i.cluster, p.x_offset, p.y_offset, p.x_advance, p.y_advance)
                    for i, p in zip(buf.glyph_infos, buf.glyph_positions))


with open('variable.golden.txt', 'w', encoding='utf-8') as w:
    for path, locs in INST.items():
        for loc in locs:
            for opts, text in CASES[path]:
                o = ' '.join(([('var=' + ','.join('%s:%g' % kv for kv in loc.items()))] if loc else []) + opts.split())
                w.write('%s\t%s\t%s\t%s\n' % (path, o, ' '.join('%04X' % ord(c) for c in text), shape(path, loc, opts, text)))

# Glyph extents (fallback mark positioning and vertical origins use them):
# at an instance HarfBuzz takes the varied outline's rounded box.
with open('variable-extents.golden.txt', 'w', encoding='utf-8') as w:
    for path in ['notosansmono-vf-layout.ttf', 'jetbrainsmono-vf-layout.ttf']:
        for loc in INST[path]:
            font = hb.Font(hb.Face(hb.Blob.from_file_path(path)))
            if loc:
                font.set_variations(loc)
            ext = []
            for gid in range(TTFont(path)['maxp'].numGlyphs):
                e = font.get_glyph_extents(gid)
                ext.append('%d,%d,%d,%d' % (e.x_bearing, e.y_bearing, e.width, e.height))
            w.write('%s\t%s\t%s\n' % (path, ','.join('%s:%g' % kv for kv in loc.items()), ' '.join(ext)))
