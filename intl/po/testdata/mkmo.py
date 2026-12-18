# Independent MO packer (layout from the GNU gettext manual, "The Format of GNU MO Files").
import struct, sys
def hashpjw(s):
    h = 0
    for c in s:
        h = (h << 4) + c
        g = h & 0xf0000000
        if g:
            h ^= g >> 24
            h ^= g
    return h & 0xffffffff
def pack(msgs, endian, withhash):
    keys = sorted(msgs)
    n = len(keys)
    hsize = 0
    if withhash:
        hsize = 7 if n < 5 else n*2+1  # odd size; prime enough for the test
        hsize = 11
    otab = 28; ttab = otab + n*8; htab = ttab + n*8; sdata = htab + hsize*4
    ostr = b''; tstr = b''
    oents = []; tents = []
    for k in keys:
        oents.append((len(k), sdata + len(ostr))); ostr += k + b'\0'
    base = sdata + len(ostr)
    for k in keys:
        v = msgs[k]; tents.append((len(v), base + len(tstr))); tstr += v + b'\0'
    table = [0]*hsize
    for i, k in enumerate(keys):
        if not hsize: break
        hv = hashpjw(k.split(b'\0')[0]); idx = hv % hsize; inc = 1 + (hv % (hsize - 2))
        while table[idx]: idx = (idx + inc) % hsize
        table[idx] = i + 1
    e = '<' if endian == 'le' else '>'
    out = struct.pack(e+'7I', 0x950412de, 0, n, otab, ttab, hsize, htab)
    for l, o in oents: out += struct.pack(e+'2I', l, o)
    for l, o in tents: out += struct.pack(e+'2I', l, o)
    for h in table: out += struct.pack(e+'I', h)
    return out + ostr + tstr
msgs = {
 b'': b'Project-Id-Version: test\nContent-Type: text/plain; charset=UTF-8\nLanguage: ru\nPlural-Forms: nplurals=3; plural=(n%10==1 && n%100!=11 ? 0 : n%10>=2 && n%10<=4 && (n%100<10 || n%100>=20) ? 1 : 2);\n',
 b'Open': '\u041e\u0442\u043a\u0440\u044b\u0442\u044c'.encode(),
 b'menu\x04File': '\u0424\u0430\u0439\u043b'.encode(),
 b'{count} file\x00{count} files': '{count} \u0444\u0430\u0439\u043b\x00{count} \u0444\u0430\u0439\u043b\u0430\x00{count} \u0444\u0430\u0439\u043b\u043e\u0432'.encode(),
}
open(sys.argv[1]+'/ru_le_hash.mo','wb').write(pack(msgs,'le',True))
open(sys.argv[1]+'/ru_be.mo','wb').write(pack(msgs,'be',False))
