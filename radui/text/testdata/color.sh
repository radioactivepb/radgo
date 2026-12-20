#!/bin/sh
# Regenerates testdata/color/*.png, the colour-glyph goldens, with
# HarfBuzz's hb-view (cairo): each character of colr.ttf and bitmap.ttf
# at 100 px, no margin (whole pixels for the test shapes), on white. Run from the text directory.
# Left out: V (hb-view 8.3 draws PaintColrGlyph of a layered glyph as
# nothing), W and X (a paint cycle; cairo asserts), \ (a degenerate
# linear gradient, which cairo fills with the stops' average) and the
# plain outline glyphs A to D (hb-view draws those in its own colour).
set -e
cd testdata
for c in E F G H I J K L M N O P Q R S T U Y Z '[' ']' '^' '_' '`' a; do
	n=$(printf '%d' "'$c")
	hb-view --font-size=100 --margin=0 --background=ffffffff --foreground=203040ff -O png -o color/colr-$n.png colr.ttf "$c"
done
for c in A B C F; do
	n=$(printf '%d' "'$c")
	hb-view --font-size=100 --margin=0 --background=ffffffff -O png -o color/bitmap-$n.png bitmap.ttf "$c"
done
