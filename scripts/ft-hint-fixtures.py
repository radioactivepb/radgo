#!/usr/bin/env python3
"""Writes radui/text/testdata/hint/freetype.json: FreeType's light hinting of
the DejaVu Sans and Inter test fonts, the reference for radui/text's hinter.

Run from anywhere in the repository (standard library only, no arguments):

    python3 scripts/ft-hint-fixtures.py

It needs libfreetype.so.6 version 2.13.2 (FreeType's output differs between
versions, so another version is refused). The test suite does not run it;
commit the JSON it writes. The same library build gives the same bytes.

Modes: "autohint" is FT_LOAD_TARGET_LIGHT | FT_LOAD_FORCE_AUTOHINT, for both
fonts; "native" is FT_LOAD_TARGET_LIGHT alone, for Inter, which runs the CFF
engine's own hinter. Unhinted is FT_LOAD_NO_HINTING.

Format (sizes in 1/64 px of the em, coordinates y up):

    fonts[].glyphs[]    r (code point), id (glyph), ends (last point of each
                        contour), tags (per point: 1 on curve, 0 conic
                        control, 2 cubic control), x, y (font units)
    fonts[].at[s][g]    glyph g at sizes[s]:
      u                 unhinted y of each point, 1/64 px
      h[m]              mode modes[m]: d, hinted y minus unhinted y of each
                        point, 1/64 px; t, the bitmap's top row (rows above
                        the baseline); n, its number of rows

x is not stored per size: hinting must leave it alone, which is checked here.
The auto-hinter leaves it exactly; the CFF engine moves some points by 1/64 px.
"""
import ctypes as C
import json
import os
import string
import sys

VERSION = (2, 13, 2)

# 26.6 em sizes: 9 to 20 px, 12.5 and 13.33.
SIZES = sorted([px * 64 for px in range(9, 21)] + [int(12.5 * 64), int(13.33 * 64)])

NO_HINTING = 1 << 1
NO_BITMAP = 1 << 3
FORCE_AUTOHINT = 1 << 5
NO_SCALE = 1 << 0
TARGET_LIGHT = 1 << 16
RENDER_MODE_LIGHT = 1

MODES = {"autohint": TARGET_LIGHT | FORCE_AUTOHINT, "native": TARGET_LIGHT}
# How far each mode may move a point in x, in 1/64 px.
X_SLACK = {"autohint": 0, "native": 1}
FONTS = [("dejavu.ttf", ["autohint"]), ("inter.otf", ["autohint", "native"])]

# Characters, each used where the font has it.
CHARS = (string.ascii_letters + string.digits + string.punctuation +
         "\u00a1\u00ab\u00b0\u00b7\u00bb\u00bf\u2013\u2014\u2018\u2019\u201c\u201d\u2026" +
         "".join(map(chr, range(0x391, 0x3A2))) + "".join(map(chr, range(0x3A3, 0x3AA))) +
         "".join(map(chr, range(0x3B1, 0x3CA))) +
         "\u0401" + "".join(map(chr, range(0x410, 0x450))) + "\u0451")

Long = C.c_long


# Structures as in freetype/freetype.h and freetype/ftimage.h 2.13.2, up to
# the last field used.
class Vector(C.Structure):
    _fields_ = [("x", Long), ("y", Long)]


class Bitmap(C.Structure):
    _fields_ = [("rows", C.c_uint), ("width", C.c_uint), ("pitch", C.c_int),
                ("buffer", C.c_void_p), ("num_grays", C.c_ushort),
                ("pixel_mode", C.c_ubyte), ("palette_mode", C.c_ubyte),
                ("palette", C.c_void_p)]


class Generic(C.Structure):
    _fields_ = [("data", C.c_void_p), ("finalizer", C.c_void_p)]


class Outline(C.Structure):
    _fields_ = [("n_contours", C.c_short), ("n_points", C.c_short),
                ("points", C.POINTER(Vector)), ("tags", C.POINTER(C.c_ubyte)),
                ("contours", C.POINTER(C.c_short)), ("flags", C.c_int)]


class GlyphSlot(C.Structure):
    _fields_ = [("library", C.c_void_p), ("face", C.c_void_p),
                ("next", C.c_void_p), ("glyph_index", C.c_uint),
                ("generic", Generic), ("metrics", Long * 8),
                ("linearHoriAdvance", Long), ("linearVertAdvance", Long),
                ("advance", Vector), ("format", C.c_int), ("bitmap", Bitmap),
                ("bitmap_left", C.c_int), ("bitmap_top", C.c_int),
                ("outline", Outline)]


class Face(C.Structure):
    _fields_ = [("num_faces", Long), ("face_index", Long),
                ("face_flags", Long), ("style_flags", Long),
                ("num_glyphs", Long), ("family_name", C.c_char_p),
                ("style_name", C.c_char_p), ("num_fixed_sizes", C.c_int),
                ("available_sizes", C.c_void_p), ("num_charmaps", C.c_int),
                ("charmaps", C.c_void_p), ("generic", Generic),
                ("bbox", Long * 4), ("units_per_EM", C.c_ushort),
                ("ascender", C.c_short), ("descender", C.c_short),
                ("height", C.c_short), ("max_advance_width", C.c_short),
                ("max_advance_height", C.c_short),
                ("underline_position", C.c_short),
                ("underline_thickness", C.c_short),
                ("glyph", C.POINTER(GlyphSlot))]


