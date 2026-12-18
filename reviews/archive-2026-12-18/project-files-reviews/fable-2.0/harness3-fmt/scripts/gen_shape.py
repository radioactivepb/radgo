import sys, random, json, os
sys.path.insert(0, '/root/work/fmt/py/site')
import uharfbuzz as hb
print(hb.__version__, hb.version_string(), file=sys.stderr)
rnd = random.Random(int(sys.argv[1]))
N = int(sys.argv[2])
fonts = sys.argv[3:]
from fontTools.ttLib import TTFont
out = open(f'/root/work/fmt/corp/shape_{sys.argv[1]}.jsonl', 'w'); cases = []; tsv = []
# script ranges for random text
ranges = {
 'Latn': [(0x20, 0x7e), (0xa0, 0x24f), (0x300, 0x36f), (0x1e00, 0x1eff), (0x2000, 0x206f)],
 'Arab': [(0x600, 0x6ff), (0x750, 0x77f), (0x8a0, 0x8ff), (0xfb50, 0xfdff), (0xfe70, 0xfeff), (0x20, 0x40), (0x200c, 0x200f)],
 'Hebr': [(0x590, 0x5ff), (0xfb1d, 0xfb4f), (0x20, 0x40)],
 'Deva': [(0x900, 0x97f), (0x200c, 0x200d), (0x20, 0x30)],
 'Beng': [(0x980, 0x9ff), (0x200c, 0x200d)],
 'Guru': [(0xa00, 0xa7f), (0x200c, 0x200d)],
 'Gujr': [(0xa80, 0xaff), (0x200c, 0x200d)],
 'Orya': [(0xb00, 0xb7f), (0x200c, 0x200d)],
 'Taml': [(0xb80, 0xbff), (0x200c, 0x200d)],
 'Telu': [(0xc00, 0xc7f)], 'Knda': [(0xc80, 0xcff)],
 'Mlym': [(0xd00, 0xd7f), (0x200c, 0x200d)],
 'Sinh': [(0xd80, 0xdff), (0x200c, 0x200d)],
 'Thai': [(0xe00, 0xe7f), (0x20, 0x30)],
 'Laoo': [(0xe80, 0xeff)],
 'Tibt': [(0xf00, 0xfff)],
 'Mymr': [(0x1000, 0x109f)],
 'Khmr': [(0x1780, 0x17ff)],
 'Hang': [(0x1100, 0x11ff), (0xac00, 0xd7a3), (0xa960, 0xa97f), (0xd7b0, 0xd7ff), (0x302e, 0x302f)],
 'Grek': [(0x370, 0x3ff), (0x1f00, 0x1fff), (0x300, 0x345)],
 'Cyrl': [(0x400, 0x52f), (0x300, 0x36f), (0x483, 0x489)],
 'Hani': [(0x4e00, 0x9fff), (0x3000, 0x30ff), (0xff00, 0xffef), (0xfe00, 0xfe0f)],
 'Syrc': [(0x700, 0x74f)], 'Thaa': [(0x780, 0x7bf)], 'Nkoo': [(0x7c0, 0x7ff)],
 'Mong': [(0x1800, 0x18af), (0x180b, 0x180e)],
 'Zsye': [(0x1f300, 0x1f6ff), (0x1f900, 0x1faff), (0x200d, 0x200d), (0xfe0e, 0xfe0f), (0x1f3fb, 0x1f3ff), (0x1f1e6, 0x1f1ff), (0x23, 0x39), (0x20e3, 0x20e3), (0xe0020, 0xe007f)],
 'Ethi': [(0x1200, 0x137f)], 'Geor': [(0x10a0, 0x10ff)], 'Armn': [(0x530, 0x58f), (0xfb13, 0xfb17)],
 'Tfng': [(0x2d30, 0x2d7f)], 'Cher': [(0x13a0, 0x13ff)], 'Bugi': [(0x1a00, 0x1a1f)], 'Tglg': [(0x1700, 0x171f)],
 'Phag': [(0xa840, 0xa87f)], 'Copt': [(0x2c80, 0x2cff)], 'Goth': [(0x10330, 0x1034f)],
}
feats_pool = ['liga', 'kern', 'calt', 'smcp', 'onum', 'tnum', 'frac', 'ss01', 'ss02', 'cv01', 'zero', 'case', 'dlig', 'sups', 'subs', 'salt', 'aalt', 'locl', 'ccmp', 'mark', 'mkmk', 'rlig', 'clig', 'numr', 'dnom', 'ordn', 'c2sc', 'swsh', 'hist', 'vert', 'init', 'medi', 'fina', 'isol', 'curs', 'dist', 'abvm', 'blwm', 'cpsp', 'pnum', 'lnum', 'sinf', 'tf01', 'ss03', 'cv05', 'cv11']
langs = ['', '', '', 'tr', 'sr', 'ro', 'nl', 'ur', 'fa', 'sd', 'hi', 'mr', 'ne', 'ja', 'zh-Hans', 'zh-Hant', 'ko', 'vi', 'ca', 'pl', 'de', 'el', 'bg', 'mk', 'az', 'crh', 'lt', 'ar', 'he', 'th', 'ks', 'sa', 'ta', 'bn', 'as', 'ml']
for fp in fonts:
    try:
        blob = hb.Blob.from_file_path(fp)
        nf = hb.Face(blob).count if hasattr(hb.Face(blob), 'count') else 1
        face = hb.Face(blob, 0)
        tt = TTFont(fp, fontNumber=0, lazy=True)
        cmap = sorted(tt.getBestCmap().keys())
    except Exception as e:
        print('skip', fp, e, file=sys.stderr); continue
    cset = set(cmap)
    font = hb.Font(face)
    upem = face.upem
    # which scripts does the font cover
    scripts = []
    for sc, rs in ranges.items():
        cover = [c for (a, b) in rs for c in range(a, b + 1) if c in cset]
        if len(cover) >= 8: scripts.append((sc, cover, [c for (a, b) in rs for c in range(a, b + 1)]))
    if not scripts: continue
    for it in range(N):
        sc, cover, allr = rnd.choice(scripts)
        n = rnd.choice([1, 2, 3, 4, 5, 6, 8, 12, 20])
        text = []
        mode = rnd.random()
        for _ in range(n):
            r = rnd.random()
            if r < .80: text.append(rnd.choice(cover))
            elif r < .9: text.append(rnd.choice(allr))
            elif r < .93: text.append(rnd.choice([0x200c, 0x200d, 0x25cc, 0x20, 0xa0, 0x2d, 0xad, 0x34f, 0xfe0f, 0x2044, 0x30, 0x31, 0x2009, 0x200b, 0x202f]))
            elif r < .97:
                sc2, cover2, _ = rnd.choice(scripts); text.append(rnd.choice(cover2))
            else: text.append(rnd.choice(cmap))
        if mode < .15 and len(cover) > 3:  # repeated small alphabet for ligatures/contexts
            alpha = rnd.sample(cover, min(len(cover), 4)); text = [rnd.choice(alpha) for _ in range(n)]
        if mode > .9 and sc == 'Latn':
            text = [ord(c) for c in rnd.choice(['office', 'fluffy', 'AVATAR', 'Type 1/2', '-> => != === <!--', 'Ta To Wa', 'x 3/4 y', 'ffi fl fj', 'i̇j́', 'é ñ', '0O 1l', 'WWW.', '12:30', 'a-b', '(H)', 'Żółć'])]
        opts = {}
        d = s_ = l = ''
        if rnd.random() >= .5:
            d = rnd.choice(['', '', 'ltr', 'rtl', 'ttb', 'btt'])
            s_ = rnd.choice(['', sc, sc, sc, 'Latn'])
            l = rnd.choice(langs)
            if s_: opts['script'] = s_
            if l: opts['lang'] = l
            if d: opts['dir'] = d
        cl = rnd.choice([0, 0, 0, 1, 2, 3]); opts['cl'] = cl
        fl = rnd.choice([0, 0, 0, 1, 2, 3]); opts['flags'] = fl
        feats = {}
        if rnd.random() < .4:
            for _ in range(rnd.randint(1, 4)):
                feats[rnd.choice(feats_pool)] = rnd.choice([0, 1, 1, 1, 2, 3])
        cases.append({'font': fp, 'text': text, 'opts': opts, 'feats': feats})
        tsv.append('\t'.join([fp, ' '.join(map(str, text)), s_, l, d, str(cl), str(fl), ','.join(f'{k}={v}' for k, v in feats.items())]))

import subprocess
r = subprocess.run(['/root/work/fmt/hb/drv'], input='\n'.join(tsv) + '\n', capture_output=True, text=True, check=True).stdout.split('\n')
for c, g in zip(cases, r):
    c['g'] = [[int(x) for x in t.split(',')] for t in g.split(' ')] if g else []
    out.write(json.dumps(c) + '\n')
