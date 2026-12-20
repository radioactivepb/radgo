#!/usr/bin/env python3
"""Extracts the HTML Standard's expected default styles from the
rendering section of its source (https://github.com/whatwg/html, file
"source") into ua/html.css, ua/hints.css and ua/quirks.css.

Usage: htmlua.py path/to/source
"""
import html, re, sys

src = open(sys.argv[1]).read()
sec = src[src.index('split-filename="rendering"'):src.index('split-filename="obsolete"')]
out = {"html": [], "hints": [], "quirks": []}
for m in re.finditer(r'<pre><code class="css">(.*?)</code></pre>', sec, re.S):
    before = " ".join(html.unescape(re.sub(r"<[^>]+>", "", sec[max(0, m.start() - 600):m.start()])).split())
    # The sentence that introduces the block.
    tail = re.split(r"(?<=[.:}])\s", before.rstrip(" :"))[-1]
    css = html.unescape(re.sub(r"<[^>]+>", "", m.group(1))).strip()
    if css.startswith(":host") or "this is a CSS fragment" in css:
        continue
    if "ISO-8859-8" in before[-300:]:
        continue  # only for documents in that encoding
    if "base appearance" in tail:
        continue  # customizable <select>, opted into with appearance: base-select
    if "quirks mode" in tail:
        kind = "quirks"
    elif "presentational hints" in tail:
        kind = "hints"
    else:
        kind = "html"
    css = re.sub(r'@namespace "http://www.w3.org/1999/xhtml";\s*', "", css)
    out[kind].append(css)
head = {
    "html": "The HTML Standard's user agent style sheet",
    "hints": "The HTML Standard's presentational hints that CSS can express",
    "quirks": "The HTML Standard's quirks mode style sheet",
}
for kind, blocks in out.items():
    with open("ua/%s.css" % kind, "w") as f:
        f.write("/* %s (section 15, Rendering).\n" % head[kind])
        f.write("   Extracted from the HTML Living Standard, https://html.spec.whatwg.org/,\n")
        f.write("   by testdata/htmlua.py. Copyright WHATWG (Apple, Google, Mozilla,\n")
        f.write("   Microsoft), licensed under CC BY 4.0. */\n\n")
        f.write('@namespace "http://www.w3.org/1999/xhtml";\n\n')
        f.write("\n\n".join(blocks) + "\n")
    print(kind, len(blocks), "blocks")
