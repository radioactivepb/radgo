#!/bin/bash
# Regenerates chrome.json.gz, the computed styles TestChrome compares
# against, with headless Chrome: each case of cases.txt becomes a page,
# and getComputedStyle() is read for every element with an id (and its
# ::before and ::after when the case styles them).
set -euo pipefail
cd "$(dirname "$0")"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
python3 - "$work" <<'PY'
import html, json, re, subprocess, sys
from concurrent.futures import ThreadPoolExecutor
work = sys.argv[1]
props = open("props.txt").read().split()
cases = []
for chunk in open("cases.txt").read().split("=== ")[1:]:
    name, body = chunk.split("\n", 1)
    cases.append((name.strip(), body))
script = """<pre id=out></pre><script>
window.onload = () => {
  const props = %s;
  const pes = %s;
  const out = {};
  for (const el of document.querySelectorAll("[id]")) {
    if (el.id === "out") continue;
    for (const pe of pes) {
      const cs = getComputedStyle(el, pe || null);
      const r = {};
      for (const p of props) r[p] = cs.getPropertyValue(p);
      out[el.id + pe] = r;
    }
  }
  document.getElementById("out").textContent = JSON.stringify(out);
};
</script>"""
def run(i):
    name, body = cases[i]
    ps = props + sorted(set(re.findall(r"--[A-Za-z0-9_-]+", body)))
    pes = [""] + [p for p in ("::before", "::after") if p in body]
    path = "%s/%d.html" % (work, i)
    open(path, "w").write("<!DOCTYPE html><html><body>" + body + script % (json.dumps(ps), json.dumps(pes)) + "</body></html>")
    out = subprocess.run(["google-chrome", "--headless", "--no-sandbox", "--disable-gpu",
        "--window-size=1024,768", "--virtual-time-budget=2000", "--dump-dom", "file://" + path],
        capture_output=True, text=True, timeout=120).stdout
    m = re.search(r'<pre id="out">(.*?)</pre>', out, re.S)
    return name, json.loads(html.unescape(m.group(1)))
with ThreadPoolExecutor(6) as ex:
    res = dict(ex.map(run, range(len(cases))))
json.dump(res, open(work + "/chrome.json", "w"), indent=0, sort_keys=True, ensure_ascii=False)
PY
gzip -9n < "$work/chrome.json" > chrome.json.gz
