import sys, os, random, io, hashlib, zipfile
sys.path.insert(0, '/root/work/fmt/py/site')
import py7zr, pyzipper
seed = int(sys.argv[1]); N = int(sys.argv[2])
rnd = random.Random(seed)
D = '/root/work/fmt/corp/arc/'
exe = open('/usr/bin/python3', 'rb').read()
def blob():
    n = rnd.choice([0, 0, 1, 5, 100, 4096, 70000, 300000, 1200000])
    k = rnd.randrange(5)
    if k == 0: return rnd.randbytes(n)
    if k == 1: return bytes([rnd.randrange(3)]) * n
    if k == 2: o = rnd.randrange(len(exe) - n - 1) if n < len(exe) else 0; return exe[o:o + n]
    if k == 3: return (b'hello world, lorem ipsum %d\n' % rnd.randrange(99)) * (n // 20)
    return bytes(rnd.choices(b'abc \n', k=n))
man = open(D + 'manifest.tsv', 'a')
for i in range(N):
    name = f'{seed}_{i:04d}'
    files = {}
    for j in range(rnd.choice([0, 1, 1, 2, 5, 12, 40])):
        fn = '/'.join(rnd.choice(['a', 'dir', 'ünï', 'x y', 'deep', '日本']) + str(rnd.randrange(50)) for _ in range(rnd.randint(1, 3))) + rnd.choice(['.txt', '.bin', '', '.exe'])
        files[fn] = blob()
    kind = rnd.choice(['7z'] * 3 + ['zip'] * 2)
    pw = rnd.choice([None, None, 'secret', 'pässwörd', ''])
    if pw == '': pw = None
    desc = ''
    try:
        if kind == '7z':
            F = py7zr
            meths = rnd.choice([
                [{'id': F.FILTER_LZMA2, 'preset': rnd.randint(0, 9)}],
                [{'id': F.FILTER_LZMA, 'preset': rnd.randint(0, 6)}],
                [{'id': F.FILTER_BZIP2}], [{'id': F.FILTER_DEFLATE}], [{'id': F.FILTER_COPY}],
                [{'id': F.FILTER_ZSTD, 'level': rnd.randint(1, 15)}],
                [{'id': F.FILTER_PPMD, 'order': rnd.randint(2, 32), 'mem': rnd.choice([16, 20, 24])}],
                [{'id': F.FILTER_BROTLI, 'level': rnd.randint(0, 11)}],
                [{'id': F.FILTER_X86}, {'id': F.FILTER_LZMA2, 'preset': 3}],
                [{'id': F.FILTER_ARM}, {'id': F.FILTER_LZMA2, 'preset': 3}],
                [{'id': F.FILTER_ARMTHUMB}, {'id': F.FILTER_LZMA, 'preset': 3}],
                [{'id': F.FILTER_POWERPC}, {'id': F.FILTER_LZMA2, 'preset': 2}],
                [{'id': F.FILTER_SPARC}, {'id': F.FILTER_LZMA2, 'preset': 2}],
                [{'id': F.FILTER_IA64}, {'id': F.FILTER_LZMA2, 'preset': 2}],
                [{'id': F.FILTER_DELTA, 'dist': rnd.choice([1, 2, 4, 255])} if hasattr(F, 'FILTER_DELTA') else {'id': F.FILTER_X86}, {'id': F.FILTER_LZMA2, 'preset': 2}],
                [{'id': F.FILTER_X86}, {'id': F.FILTER_BZIP2}], [{'id': F.FILTER_X86}, {'id': F.FILTER_DEFLATE}],
                [{'id': F.FILTER_DEFLATE64}] if hasattr(F, 'FILTER_DEFLATE64') else [{'id': F.FILTER_DEFLATE}],
            ])
            if pw: meths = meths + [{'id': F.FILTER_CRYPTO_AES256_SHA256}]
            hdr_enc = bool(pw) and rnd.random() < .5
            with py7zr.SevenZipFile(D + name + '.7z', 'w', filters=meths, password=pw, header_encryption=hdr_enc) as z:
                if rnd.random() < .3: z.set_encoded_header_mode(False)
                for fn, d in files.items(): z.writestr(d, fn)
            desc = f'{meths} hdrenc={hdr_enc}'
        else:
            m = rnd.choice([zipfile.ZIP_STORED, zipfile.ZIP_DEFLATED, zipfile.ZIP_BZIP2, zipfile.ZIP_LZMA])
            if pw:
                with pyzipper.AESZipFile(D + name + '.zip', 'w', compression=m, encryption=pyzipper.WZ_AES) as z:
                    z.setpassword(pw.encode()); z.setencryption(pyzipper.WZ_AES, nbits=rnd.choice([128, 192, 256]))
                    for fn, d in files.items(): z.writestr(fn, d)
            else:
                with zipfile.ZipFile(D + name + '.zip', 'w', compression=m) as z:
                    for fn, d in files.items(): z.writestr(fn, d)
            desc = f'method {m}'
    except Exception as e:
        print('genfail', kind, repr(e)[:200]); continue
    man.write(f'{name}.{kind}\t{pw or ""}\t{desc}\t' + ' '.join(f'{fn.encode().hex()}:{len(d)}:{hashlib.sha1(d).hexdigest()}' for fn, d in files.items()) + '\n')
