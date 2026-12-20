"""Regenerates dejavu-shape.ttf and shape.golden.txt.

Run with python3 -I gen.py from this directory. Needs fontTools and
uharfbuzz (dev only; never needed to build or test) and DejaVu Sans 2.37 at
/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf.

Golden line format, tab separated: options, text as code points, expected
glyphs as gid=cluster@xoff,yoff+xadv,yadv joined by '|'. Options are
space-separated: dir=, script=, lang=, and features in HarfBuzz syntax.
"""
import subprocess, sys
import uharfbuzz as hb

SRC = '/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf'
OUT = 'dejavu-shape.ttf'
UNICODES = ','.join([
    'U+0020-007E', 'U+00A0-00FF', 'U+0131', 'U+0300-036F', 'U+0590-05FF',
    'U+0600-06FF', 'U+07C0-07FF', 'U+0E80-0EFF', 'U+200B-200F', 'U+2010',
    'U+25CC', 'U+FB00-FB4F', 'U+FEFB', 'U+1EA0', 'U+01C4',
])

subprocess.run([sys.executable, '-I', '-m', 'fontTools.subset', SRC,
                '--unicodes=' + UNICODES, '--layout-features=*',
                '--glyph-names', '--no-hinting', '--output-file=' + OUT],
               check=True)

CASES = [
    ('', 'office affluent fjord'),
    ('-liga', 'office affluent'),
    ('', 'AVATAR To Wa Yo'),
    ('-kern', 'AVATAR To'),
    ('', 'é ậ q̃̀ ï'),
    ('', 'x̣̰́̂'),
    ('', 'Ǆ Ạ ñ'),
    ('', 'سلام عليكم'),
    ('', 'لا لأ ﻻ'),
    ('', 'مَرْحَبًا بِكُمْ'),
    ('', 'ـبـ ب‍ب ب‌ب'),
    ('-init,-medi', 'بببب'),
    ('fina[1:2]', 'بببب'),
    ('', 'العربية ١٢٣ abc'),
    ('', 'שָׁלוֹם עֲלֵיכֶם'),
    ('', 'בּ כּ פּ שׁ שׂ'),
    ('', 'אָֽ'),
    ('', 'ສະບາຍດີ ຄຳ'),
    ('', 'ߒߞߏ ߓߊ߲ߓߊ߫'),
    ('dir=rtl', 'abc'),
    ('dir=ltr script=Arab', 'ابت'),
    ('lang=tr', 'fi ı'),
    ('', '́a'),
    ('', 'a​b­c'),
    # Syllabic shapers without script coverage: Khmer inserts dotted
    # circles and reorders; Indic, Myanmar and USE fall back to the
    # default shaper because DejaVu's GSUB has no such script.
    ('', '\u17b6'), ('', '\u17c1\u1780'), ('', '\u17c1\u17c1'),
    ('', '\u093f'), ('', '\u0915\u094d\u0937'), ('', '\u1031\u1000'),
    ('', '\u1b05\u1b44\u1b13'),
]

font = hb.Font(hb.Face(hb.Blob.from_file_path(OUT)))

def shape(opts, text):
    buf = hb.Buffer()
    buf.add_codepoints([ord(c) for c in text])
    feats = {}
    for o in opts.split():
        if o.startswith('dir='):
            buf.direction = o[4:]
        elif o.startswith('script='):
            buf.script = o[7:]
        elif o.startswith('lang='):
            buf.language = o[5:]
        else:
            for f in o.split(','):
                feats.update(parse_feature(f))
    buf.guess_segment_properties()
    hb.shape(font, buf, feats)
    out = []
    for i, p in zip(buf.glyph_infos, buf.glyph_positions):
        out.append('%d=%d@%d,%d+%d,%d' % (i.codepoint, i.cluster, p.x_offset, p.y_offset, p.x_advance, p.y_advance))
    return '|'.join(out)

def parse_feature(f):
    val = 1
    if f[0] == '-':
        f, val = f[1:], 0
    elif f[0] == '+':
        f = f[1:]
    rng = None
    if '[' in f:
        f, r = f.split('[')
        a, b = r.rstrip(']').split(':')
        rng = (int(a), int(b))
    if rng:
        return {f: [(rng[0], rng[1], val)]}
    return {f: val}

with open('shape.golden.txt', 'w', encoding='utf-8') as w:
    for opts, text in CASES:
        opt = ' '.join(o for o in opts.split()) if opts else ''
        w.write('%s\t%s\t%s\n' % (opt, ' '.join('%04X' % ord(c) for c in text), shape(opt, text)))
