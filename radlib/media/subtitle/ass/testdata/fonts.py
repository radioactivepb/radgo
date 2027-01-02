"""Makes sans.ttf and sans-bold.ttf: fonts.py DejaVuSans.ttf DejaVuSans-Bold.ttf"""
import sys
from fontTools import subset

options = subset.Options(layout_features=["*"], hinting=False, notdef_outline=True, name_IDs=[1, 2, 4, 6], drop_tables=["FFTM", "MATH", "gasp"])
chars = list(range(0x20, 0x7F)) + [0xA0, 0xE9, 0x300, 0x301, 0x302, 0x308, 0x323] + list(range(0x5D0, 0x5EB)) + list(range(0x627, 0x64B))
for source, name in zip(sys.argv[1:], ("sans.ttf", "sans-bold.ttf")):
    font = subset.load_font(source, options)
    s = subset.Subsetter(options)
    s.populate(unicodes=chars)
    s.subset(font)
    # Without this FreeType takes the font for one that it has to hint itself,
    # which changes the widths that libass gets.
    font["maxp"].maxSizeOfInstructions = 1
    font["maxp"].recalc = lambda f: None
    font.recalcBBoxes = False
    subset.save_font(font, name, options)
