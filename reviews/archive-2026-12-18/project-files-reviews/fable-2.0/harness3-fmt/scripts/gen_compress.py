import sys, os, random, hashlib, struct, subprocess, io
sys.path.insert(0, '/root/work/fmt/py/site')
import brotli, zstandard, lz4.frame, lz4.block, cramjam, inflate64, pyppmd, lzma, bz2, bcj
out = '/root/work/fmt/corp/c'
os.makedirs(out + '/orig', exist_ok=True)
rnd = random.Random(int(sys.argv[1]) if len(sys.argv) > 1 else 1)
man = open(out + '/manifest.tsv', 'a')
exe = open('/usr/bin/python3', 'rb').read()
words = [bytes(rnd.choices(b'abcdefghijklmnopqrstuvwxyz', k=rnd.randint(1, 9))) for _ in range(300)]
def mk(kind, n):
    if kind == 0: return rnd.randbytes(n)
    if kind == 1: return bytes(n)
    if kind == 2:
        b = bytearray()
        while len(b) < n: b += rnd.choice(words) + rnd.choice([b' ', b' ', b'\n', b', '])
        return bytes(b[:n])
    if kind == 3:
        o = rnd.randrange(0, max(1, len(exe) - n)); return exe[o:o + n]
    if kind == 4:  # long distance repeats
        blk = rnd.randbytes(rnd.choice([1, 3, 100, 5000, 70000])); b = bytearray()
        while len(b) < n:
            b += blk; 
            if rnd.random() < .3: b += rnd.randbytes(rnd.randint(1, 2000))
            if rnd.random() < .1: b += bytes(rnd.randint(1, 300000))
        return bytes(b[:n])
    if kind == 5:  # mix
        b = bytearray()
        while len(b) < n: b += mk(rnd.randrange(5), rnd.randint(1, max(1, n // 3)))
        return bytes(b[:n])
    if kind == 6: # low entropy bytes
        k = rnd.randint(1, 6); return bytes(rnd.choices(range(k), k=n))
    if kind == 7: # runs
        b = bytearray()
        while len(b) < n: b += bytes([rnd.randrange(256)]) * rnd.choice([1, 2, 3, 4, 5, 17, 255, 256, 257, 300, 65535, 65536, 70000])
        return bytes(b[:n])
def size():
    r = rnd.random()
    if r < .08: return rnd.choice([0, 1, 2, 3, 4, 5, 7, 8, 15, 16, 17])
    if r < .4: return rnd.randint(18, 5000)
    if r < .6: return rnd.choice([65535, 65536, 65537, 131071, 131072, 131073, 32768, 32767, 262144, 1 << 20, (1 << 20) + 1, 4 << 20]) + rnd.choice([0, 0, -1, 1, 13])
    if r < .9: return rnd.randint(5000, 400000)
    return rnd.randint(400000, 6000000)
cnt = [0]
def emit(codec, data, comp, params=''):
    h = hashlib.sha1(data).hexdigest()
    p = f'{out}/orig/{h}'
    if not os.path.exists(p): open(p, 'wb').write(data)
    cnt[0] += 1
    name = f'{sys.argv[1]}_{cnt[0]:05d}.{codec}'
    open(f'{out}/{name}', 'wb').write(comp)
    man.write(f'{codec}\t{name}\t{h}\t{params}\n')
def xzcli(data, args):
    return subprocess.run(['xz', '-c', '-T1'] + args, input=data, stdout=subprocess.PIPE, check=True).stdout
N = int(sys.argv[2]) if len(sys.argv) > 2 else 100
for it in range(N):
    d = mk(rnd.randrange(8), size())
    which = rnd.randrange(12)
    try:
        if which == 0:
            q = rnd.randint(0, 11); lg = rnd.randint(10, 24); mode = rnd.choice([brotli.MODE_GENERIC, brotli.MODE_TEXT, brotli.MODE_FONT])
            if rnd.random() < .3:
                c = brotli.Compressor(quality=q, lgwin=lg, mode=mode); o = b''; i = 0
                while i < len(d):
                    k = rnd.randint(1, max(1, len(d) // 3)); o += c.process(d[i:i + k]); i += k
                    if rnd.random() < .5: o += c.flush()
                o += c.finish(); emit('br', d, o, f'q{q} lg{lg} flush')
            else:
                emit('br', d, brotli.compress(d, quality=q, lgwin=lg, mode=mode), f'q{q} lg{lg}')
        elif which == 1:
            lvl = rnd.choice(list(range(-7, 23)))
            kw = dict(write_checksum=rnd.random() < .5, write_content_size=rnd.random() < .5)
            dd = None; dictid = ''
            r = rnd.random()
            if r < .15 and len(d) > 100:
                dd = zstandard.ZstdCompressionDict(d[:rnd.randint(8, min(len(d), 100000))] if rnd.random() < .5 else mk(2, 5000), dict_type=zstandard.DICT_TYPE_RAWCONTENT)
                h = hashlib.sha1(dd.as_bytes()).hexdigest(); open(f'{out}/orig/{h}', 'wb').write(dd.as_bytes()); dictid = 'rawdict=' + h
            if rnd.random() < .4:
                p = dict(compression_level=lvl)
                if rnd.random() < .5: p['window_log'] = rnd.randint(10, 27)
                if rnd.random() < .3: p['enable_ldm'] = 1
                if rnd.random() < .3: p['min_match'] = rnd.randint(3, 7)
                if rnd.random() < .3: p['strategy'] = rnd.randint(1, 9)
                if rnd.random() < .2: p['target_length'] = rnd.randint(4, 999)
                p['write_checksum'] = kw['write_checksum']; p['write_content_size'] = kw['write_content_size']
                cc = zstandard.ZstdCompressor(compression_params=zstandard.ZstdCompressionParameters(**p), dict_data=dd)
            else:
                cc = zstandard.ZstdCompressor(level=lvl, dict_data=dd, **kw)
            mode = rnd.randrange(4)
            if mode == 0: o = cc.compress(d)
            elif mode == 1:
                co = cc.compressobj(); o = b''; i = 0
                while i < len(d):
                    k = rnd.randint(1, max(1, len(d) // 2)); o += co.compress(d[i:i + k]); i += k
                    if rnd.random() < .5: o += co.flush(rnd.choice([zstandard.COMPRESSOBJ_FLUSH_BLOCK]))
                o += co.flush()
            elif mode == 2:  # multi frame + skippable
                o = b''; i = 0
                while True:
                    k = rnd.randint(0, max(1, len(d) // 2)); o += cc.compress(d[i:i + k]); i += k
                    if rnd.random() < .4:
                        sk = rnd.randbytes(rnd.choice([0, 1, 100])); o += struct.pack('<II', 0x184D2A50 + rnd.randrange(16), len(sk)) + sk
                    if i >= len(d): break
            else:
                o = cc.compress(d)
            emit('zst', d, o, f'l{lvl} m{mode} {dictid}')
        elif which == 2:
            mode = rnd.randrange(3)
            def one(x):
                return lz4.frame.compress(x, block_size=rnd.choice([0, 4, 5, 6, 7]), block_linked=rnd.random() < .5, content_checksum=rnd.random() < .5, block_checksum=rnd.random() < .5, store_size=rnd.random() < .5, compression_level=rnd.choice([0, 1, 3, 9, 12, 16, -5]))
            if mode == 0: o = one(d)
            elif mode == 1:
                o = b''; i = 0
                while True:
                    k = rnd.randint(0, max(1, len(d) // 2)); o += one(d[i:i + k]); i += k
                    if rnd.random() < .4:
                        sk = rnd.randbytes(rnd.choice([0, 1, 100])); o += struct.pack('<II', 0x184D2A50 + rnd.randrange(16), len(sk)) + sk
                    if i >= len(d): break
            else:
                c = lz4.frame.LZ4FrameCompressor(block_size=rnd.choice([4, 5]), block_linked=rnd.random() < .7, auto_flush=rnd.random() < .5)
                o = c.begin(); i = 0
                while i < len(d):
                    k = rnd.randint(1, max(1, len(d) // 3)); o += c.compress(d[i:i + k]); i += k
                o += c.flush()
            emit('lz4', d, o, f'm{mode}')
        elif which == 3:
            if rnd.random() < .5: emit('sz', d, bytes(cramjam.snappy.compress(d)))
            else: emit('snraw', d, bytes(cramjam.snappy.compress_raw(d)))
            if len(d) < 2000000: emit('lz4blk', d, lz4.block.compress(d, store_size=False, mode=rnd.choice(['default', 'fast', 'high_compression'])))
        elif which == 4:
            chk = rnd.choice([lzma.CHECK_NONE, lzma.CHECK_CRC32, lzma.CHECK_CRC64, lzma.CHECK_SHA256])
            lc = rnd.randint(0, 4); lp = rnd.randint(0, 4 - lc); pb = rnd.randint(0, 4)
            f2 = {'id': lzma.FILTER_LZMA2, 'preset': rnd.randint(0, 9) | (lzma.PRESET_EXTREME if rnd.random() < .2 else 0), 'lc': lc, 'lp': lp, 'pb': pb, 'dict_size': rnd.choice([4096, 65536, 1 << 20, 3 << 20, 1 << 23, 12345 + 4096])}
            fl = []
            for _ in range(rnd.choice([0, 0, 1, 1, 2, 3])):
                r = rnd.randrange(8)
                if r == 0: fl.append({'id': lzma.FILTER_DELTA, 'dist': rnd.randint(1, 256)})
                else:
                    fid = [lzma.FILTER_X86, lzma.FILTER_ARM, lzma.FILTER_ARMTHUMB, lzma.FILTER_POWERPC, lzma.FILTER_SPARC, lzma.FILTER_IA64, lzma.FILTER_X86][r - 1]
                    al = {lzma.FILTER_X86: 1, lzma.FILTER_ARM: 4, lzma.FILTER_ARMTHUMB: 2, lzma.FILTER_POWERPC: 4, lzma.FILTER_SPARC: 4, lzma.FILTER_IA64: 16}[fid]
                    f = {'id': fid}
                    if rnd.random() < .4: f['start_offset'] = rnd.randrange(0, 1 << 20) * al
                    fl.append(f)
            fl.append(f2)
            mode = rnd.randrange(4)
            if mode == 0: o = lzma.compress(d, format=lzma.FORMAT_XZ, check=chk, filters=fl)
            elif mode == 1:
                o = b''; i = 0
                while True:
                    k = rnd.randint(0, max(1, len(d) // 2)); o += lzma.compress(d[i:i + k], format=lzma.FORMAT_XZ, check=chk, filters=fl); i += k
                    o += bytes(4 * rnd.choice([0, 0, 1, 3]))
                    if i >= len(d): break
            elif mode == 2:
                o = xzcli(d, [f'-{rnd.randint(0,9)}', f'--block-size={rnd.choice([1, 100, 4096, 65536, 1 << 20])}', '--check=' + rnd.choice(['none', 'crc32', 'crc64', 'sha256'])]); fl = 'cli-blocks'
            else:
                arch = rnd.choice(['--arm64', '--x86', '--arm', '--armthumb', '--powerpc', '--sparc', '--ia64'])
                try: o = xzcli(d, [arch, '--lzma2=preset=%d' % rnd.randint(0, 6), '--block-list=' + ','.join(str(rnd.randint(1, 200000)) for _ in range(rnd.randint(1, 4)))]); fl = 'cli' + arch
                except Exception as e: continue
            emit('xz', d, o, f'm{mode} {fl}'.replace('\t', ' '))
        elif which == 5:
            lc = rnd.randint(0, 8); lp = rnd.randint(0, 4); pb = rnd.randint(0, 4)
            if lc + lp > 4 and rnd.random() < .7: lc = rnd.randint(0, 4 - lp) if lp <= 4 else 0
            f1 = {'id': lzma.FILTER_LZMA1, 'preset': rnd.randint(0, 9), 'lc': lc, 'lp': lp, 'pb': pb, 'dict_size': rnd.choice([4096, 65536, 1 << 20, 1 << 23, 5000])}
            r = rnd.randrange(3)
            if r == 0: emit('lzma', d, lzma.compress(d, format=lzma.FORMAT_ALONE, filters=[f1]), str(f1))
            elif r == 1:
                emit('lzmaraw', d, lzma.compress(d, format=lzma.FORMAT_RAW, filters=[f1]), f"{lc} {lp} {pb} {f1['dict_size']}")
            else:
                lc = rnd.randint(0, 4); lp = rnd.randint(0, 4 - lc)
                f2 = {'id': lzma.FILTER_LZMA2, 'preset': rnd.randint(0, 9), 'lc': lc, 'lp': lp, 'pb': pb, 'dict_size': rnd.choice([4096, 65536, 1 << 20, 1 << 23])}
                emit('lzma2raw', d, lzma.compress(d, format=lzma.FORMAT_RAW, filters=[f2]), f"{f2['dict_size']}")
        elif which == 6:
            c = inflate64.Deflater(); o = c.deflate(d) + c.flush(); emit('d64', d, o)
        elif which == 7:
            if len(d) > 1500000: d = d[:1500000]
            order = rnd.randint(2, 64); mem = rnd.choice([1 << 11, 1 << 16, 1 << 20, 1 << 24, (1 << 20) + 12345, 3000])
            if rnd.random() < .5:
                e = pyppmd.Ppmd7Encoder(order, mem); o = e.encode(d) + e.flush(); emit('ppmd7', d, o, f'{order} {mem}')
            else:
                order = rnd.randint(2, 16); mem = rnd.choice([1 << 20, 1 << 24, 3 << 20, 255 << 20])
                rs = rnd.choice([0, 1]); e = pyppmd.Ppmd8Encoder(order, mem, restore_method=rs); o = e.encode(d) + e.flush(endmark=False); emit('ppmd8', d, o, f'{order} {mem} {rs}')
        elif which == 8:
            name = rnd.choice(['X86', 'ARM', 'ARMT', 'PPC', 'SPARC', 'IA64'])
            E = {'X86': bcj.BCJEncoder, 'ARM': bcj.ARMEncoder, 'ARMT': bcj.ARMTEncoder, 'PPC': bcj.PPCEncoder, 'SPARC': bcj.SparcEncoder, 'IA64': bcj.IA64Encoder}[name]
            e = E(); o = e.encode(d) + e.flush(); emit('bcj', d, o, name)
        elif which == 9:
            lvl = rnd.randint(1, 9); mode = rnd.randrange(2)
            if mode == 0: o = bz2.compress(d, lvl)
            else:
                o = b''; i = 0
                while True:
                    k = rnd.randint(0, max(1, len(d) // 2)); o += bz2.compress(d[i:i + k], lvl); i += k
                    if i >= len(d): break
            emit('bz2', d, o)
        elif which == 10:
            # zstd with trained dict
            samples = [mk(2, rnd.randint(100, 3000)) for _ in range(200)]
            try: dd = zstandard.train_dictionary(rnd.choice([1000, 8000, 30000]), samples)
            except Exception: continue
            h = hashlib.sha1(dd.as_bytes()).hexdigest(); open(f'{out}/orig/{h}', 'wb').write(dd.as_bytes())
            d = mk(2, size() % 300000)
            cc = zstandard.ZstdCompressor(level=rnd.randint(1, 22), dict_data=dd, write_dict_id=rnd.random() < .8, write_checksum=True)
            emit('zst', d, cc.compress(d), 'dict=' + h)
        else:
            pass
    except Exception as ex:
        print('ERR', which, repr(ex)[:200])
