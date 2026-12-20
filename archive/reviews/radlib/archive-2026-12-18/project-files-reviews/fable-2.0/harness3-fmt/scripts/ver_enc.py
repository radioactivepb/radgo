import sys, os, lzma, bz2
sys.path.insert(0, '/root/work/fmt/py/site')
import brotli, zstandard, lz4.frame, cramjam, pyppmd
D = '/root/work/fmt/corp/enc/'
bad = n = 0
for line in open(D + 'manifest.tsv'):
    codec, name, params, size = line.rstrip('\n').split('\t')
    orig = open(D + name + '.orig', 'rb').read()
    comp = open(D + name + '.' + codec, 'rb').read()
    n += 1
    try:
        if codec == 'br': o = brotli.decompress(comp)
        elif codec == 'zst':
            o = zstandard.ZstdDecompressor(max_window_size=1 << 31).decompressobj().decompress(comp)
        elif codec == 'lz4': o = lz4.frame.decompress(comp)
        elif codec == 'sz': o = bytes(cramjam.snappy.decompress(comp))
        elif codec == 'xz': o = lzma.decompress(comp, lzma.FORMAT_XZ)
        elif codec == 'lzma': o = lzma.decompress(comp, lzma.FORMAT_ALONE)
        elif codec == 'lzma2raw':
            o = lzma.decompress(comp, lzma.FORMAT_RAW, filters=[{'id': lzma.FILTER_LZMA2, 'dict_size': max(4096, int(params))}])
        elif codec == 'lzmaraw':
            lc, lp, pb, ds, eos = params.split()
            d = lzma.LZMADecompressor(lzma.FORMAT_RAW, filters=[{'id': lzma.FILTER_LZMA1, 'lc': int(lc), 'lp': int(lp), 'pb': int(pb), 'dict_size': max(4096, int(ds))}])
            o = d.decompress(comp, max_length=len(orig)) if orig else b''
        elif codec == 'bz2': o = bz2.decompress(comp)
        elif codec == 'ppmd7':
            order, mem = map(int, params.split())
            o = pyppmd.Ppmd7Decoder(order, mem).decode(comp, len(orig)) if orig else b''
        elif codec == 'ppmd8':
            order, mem, rs = map(int, params.split())
            dd = pyppmd.Ppmd8Decoder(order, mem, restore_method=rs)
            o = dd.decode(comp, len(orig)) if orig else b''
            while len(o) < len(orig):
                x = dd.decode(b'', len(orig) - len(o))
                if not x: break
                o += x
        if o != orig:
            bad += 1; print('DIFF', codec, name, params, len(o), len(orig))
    except Exception as e:
        bad += 1; print('ERR', codec, name, params, size, repr(e)[:200])
print(n, 'cases', bad, 'bad')
