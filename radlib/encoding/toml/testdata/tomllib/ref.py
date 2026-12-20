# Parses every file in a directory with Python tomllib (TOML 1.0) and writes tagged JSON lines:
# python3 -I ref.py IN_DIR OUT.jsonl
import os, sys, json, tomllib, datetime, math
def tag(v):
    if isinstance(v, dict): return {k: tag(x) for k, x in v.items()}
    if isinstance(v, list): return [tag(x) for x in v]
    if isinstance(v, bool): return {"type": "bool", "value": str(v).lower()}
    if isinstance(v, int): return {"type": "integer", "value": str(v)}
    if isinstance(v, float):
        s = 'nan' if math.isnan(v) else ('inf' if v == math.inf else ('-inf' if v == -math.inf else repr(v)))
        return {"type": "float", "value": s}
    if isinstance(v, str): return {"type": "string", "value": v}
    if isinstance(v, datetime.datetime):
        if v.tzinfo is None: return {"type": "datetime-local", "value": v.isoformat()}
        return {"type": "datetime", "value": v.isoformat().replace('+00:00', 'Z')}
    if isinstance(v, datetime.date): return {"type": "date-local", "value": v.isoformat()}
    if isinstance(v, datetime.time): return {"type": "time-local", "value": v.isoformat()}
    raise TypeError(type(v))
d = sys.argv[1]
with open(sys.argv[2], 'w') as o:
    for f in sorted(os.listdir(d)):
        b = open(os.path.join(d, f), 'rb').read()
        r = {"f": f}
        try:
            r["v"] = tag(tomllib.loads(b.decode('utf-8')))
            r["ok"] = True
        except (tomllib.TOMLDecodeError, UnicodeDecodeError, ValueError) as e:
            r["ok"] = False; r["err"] = str(e)[:80]
        o.write(json.dumps(r) + "\n")
