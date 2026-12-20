# Regenerates the gradient goldens with cairo (pip install pycairo):
#   python3 gradients.py
# Each case in gradients.json fills a 64x64 transparent surface. Colours
# are RRGGBB or RRGGBBAA. Cairo interpolates unpremultiplied, so cases
# with translucent stops set "unpremul" (the canvas behaviour).
import json, os, cairo

here = os.path.dirname(os.path.abspath(__file__))
spreads = {"pad": cairo.EXTEND_PAD, "repeat": cairo.EXTEND_REPEAT, "reflect": cairo.EXTEND_REFLECT}
for c in json.load(open(os.path.join(here, "gradients.json"))):
    s = cairo.ImageSurface(cairo.FORMAT_ARGB32, 64, 64)
    cr = cairo.Context(s)
    if "matrix" in c:
        a, b, cc, d, e, f = c["matrix"]
        cr.transform(cairo.Matrix(a, b, cc, d, e, f))
    if c["kind"] == "linear":
        g = cairo.LinearGradient(*c["p"])
    else:
        g = cairo.RadialGradient(*c["p"])
    for off, hexc in c["stops"]:
        r, gg, b = (int(hexc[i:i + 2], 16) / 255 for i in (0, 2, 4))
        a = int(hexc[6:8], 16) / 255 if len(hexc) == 8 else 1
        g.add_color_stop_rgba(off, r, gg, b, a)
    g.set_extend(spreads[c["spread"]])
    g.set_filter(cairo.FILTER_NEAREST)
    cr.identity_matrix()
    cr.rectangle(0, 0, 64, 64)
    if "matrix" in c:
        cr.transform(cairo.Matrix(*c["matrix"]))
    cr.set_source(g)
    cr.fill()
    s.write_to_png(os.path.join(here, "gradients", c["name"] + ".png"))