def check(err, what):
    if err:
        sys.exit("%s: FreeType error %d" % (what, err))


def load_library():
    # Driver properties from the environment would change the output.
    os.environ.pop("FREETYPE_PROPERTIES", None)
    ft = C.CDLL("libfreetype.so.6")
    lib = C.c_void_p()
    check(ft.FT_Init_FreeType(C.byref(lib)), "init")
    v = [C.c_int(), C.c_int(), C.c_int()]
    ft.FT_Library_Version(lib, *map(C.byref, v))
    got = tuple(n.value for n in v)
    if got != VERSION:
        sys.exit("FreeType %d.%d.%d found, the fixtures are of %d.%d.%d" % (got + VERSION))
    ft.FT_Get_Char_Index.restype = C.c_uint
    ft.FT_Get_Char_Index.argtypes = [C.c_void_p, C.c_ulong]
    ft.FT_Load_Glyph.argtypes = [C.c_void_p, C.c_uint, C.c_int32]
    ft.FT_Set_Char_Size.argtypes = [C.c_void_p, Long, Long, C.c_uint, C.c_uint]
    return ft, lib


def load(ft, face, gid, flags):
    """Loads a glyph and returns its points, tags and contour ends."""
    check(ft.FT_Load_Glyph(face, gid, flags | NO_BITMAP), "load glyph %d" % gid)
    o = face.contents.glyph.contents.outline
    n = o.n_points
    return ([(o.points[i].x, o.points[i].y) for i in range(n)],
            "".join(str(o.tags[i] & 3) for i in range(n)),
            [o.contours[i] for i in range(o.n_contours)])


def font_fixture(ft, lib, path, name, modes):
    face = C.POINTER(Face)()
    check(ft.FT_New_Face(lib, path.encode(), Long(0), C.byref(face)), name)
    glyphs = []
    for ch in CHARS:
        gid = ft.FT_Get_Char_Index(face, ord(ch))
        if not gid:
            continue
        pts, tags, ends = load(ft, face, gid, NO_SCALE)
        glyphs.append({"r": ord(ch), "id": gid, "ends": ends, "tags": tags,
                       "x": [p[0] for p in pts], "y": [p[1] for p in pts]})
    at = []
    for size in SIZES:
        # At 72 dpi a point is a pixel.
        check(ft.FT_Set_Char_Size(face, 0, size, 72, 72), "set size")
        row = []
        for g in glyphs:
            what = "%s %r at %g px" % (name, chr(g["r"]), size / 64)
            flat, tags, ends = load(ft, face, g["id"], NO_HINTING)
            if (tags, ends) != (g["tags"], g["ends"]):
                sys.exit(what + ": unhinted points differ from the font's")
            entry = {"u": [p[1] for p in flat], "h": []}
            for mode in modes:
                pts, tags, ends = load(ft, face, g["id"], MODES[mode])
                if (tags, ends) != (g["tags"], g["ends"]):
                    sys.exit(what + ": %s hinting changed the points" % mode)
                if any(abs(a[0] - b[0]) > X_SLACK[mode] for a, b in zip(flat, pts)):
                    sys.exit(what + ": %s hinting moved x" % mode)
                check(ft.FT_Render_Glyph(face.contents.glyph, RENDER_MODE_LIGHT), what)
                slot = face.contents.glyph.contents
                entry["h"].append({"d": [b[1] - a[1] for a, b in zip(flat, pts)],
                                   "t": slot.bitmap_top, "n": slot.bitmap.rows})
            row.append(entry)
        at.append(row)
    upem = face.contents.units_per_EM
    ft.FT_Done_Face(face)
    return {"file": name, "upem": upem, "modes": modes, "glyphs": glyphs, "at": at}


def compact(v):
    return json.dumps(v, separators=(",", ":"))


def main():
    testdata = os.path.join(os.path.dirname(os.path.abspath(__file__)),
                            "..", "radui", "text", "testdata")
    ft, lib = load_library()
    fonts = [font_fixture(ft, lib, os.path.join(testdata, n), n, m) for n, m in FONTS]
    # One glyph per line, so that a change shows in a diff.
    out = ['{"freetype":"%d.%d.%d","sizes":%s,"fonts":[\n' % (VERSION + (compact(SIZES),))]
    for i, f in enumerate(fonts):
        out.append('%s{"file":%s,"upem":%d,"modes":%s,"glyphs":[\n' % (
            "," if i else "", compact(f["file"]), f["upem"], compact(f["modes"])))
        out.append(",\n".join(map(compact, f["glyphs"])))
        out.append('\n],"at":[\n')
        out.append(",\n".join("[\n" + ",\n".join(map(compact, row)) + "\n]" for row in f["at"]))
        out.append("\n]}\n")
    out.append("]}\n")
    path = os.path.join(testdata, "hint", "freetype.json")
    os.makedirs(os.path.dirname(path), exist_ok=True)
    data = "".join(out).encode("ascii")
    with open(path, "wb") as fh:
        fh.write(data)
    for f in fonts:
        print("%s: %d glyphs, %d sizes, modes %s" % (
            f["file"], len(f["glyphs"]), len(SIZES), ", ".join(f["modes"])))
    print("%s: %d bytes" % (os.path.normpath(path), len(data)))


if __name__ == "__main__":
    main()
