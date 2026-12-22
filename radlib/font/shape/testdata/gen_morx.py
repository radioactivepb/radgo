"""Regenerates morx.ttf and morx.golden.txt.

Run with python3 -I gen_morx.py [first-seed count out.txt] from this
directory. Needs fontTools and uharfbuzz (dev only; never needed to build
or test).

morx.ttf is a small font made here: a glyph for each character of CHARS
and some more, with a feat table and no layout tables. Each "font" line of
the golden file is a morx table in hex, made of random subtables of every
type and lookup format; the test puts it on morx.ttf. The lines after it
hold shaped text, as in shape.golden.txt (see gen.py), with the glyphs
HarfBuzz gives. Machines are random, so they also do what no font maker
would.
"""
import io, random, struct, sys
import uharfbuzz as hb
from fontTools.fontBuilder import FontBuilder
from fontTools.ttLib import TTFont, newTable
from fontTools.ttLib.tables.DefaultTable import DefaultTable
from fontTools.pens.ttGlyphPen import TTGlyphPen

CHARS = 'abcdefgh ' + '\u05d0\u05d1\u05d2\u0627\u0628' + '\u200d\ufe0f\u0301' + \
    '\U0001F1FA\U0001F1F8\U0001F44D\U0001F3FD\U0001F468'
NGLYPHS = 48
FEAT_TYPES = {1: 0, 6: 0x8000, 17: 0x8000, 35: 0, 37: 0x8000}


def raw(tag, blob):
    t = DefaultTable(tag)
    t.data = blob
    return t


def base():
    names = ['.notdef'] + ['g%d' % i for i in range(1, NGLYPHS)]
    fb = FontBuilder(1000, isTTF=True)
    fb.setupGlyphOrder(names)
    fb.setupCharacterMap({ord(c): names[i + 1] for i, c in enumerate(CHARS)})
    glyphs = {}
    for i, n in enumerate(names):
        pen = TTGlyphPen(None)
        pen.moveTo((0, 0)); pen.lineTo((0, 100 + i)); pen.lineTo((100, 0)); pen.closePath()
        glyphs[n] = pen.glyph()
    fb.setupGlyf(glyphs)
    fb.setupHorizontalMetrics({n: (400 + 3 * i, 0) for i, n in enumerate(names)})
    fb.setupHorizontalHeader(ascent=800, descent=-200)
    fb.setupNameTable({'familyName': 'morx test', 'styleName': 'Regular'})
    fb.setupOS2()
    fb.setupPost()
    fb.font['head'].created = fb.font['head'].modified = 2082844800 + 86400 * 365 * 40
    fb.font.recalcTimestamp = False
    feat = struct.pack('>IHHI', 0x10000, len(FEAT_TYPES), 0, 0)
    for t, fl in sorted(FEAT_TYPES.items()):
        feat += struct.pack('>HHIHh', t, 1, 12 + 12 * len(FEAT_TYPES), fl, 256)
    feat += struct.pack('>Hh', 0, 256)
    fb.font['feat'] = raw('feat', feat)
    out = io.BytesIO()
    fb.font.save(out)
    return out.getvalue()


def lookup(r, value, density=0.6):
    """A lookup table of a random format that gives value() for some glyphs."""
    # Format 10 has a test of its own: HarfBuzz does not read it here.
    fmt = r.choice([0, 2, 4, 6, 8])
    def bsh(units, size):
        n = len(units)
        p = 1
        while p * 2 <= n: p *= 2
        end = b''
        if r.random() < .5:
            end = b'\xff\xff\xff\xff' + b'\0' * (size - 4)
        return struct.pack('>HHHHHH', fmt, size, n, p * size, p.bit_length() - 1, (n - p) * size) + b''.join(units) + end
    segs = []
    g = r.randrange(4)
    while g < NGLYPHS:
        e = min(g + r.randrange(6), NGLYPHS - 1)
        segs.append((g, e))
        g = e + 1 + r.randrange(4)
    if fmt == 0:
        return struct.pack('>H', 0) + b''.join(struct.pack('>H', value()) for _ in range(NGLYPHS))
    if fmt == 2:
        return bsh([struct.pack('>HHH', e, s, value()) for s, e in segs], 6)
    if fmt == 4:
        off = 12 + 6 * len(segs) + 6
        units, vals = [], b''
        for s, e in segs:
            units.append(struct.pack('>HHH', e, s, off + len(vals)))
            vals += b''.join(struct.pack('>H', value()) for _ in range(e - s + 1))
        t = bsh(units, 6)
        return t + b'\0' * (off - len(t)) + vals
    if fmt == 6:
        gs = [g for g in range(NGLYPHS) if r.random() < density]
        return bsh([struct.pack('>HH', g, value()) for g in gs], 4)
    s, e = r.choice(segs)
    s = min(s, 8); e = max(e, 24)
    vals = [value() for _ in range(e - s + 1)]
    return struct.pack('>HHH', 8, s, len(vals)) + b''.join(struct.pack('>H', v) for v in vals)


