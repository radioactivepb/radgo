import sys, os, glob, io, random
sys.path.insert(0, '/root/work/fmt/py/site')
from fontTools.ttLib import TTFont
D = '/root/work/fmt/corp/woff/'
mode = sys.argv[1]
fonts = sorted(set(glob.glob('/usr/share/fonts/**/*.ttf', recursive=True) + glob.glob('/usr/share/fonts/**/*.otf', recursive=True)))
random.Random(3).shuffle(fonts)
fonts = fonts[:int(sys.argv[2])]
if mode == 'gen':
    for i, p in enumerate(fonts):
        try:
            for fl in ('woff', 'woff2'):
                f = TTFont(p, lazy=False); f.flavor = fl
                if fl == 'woff2' and i % 3 == 0 and 'glyf' in f:
                    from fontTools.ttLib.woff2 import WOFF2FlavorData
                    f.flavorData = WOFF2FlavorData(transformedTables=['glyf', 'loca', 'hmtx'] if i % 2 else [])
                f.save(D + f'{i:03d}.{fl}')
        except Exception as e:
            print('genfail', p, repr(e)[:100])
    open(D + 'list.txt', 'w').write('\n'.join(fonts))
else:
    n = bad = 0
    for i, p in enumerate(fonts):
        for fl in ('woff', 'woff2'):
            src = D + f'{i:03d}.{fl}'; out = src + '.sfnt'
            if not os.path.exists(src): continue
            n += 1
            if not os.path.exists(out): bad += 1; print('NOOUT', src, p, open(src + '.err').read()[:200] if os.path.exists(src + '.err') else ''); continue
            try:
                a = TTFont(src, lazy=False); b = TTFont(out, lazy=False)
                ta = set(a.keys()); tb = set(b.keys())
                if ta != tb: bad += 1; print('TABLES', src, sorted(ta ^ tb)); continue
                msgs = []
                for tag in sorted(ta - {'GlyphOrder'}):
                    if tag in ('glyf', 'loca'): continue
                    da = a.getTableData(tag) if tag not in ('head', 'hmtx') or True else None
                    try: da = a.reader[tag] if tag in a.reader.tables else None
                    except Exception: da = None
                    xa = a[tag].compile(a); xb = b[tag].compile(b)
                    if tag == 'head': xa = xa[:8] + xa[12:]; xb = xb[:8] + xb[12:]
                    if xa != xb: msgs.append(tag)
                if 'glyf' in a:
                    for g in a.getGlyphOrder():
                        ga = a['glyf'][g]; gb = b['glyf'][g]
                        if ga != gb: msgs.append('glyf:' + g); break
                if msgs: bad += 1; print('DIFF', src, p, msgs[:8])
            except Exception as e:
                bad += 1; print('ERR', src, p, repr(e)[:200])
    print(n, 'files', bad, 'bad')
