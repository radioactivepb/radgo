"""Regenerates jbmono-calt.ttf and calt.golden.txt.

Run with python3 -I gencalt.py from this directory. Needs fontTools and
uharfbuzz (dev only; never needed to build or test; recorded with uharfbuzz
0.57.0, HarfBuzz 15.0.0) and JetBrains Mono
Regular 2.304 (Debian fonts-jetbrains-mono 2.304+ds-4) at
/usr/share/fonts/truetype/jetbrains-mono/JetBrainsMono-Regular.ttf.

JetBrains Mono is under the SIL Open Font License 1.1 with no Reserved Font
Name (LICENSE-jetbrainsmono.txt). The subset keeps printable ASCII and every
layout feature, so its code ligatures (calt: chained contextual
substitutions that turn "->", "!=", "===" and friends into ligature parts
over spacer glyphs, keeping every cell the same width) survive.

The golden format is gen.py's: options, text as code points, expected
glyphs as gid=cluster@xoff,yoff+xadv,yadv joined by '|'. The expected
glyphs come from HarfBuzz (uharfbuzz), not from font/shape.
"""
import subprocess, sys
import uharfbuzz as hb

SRC = '/usr/share/fonts/truetype/jetbrains-mono/JetBrainsMono-Regular.ttf'
OUT = 'jbmono-calt.ttf'

subprocess.run([sys.executable, '-I', '-m', 'fontTools.subset', SRC,
                '--unicodes=U+0020-007E', '--layout-features=*',
                '--glyph-names', '--no-hinting', '--desubroutinize',
                '--output-file=' + OUT],
               check=True)

CASES = [
    # The code ligatures terminals depend on, alone and in context.
    ('', '->'), ('', '!='), ('', '==='), ('', '=='), ('', '!=='),
    ('', '<='), ('', '>='), ('', '=>'), ('', '<-'), ('', '<->'),
    ('', '::'), ('', '...'), ('', '&&'), ('', '||'), ('', '//'),
    ('', '/*'), ('', '<!--'), ('', '-->'), ('', '|>'), ('', '++'),
    ('', 'a->b != c === d'),
    ('', 'if (x != y && y === z) { return a->b; }'),
    # Context breaks: runs that are longer or shorter than a ligature,
    # and ligature characters next to other ones.
    ('', '---->'), ('', '====='), ('', '!!='), ('', '-> ->'),
    ('', 'x=-1'), ('', '=!='),
    # Turning calt off leaves the plain glyphs.
    ('-calt', '-> != ==='),
    ('-calt[2:4]', '->->'),
]

font = hb.Font(hb.Face(hb.Blob.from_file_path(OUT)))

def parse_feature(f):
    val = 1
    if f[0] == '-':
        f, val = f[1:], 0
    elif f[0] == '+':
        f = f[1:]
    if '[' in f:
        f, r = f.split('[')
        a, b = r.rstrip(']').split(':')
        return {f: [(int(a), int(b), val)]}
    return {f: val}

def shape(opts, text):
    buf = hb.Buffer()
    buf.add_codepoints([ord(c) for c in text])
    feats = {}
    for o in opts.split():
        for f in o.split(','):
            feats.update(parse_feature(f))
    buf.guess_segment_properties()
    hb.shape(font, buf, feats)
    return '|'.join('%d=%d@%d,%d+%d,%d' % (i.codepoint, i.cluster, p.x_offset, p.y_offset, p.x_advance, p.y_advance)
                    for i, p in zip(buf.glyph_infos, buf.glyph_positions))

with open('calt.golden.txt', 'w', encoding='utf-8') as w:
    for opts, text in CASES:
        w.write('%s\t%s\t%s\n' % (opts, ' '.join('%04X' % ord(c) for c in text), shape(opts, text)))
