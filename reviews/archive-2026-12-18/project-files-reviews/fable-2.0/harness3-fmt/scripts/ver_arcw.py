import sys, os, hashlib, io
sys.path.insert(0, '/root/work/fmt/py/site')
import py7zr, pyzipper, zipfile
D = '/root/work/fmt/corp/arcw/'
n = bad = 0
for line in open(D + 'manifest.tsv'):
    name, pw, desc, ents = line.rstrip('\n').split('\t')
    want = {}
    for e in ents.split():
        fn, ln, h = e.split(':'); want[bytes.fromhex(fn).decode()] = (int(ln), h)
    n += 1
    got = {}
    try:
        if name.endswith('.7z'):
            if 'Filter:4' in desc or 'Filter:9' in desc: n -= 1; continue  # ARM64/RISCV: not in py7zr
            with py7zr.SevenZipFile(D + name, 'r', password=pw or None) as z:
                class F(py7zr.io.WriterFactory if hasattr(py7zr, 'io') else object): pass
                import tempfile
                with tempfile.TemporaryDirectory() as td:
                    z.extractall(td)
                    for fn in want:
                        p = os.path.join(td, fn)
                        d = open(p, 'rb').read() if os.path.exists(p) else None
                        if d is not None: got[fn] = (len(d), hashlib.sha1(d).hexdigest())
        else:
            m = int(desc.split()[1])
            if m in (93, 95, 98): n -= 1; continue
            with pyzipper.AESZipFile(D + name) as z:
                if pw: z.setpassword(pw.encode())
                t = z.testzip()
                if t: raise Exception('testzip ' + t)
                for i in z.infolist():
                    d = z.read(i); got[i.filename] = (len(d), hashlib.sha1(d).hexdigest())
    except Exception as e:
        bad += 1; print('ERR', name, repr(pw), desc[:200], repr(e)[:200]); continue
    if got != want:
        bad += 1; print('DIFF', name, repr(pw), desc[:200], [k for k in want if got.get(k) != want[k]][:3], len(got), len(want))
print(n, 'archives', bad, 'bad')
