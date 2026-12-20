#!/bin/bash
# Regenerates chrome.json.gz, the expected matchMedia() results for
# TestChrome, with headless Chrome. The queries are in queries.json.
set -euo pipefail
cd "$(dirname "$0")"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cp oracle.html "$work/"
{ printf 'window.QS = '; cat queries.json; printf ';\n'; } > "$work/queries.js"
google-chrome --headless --no-sandbox --disable-gpu --dump-dom "file://$work/oracle.html" 2>/dev/null |
	python3 -c 'import html, json, re, sys
m = re.search(r"<pre id=\"out\">(.*)</pre>", sys.stdin.read(), re.S)
json.dump(json.loads(html.unescape(m.group(1))), sys.stdout, indent=0, ensure_ascii=False)' |
	gzip -9n > chrome.json.gz
