# Extracts test_valid_value / test_invalid_value calls with literal
# arguments from WPT's css/*/parsing tests into wpt-parsing.json.gz.
# Usage: python3 wpt.py /path/to/wpt
import glob, gzip, json, re, sys
lit = r'''("(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*')'''
call = re.compile(r'test_(valid|invalid)_value\(\s*' + lit + r'\s*,\s*' + lit)
def unq(s):
    q = s[0]
    body = s[1:-1]
    if q == "'":
        body = body.replace('\\\'', "'").replace('"', '\\"')
    return json.loads('"' + body + '"')
out = []
seen = set()
for f in sorted(glob.glob(sys.argv[1] + "/css/*/parsing/*.html")):
    src = open(f, encoding="utf-8", errors="replace").read()
    for m in call.finditer(src):
        try:
            prop, val = unq(m.group(2)), unq(m.group(3))
        except Exception:
            continue
        key = (m.group(1), prop, val)
        if key in seen:
            continue
        seen.add(key)
        out.append({"ok": m.group(1) == "valid", "p": prop, "v": val, "f": f.split("/css/", 1)[1]})
with gzip.open("wpt-parsing.json.gz", "wt", encoding="utf-8") as z:
    json.dump(out, z, ensure_ascii=False, indent=0)
print(len(out))
