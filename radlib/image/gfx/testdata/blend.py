# Regenerates the blend-mode goldens with cairo (pip install pycairo):
#   python3 blend.py
# The backdrop is a translucent gradient with an opaque bar; the source
# is a translucent circle, drawn with each operator. blend_test.go draws
# the same scene. Gradients are unpremultiplied in cairo, so the Go side
# sets Unpremultiplied.
import os, cairo

here = os.path.dirname(os.path.abspath(__file__))
ops = {
    "src-over": cairo.OPERATOR_OVER, "src": cairo.OPERATOR_SOURCE,
    "src-in": cairo.OPERATOR_IN, "src-out": cairo.OPERATOR_OUT,
    "src-atop": cairo.OPERATOR_ATOP, "dst-over": cairo.OPERATOR_DEST_OVER,
    "dst-in": cairo.OPERATOR_DEST_IN, "dst-out": cairo.OPERATOR_DEST_OUT,
    "dst-atop": cairo.OPERATOR_DEST_ATOP, "xor": cairo.OPERATOR_XOR,
    "plus": cairo.OPERATOR_ADD, "multiply": cairo.OPERATOR_MULTIPLY,
    "screen": cairo.OPERATOR_SCREEN, "overlay": cairo.OPERATOR_OVERLAY,
    "darken": cairo.OPERATOR_DARKEN, "lighten": cairo.OPERATOR_LIGHTEN,
    "color-dodge": cairo.OPERATOR_COLOR_DODGE, "color-burn": cairo.OPERATOR_COLOR_BURN,
    "hard-light": cairo.OPERATOR_HARD_LIGHT, "soft-light": cairo.OPERATOR_SOFT_LIGHT,
    "difference": cairo.OPERATOR_DIFFERENCE, "exclusion": cairo.OPERATOR_EXCLUSION,
    "hue": cairo.OPERATOR_HSL_HUE, "saturation": cairo.OPERATOR_HSL_SATURATION,
    "color": cairo.OPERATOR_HSL_COLOR, "luminosity": cairo.OPERATOR_HSL_LUMINOSITY,
}


def backdrop(cr):
    g = cairo.LinearGradient(0, 0, 48, 0)
    g.add_color_stop_rgba(0, 0.1, 0.3, 0.9, 0.9)
    g.add_color_stop_rgba(1, 0.95, 0.85, 0.1, 0.5)
    g.set_filter(cairo.FILTER_NEAREST)
    cr.rectangle(0, 0, 48, 48)
    cr.set_source(g)
    cr.fill()
    cr.rectangle(0, 30, 48, 10)
    cr.set_source_rgb(0.2, 0.7, 0.4)
    cr.fill()


for name, op in ops.items():
    s = cairo.ImageSurface(cairo.FORMAT_ARGB32, 48, 48)
    cr = cairo.Context(s)
    backdrop(cr)
    cr.rectangle(4, 4, 40, 40)  # an unbounded operator clears only the clip
    cr.clip()
    if name == "src":
        # Cairo's SOURCE is bounded by the shape; the canvas's "copy"
        # clears the rest of the clip, so clear it first.
        cr.set_operator(cairo.OPERATOR_CLEAR)
        cr.paint()
    cr.set_operator(op)
    cr.arc(24, 22, 14, 0, 6.283185307179586)
    cr.set_source_rgba(200 / 255, 60 / 255, 30 / 255, 0.75)
    cr.fill()
    s.write_to_png(os.path.join(here, "blend", name + ".png"))
