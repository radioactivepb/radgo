import lzma, glob, sys
bad = 0
for f in sorted(glob.glob('/root/fable/tmp/cmp/*.xz') + glob.glob('/root/fable/tmp/cmp/*.lzma')):
    raw = open(f.rsplit('.',1)[0] + '.raw','rb').read()
    try:
        if f.endswith('.xz'):
            got = lzma.decompress(open(f,'rb').read(), format=lzma.FORMAT_XZ)
        else:
            got = lzma.decompress(open(f,'rb').read(), format=lzma.FORMAT_ALONE)
        if got != raw:
            print('MISMATCH', f); bad += 1
    except Exception as e:
        print('ERROR', f, e); bad += 1
print('python done, bad =', bad)