def pad(b): return b + b'\0' * (-len(b) % 4)


def glyph(r): return r.randrange(1, NGLYPHS)


def machine(r, entry, extra_len, nent, idle):
    """The classes, states and entries of a random machine; extra tables
    of the subtable type start right after its header. In the start state
    the end of the text and a glyph without a class do nothing (idle):
    HarfBuzz counts on that and passes over them without asking the
    machine."""
    ncl, nst = r.randrange(5, 9), r.randrange(2, 6)
    classes = pad(lookup(r, lambda: r.randrange(1 if r.random() < .1 else 4, ncl)))
    ents = [entry(nst) for _ in range(nent)] + [idle]
    cells = [r.randrange(nent) for _ in range(ncl * nst)]
    cells[0] = cells[1] = nent
    states = pad(b''.join(struct.pack('>H', c) for c in cells))
    head = 16 + extra_len
    o1, o2 = head + len(classes), head + len(classes) + len(states)
    body = classes + states + pad(b''.join(ents))
    return struct.pack('>IIII', ncl, head, o1, o2), body, head + len(body)


def subtable(r, typ):
    def flags(bits, p=.45):
        return sum(b for b in bits if r.random() < p)
    dont = 0x4000 if r.random() < .3 else 0
    if typ == 0:
        h, b, _ = machine(r, lambda n: struct.pack('>HH', r.randrange(n), flags([0x8000, 0x2000]) | (dont if r.random() < .2 else 0) | r.randrange(16)), 0, 10, bytes(4))
        return h + b
    if typ == 1:
        nl = r.randrange(1, 4)
        idx = lambda: r.choice([0xFFFF, r.randrange(nl)])
        h, b, end = machine(r, lambda n: struct.pack('>HHHH', r.randrange(n), flags([0x8000]) | (dont if r.random() < .2 else 0), idx(), idx()), 4, 10, b'\0\0\0\0' + b'\xff' * 4)
        ls, off = b'', 4 * nl
        offs = b''
        for _ in range(nl):
            offs += struct.pack('>I', off + len(ls))
            ls += pad(lookup(r, lambda: glyph(r), .4))
        return h + struct.pack('>I', end) + b + offs + ls
    if typ == 2:
        nact, ncomp, nlig = 12, 2 * NGLYPHS, 20
        h, b, end = machine(r, lambda n: struct.pack('>HHH', r.randrange(n), flags([0x8000], .7) | flags([0x2000], .3) | (dont if r.random() < .2 else 0), r.randrange(nact)), 12, 12, bytes(6))
        acts = []
        for i in range(nact):
            a = r.randrange(-4, NGLYPHS + 4) & 0x3FFFFFFF
            if r.random() < .35 or i == nact - 1: a |= 0x80000000
            if r.random() < .2: a |= 0x40000000
            acts.append(struct.pack('>I', a))
        comps = pad(b''.join(struct.pack('>H', r.randrange(7)) for _ in range(ncomp)))
        ligs = pad(b''.join(struct.pack('>H', glyph(r)) for _ in range(nlig)))
        a = b''.join(acts)
        return h + struct.pack('>III', end, end + len(a), end + len(a) + len(comps)) + b + a + comps + ligs
    if typ == 4:
        return pad(lookup(r, lambda: glyph(r), .3))
    if typ == 5:
        nl = 8
        def entry(n):
            c, m = r.randrange(4), r.randrange(4)
            return struct.pack('>HHHH', r.randrange(n), flags([0x8000, 0x2000, 0x1000, 0x800, 0x400]) | (dont if r.random() < .2 else 0) | c << 5 | m,
                               r.choice([0xFFFF, 0xFFFF, r.randrange(nl - 3)]), r.choice([0xFFFF, 0xFFFF, r.randrange(nl - 3)]))
        h, b, end = machine(r, entry, 4, 8, b'\0\0\0\0' + b'\xff' * 4)
        return h + struct.pack('>I', end) + b + b''.join(struct.pack('>H', glyph(r)) for _ in range(nl))


