import sys, json, glob, math, struct, os, datetime
mode=sys.argv[1]; d=sys.argv[2]
import yaml, cbor2, tomllib, plistlib
from ruamel.yaml import YAML
def untag(j):
    if j is None or isinstance(j,bool): return j
    if isinstance(j,list): return [untag(x) for x in j]
    if "$i" in j: return int(j["$i"])
    if "$f" in j: return struct.unpack(">d",bytes.fromhex(j["$f"].rjust(16,"0")))[0]
    if "$s" in j: return bytes.fromhex(j["$s"]).decode("utf-8")
    return {bytes.fromhex(k).decode("utf-8"):untag(v) for k,v in j["$m"]}
def eq(a,b):
    if isinstance(a,float) and isinstance(b,float):
        if math.isnan(a) and math.isnan(b): return True
        return a==b and (mode in("toml","plist") or math.copysign(1,a)==math.copysign(1,b))
    if type(a)!=type(b): return False
    if isinstance(a,list): return len(a)==len(b) and all(eq(x,y) for x,y in zip(a,b))
    if isinstance(a,dict): return a.keys()==b.keys() and all(eq(a[k],b[k]) for k in a)
    return a==b
bad=0; n=0
for f in sorted(glob.glob(d+"/*.out")):
    want = untag(json.load(open(f[:-4]+".json")))
    raw=open(f,"rb").read()
    n+=1
    try:
        if mode=="yaml":
            y=YAML(typ="safe",pure=True); y.version=(1,2)
            got=y.load(raw.decode("utf-8"))
        elif mode=="toml": got=tomllib.loads(raw.decode("utf-8"))
        elif mode=="cbor": got=cbor2.loads(raw)
        elif mode=="plist": got=plistlib.loads(raw)
    except Exception as e:
        bad+=1
        if bad<30: print(f, "LOADERR", repr(e)[:200], repr(raw[:200]))
        continue
    if not eq(got,want):
        bad+=1
        if bad<30: print(f,"DIFF\n  want",repr(want)[:300],"\n  got ",repr(got)[:300],"\n  raw ",repr(raw[:300]))
print(mode,n,"files",bad,"bad")
