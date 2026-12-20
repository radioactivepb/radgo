#!/bin/bash
# Regenerates chrome.json.gz, the expected results for TestChrome, with
# headless Chrome. WPT_SELECTORS points at WPT's
# dom/nodes/selectors.js (its valid and invalid selectors are added to
# the wpt-content.html run).
set -euo pipefail
cd "$(dirname "$0")"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
python3 - "$work" "${WPT_SELECTORS:-}" <<'PY'
import json, re, subprocess, sys
work, wpt = sys.argv[1], sys.argv[2]
extras = [l for l in open("extras.txt").read().split("\n") if l]
sels = {"wpt-content.html": [], "extras.html": extras, "quirks.html": extras}
sels["wpt-content.html"] += extras
res = {}
for fx, ss in sels.items():
    page = open(fx).read()
    inj = '<script class="oracle">window.SELS=%s</script>' % json.dumps(ss).replace("</", "<\\/")
    if wpt and fx == "wpt-content.html":
        inj += '<script class="oracle" src="file://%s"></script>' % wpt
        inj += '<script class="oracle">SELS = [...new Set([...invalidSelectors, ...validSelectors].map(x => x.selector).concat(SELS))]</script>'
    inj += '<script class="oracle" src="file://%s/oracle.js"></script>' % __import__("os").getcwd()
    page = page.replace("</body>", inj + "</body>")
    path = work + "/" + fx
    open(path, "w").write(page)
    out = subprocess.run(["google-chrome", "--headless", "--no-sandbox", "--disable-gpu",
        "--allow-file-access-from-files", "--dump-dom", "file://" + path + "#target"],
        capture_output=True, text=True, timeout=120).stdout
    m = re.search(r'<pre id="out">(.*)</pre>', out, re.S)
    import html
    res[fx] = json.loads(html.unescape(m.group(1)))
json.dump(res, open(work + "/chrome.json", "w"), indent=0, ensure_ascii=False)
PY
gzip -9n < "$work/chrome.json" > chrome.json.gz
