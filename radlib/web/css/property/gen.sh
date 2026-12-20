#!/bin/bash
# Regenerates data.go from W3C webref (property and type definitions)
# and headless Chrome (shorthand longhands). WEBREF points at a webref
# checkout's ed/css directory:
#   git clone --depth 1 --filter=blob:none --sparse https://github.com/w3c/webref
#   (cd webref && git sparse-checkout set ed/css)
set -euo pipefail
cd "$(dirname "$0")"
: "${WEBREF:?set WEBREF to webref/ed/css}"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cp testdata/longhands.html "$work/"
python3 - "$WEBREF" > "$work/names.js" <<'PY'
import glob, json, sys
names = set()
for f in glob.glob(sys.argv[1] + "/*.json"):
    for p in json.load(open(f)).get("properties", []):
        names.add(p["name"])
print("window.NAMES = %s;" % json.dumps(sorted(names)))
PY
google-chrome --headless --no-sandbox --disable-gpu --dump-dom "file://$work/longhands.html" 2>/dev/null |
	python3 -c 'import html, re, sys
print(html.unescape(re.search(r"<pre id=\"out\">(.*)</pre>", sys.stdin.read(), re.S).group(1)))' > "$work/longhands.json"
cp "$work/longhands.json" testdata/longhands.json
go run gen.go "$WEBREF" testdata/longhands.json > data.go.tmp
gofmt -w data.go.tmp
mv data.go.tmp data.go
