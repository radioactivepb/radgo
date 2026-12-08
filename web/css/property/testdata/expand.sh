#!/bin/bash
# Regenerates chrome-expand.json.gz (shorthand expansions in Chrome) for
# TestExpandChrome. The cases are WPT's valid values for shorthands
# (from wpt-parsing.json.gz) plus extra.txt ("property: value" lines).
set -euo pipefail
cd "$(dirname "$0")"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cp expand.html "$work/"
python3 - > "$work/cases.js" <<'PY'
import gzip, json
shorthands = set(json.load(open("longhands.json")))
cases = [[c["p"], c["v"]] for c in json.load(gzip.open("wpt-parsing.json.gz", "rt")) if c["ok"] and c["p"] in shorthands]
for line in open("extra.txt"):
    if ":" in line:
        p, v = line.split(":", 1)
        cases.append([p.strip(), v.strip()])
print("window.CASES = %s;" % json.dumps(cases))
PY
google-chrome --headless --no-sandbox --disable-gpu --dump-dom "file://$work/expand.html" 2>/dev/null |
	python3 -c 'import html, json, re, sys
m = re.search(r"<pre id=\"out\">(.*)</pre>", sys.stdin.read(), re.S)
json.dump(json.loads(html.unescape(m.group(1))), sys.stdout, indent=0, ensure_ascii=False)' |
	gzip -9n > chrome-expand.json.gz