# Settings the chain's features answer to, and the features that ask.
FEATS = [(35, 2), (35, 3), (35, 4), (35, 5), (1, 2), (1, 3), (6, 0), (6, 1), (37, 1), (3, 3), (17, 2)]
ASK = ['', '', '', 'ss01', '-ss01', 'ss02,ss01', 'ss01,-ss01', '-liga', 'liga', 'tnum', 'pnum', 'smcp', 'aalt=2', 'kern', 'onum']


def morx(r):
    chains = []
    version = r.choice([2, 3])
    for _ in range(r.choice([1, 1, 2])):
        subs = b''
        n = r.choice([1, 1, 2, 3])
        for _ in range(n):
            typ = r.choice([0, 1, 2, 2, 4, 5])
            body = subtable(r, typ)
            cov = typ | r.choice([0, 0, 0x20000000, 0x80000000]) | r.choice([0, 0, 0x40000000]) | r.choice([0, 0x10000000])
            subs += struct.pack('>III', 12 + len(body), cov, r.choice([1, 1, 1, 2, 4])) + body
        fs = b''
        picks = r.sample(FEATS, r.randrange(4))
        for t, s in picks:
            fs += struct.pack('>HHII', t, s, r.choice([0, 1, 2, 4]), 0xFFFFFFFF ^ r.choice([0, 1, 2, 4]))
        c = fs + subs
        if version == 3:
            c += b'\xff' * 4 * n  # no glyph coverage for any subtable
        chains.append(struct.pack('>IIII', r.choice([1, 1, 3]), 16 + len(c), len(picks), n) + c)
    return struct.pack('>HHI', version, 0, len(chains)) + b''.join(chains)


def text(r):
    p = r.random()
    if p < .5: pool = CHARS[:9]
    elif p < .7: pool = CHARS[9:14] + ' '
    else: pool = CHARS
    return ''.join(r.choice(pool) for _ in range(r.randrange(1, 12)))


def main():
    if len(sys.argv) > 1:
        first, count, out = int(sys.argv[1]), int(sys.argv[2]), sys.argv[3]
        data = open('morx.ttf', 'rb').read()
    else:
        first, count, out = 1, 60, 'morx.golden.txt'
        data = base()
        open('morx.ttf', 'wb').write(data)
    lines = ['# Generated by gen_morx.py with HarfBuzz ' + hb.version_string()]
    for seed in range(first, first + count):
        r = random.Random(seed)
        blob = morx(r)
        f = TTFont(io.BytesIO(data))
        f['morx'] = raw('morx', blob)
        o = io.BytesIO(); f.save(o)
        font = hb.Font(hb.Face(o.getvalue()))
        lines.append('font\t%d\t%s' % (seed, blob.hex()))
        for _ in range(8):
            t = text(r)
            opts = r.choice(['', '', '', 'dir=rtl', 'dir=ttb'])
            if opts == 'dir=ttb':
                t = t.replace('\u0301', 'a')  # HarfBuzz before 15.2 misplaces these; see vertical-marks.golden.txt
            feats = r.choice(ASK)
            buf = hb.Buffer()
            buf.add_codepoints([ord(c) for c in t])
            if opts: buf.direction = opts[4:]
            buf.guess_segment_properties()
            try:
                hb.shape(font, buf, parse(feats))
            except MemoryError:
                continue  # HarfBuzz gave up: the machine loops
            if len(buf) > 64:
                continue  # a machine that inserts without end
            gl = '|'.join('%d=%d@%d,%d+%d,%d' % (i.codepoint, i.cluster, p.x_offset, p.y_offset, p.x_advance, p.y_advance)
                          for i, p in zip(buf.glyph_infos, buf.glyph_positions))
            lines.append('%s\t%s\t%s' % ((opts + ' ' + feats).strip(), ' '.join('%04X' % ord(c) for c in t), gl))
    open(out, 'w').write('\n'.join(lines) + '\n')


def parse(feats):
    # A repeated feature: the last one wins, as in the test's Go code.
    d = {}
    for x in filter(None, feats.split(',')):
        if '=' in x: k, v = x.split('='); v = int(v)
        elif x[0] == '-': k, v = x[1:], 0
        else: k, v = x, 1
        d.pop(k, None)
        d[k] = v
    return d


main()
