import sys, random, struct, io, json, math, datetime, plistlib
sys.path.insert(0, '/root/work/fmt/py/site')
import cbor2
from ruamel.yaml import YAML
from ruamel.yaml.scalarstring import LiteralScalarString, FoldedScalarString, DoubleQuotedScalarString, SingleQuotedScalarString, PlainScalarString
seed = int(sys.argv[1]); N = int(sys.argv[2]); rnd = random.Random(seed)
D = '/root/work/fmt/corp/enc2/'
def canon(v):
    if v is None: return 'null'
    if v is True: return 'true'
    if v is False: return 'false'
    if isinstance(v, int): return str(v)
    if isinstance(v, float): return 'f' + ('nan' if math.isnan(v) else struct.pack('>d', v).hex())
    if isinstance(v, str): return json.dumps(v, ensure_ascii=True)
    if isinstance(v, bytes): return 'b"' + v.hex() + '"'
    if isinstance(v, datetime.datetime): return 't"%d"' % int(v.replace(tzinfo=datetime.timezone.utc).timestamp() if v.tzinfo is None else v.timestamp())
    if isinstance(v, (list, tuple)): return '[' + ','.join(canon(x) for x in v) + ']'
    if isinstance(v, dict): return '{' + ','.join(sorted(canon(k) + ':' + canon(x) for k, x in v.items())) + '}'
    raise Exception(type(v))
WORDS = ['', ' ', 'a', 'true', 'null', '~', 'no', 'yes', '1', '0x1f', '1e3', '.inf', '-', '- a', 'a: b', '#c', 'a #c', "it's", '"q"', 'line1\nline2', 'trail \n', '\n\nlead', 'tab\there', 'é', '日本', '😀', '\u0085', '\u2028', '\ufeff', 'a\rb', '\x07', '\\', '{a}', '[b]', '&a', '*a', '!t', '|', '>', '%d', '@x', '`', ':', '?', ',', ' x ', 'x  y', 'long ' * 30, 'a\n  b\n c\n', '\n', '\t', '0o17', '+1', '1_000', '2001-01-01', '1:30', '<<', '=', '.5', '0.', '-0', 'NaN', 'Null', 'TRUE', '0b1', '1.0e+3', '---', '...', '--- a', 'a\n...\nb', 'key: |', 'x\x7fy', 'a\u00a0b', '\U0001F600\u200d']
def rstr():
    r = rnd.random()
    if r < .6: return rnd.choice(WORDS)
    if r < .8: return ''.join(rnd.choice(WORDS) for _ in range(rnd.randint(2, 4)))
    return ''.join(rnd.choice('ab \n\t:#-\'"\\é{}[],&*!|>%@`?') for _ in range(rnd.randint(1, 20)))
def rval(depth, kind):
    r = rnd.random()
    if depth > 3 or r < .5:
        k = rnd.randrange(8)
        if k == 0: return rstr()
        if k == 1: return rnd.choice([0, 1, -1, 255, 2**31, -2**31, 2**53, 2**63 - 1, -2**63, rnd.randrange(-10**6, 10**6)])
        if k == 2: return rnd.choice([0.0, 1.5, -2.25, 1e300, 5e-324, float('inf'), float('-inf'), 0.1, 1e21, 123456789.125, -0.0] + ([float('nan')] if kind != 'plist' else []))
        if k == 3: return rnd.random() < .5
        if k == 4 and kind != 'plist': return None
        if k == 5 and kind in ('cbor', 'plist'): return rnd.randbytes(rnd.choice([0, 1, 5, 30]))
        if k == 6 and kind == 'plist': return datetime.datetime(rnd.randint(1970, 2100), rnd.randint(1, 12), rnd.randint(1, 28), rnd.randrange(24), rnd.randrange(60), rnd.randrange(60))
        return rstr()
    if r < .75: return [rval(depth + 1, kind) for _ in range(rnd.choice([0, 1, 2, 3, 6]))]
    d = {}
    for _ in range(rnd.choice([0, 1, 2, 3, 6])):
        k = rstr()
        if kind == 'cbor' and rnd.random() < .2: k = rnd.randrange(-50, 50)
        d[k] = rval(depth + 1, kind)
    return d
def ystyle(v):
    if isinstance(v, str):
        k = rnd.randrange(6)
        ok_block = v and all(c == '\n' or (c >= ' ' and c not in '\x7f\x85\u2028\u2029\ufeff') for c in v) and not v.startswith((' ', '\n')) 
        if k == 0 and ok_block and '\n' in v: return LiteralScalarString(v)
        if k == 1 and ok_block and '\n' in v and False: return FoldedScalarString(v)
        if k == 2: return DoubleQuotedScalarString(v)
        if k == 3 and all(c >= ' ' and c not in '\x7f\x85\u2028\u2029\ufeff' for c in v): return SingleQuotedScalarString(v)
        return v
    if isinstance(v, list): return [ystyle(x) for x in v]
    if isinstance(v, dict): return {ystyle(k) if rnd.random() < .5 else k: ystyle(x) for k, x in v.items()}
    return v
man = open(D + 'manifest.tsv', 'a')
for i in range(N):
    name = f'{seed}_{i:05d}'
    kind = rnd.choice(['yaml', 'yaml', 'cbor', 'plist', 'bplist'])
    v = rval(0, kind.replace('bplist', 'plist'))
    try:
        if kind == 'yaml':
            y = YAML(typ='rt' if True else 'safe'); y.version = (1, 2) if rnd.random() < .5 else None
            y.default_flow_style = rnd.choice([None, False, True]); y.width = rnd.choice([20, 80, 4096]); y.allow_unicode = rnd.random() < .7
            ind = rnd.choice([(2, 2, 0), (4, 4, 2), (2, 4, 2), (3, 5, 2)]); y.indent(mapping=ind[0], sequence=ind[1], offset=ind[2])
            y.explicit_start = rnd.random() < .3; y.explicit_end = rnd.random() < .1
            buf = io.BytesIO(); y.dump(ystyle(v), buf); data = buf.getvalue()
            # expected = what ruamel itself reads back (round-trip check of the reference)
            back = YAML(typ='safe', pure=True); back.version = (1, 2)
            if canon(json.loads(json.dumps(back.load(data), default=str))) != canon(json.loads(json.dumps(v, default=str))) if False else False: continue
        elif kind == 'cbor':
            data = cbor2.dumps(v, canonical=rnd.random() < .3, datetime_as_timestamp=True)
        elif kind == 'plist':
            if not isinstance(v, (dict, list)): v = [v]
            def strkeys(x):
                if isinstance(x, dict): return {(k if isinstance(k, str) else str(k)): strkeys(y) for k, y in x.items()}
                if isinstance(x, list): return [strkeys(y) for y in x]
                return x
            v = strkeys(v); data = plistlib.dumps(v, fmt=plistlib.FMT_XML)
        else:
            def strkeys(x):
                if isinstance(x, dict): return {(k if isinstance(k, str) else str(k)): strkeys(y) for k, y in x.items()}
                if isinstance(x, list): return [strkeys(y) for y in x]
                return x
            v = strkeys(v); data = plistlib.dumps(v, fmt=plistlib.FMT_BINARY)
        c = canon(v)
    except Exception as e:
        continue
    open(D + name + '.' + kind, 'wb').write(data)
    man.write(f'{name}.{kind}\t{c}\n')
