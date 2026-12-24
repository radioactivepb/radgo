# Vendored resvg tests

`tests` holds a copy of 79 of the test files of
[resvg](https://github.com/linebender/resvg) (`crates/resvg/tests/tests`,
commit d08bae066591076d8a77abf5b834ad19b91ea9c2): 42 filter cases and 37
text cases, each an SVG and the reference PNG that resvg renders at 300
px wide. They are not changed. `TestResvgVendored` renders them and
requires every one to match, so filters and text are checked without
the full suite (`RESVG_TESTS`, see `resvg_test.go`).

The files are licensed under either of the Apache License, Version 2.0
(`LICENSE-APACHE`) or the MIT license (`LICENSE-MIT`), at your option.
Copyright 2017 the Resvg Authors.

`fonts/NotoSans-Regular.subset.ttf` is Noto Sans Regular from resvg's
test fonts, cut down to printable ASCII with its layout features kept:

    pyftsubset NotoSans-Regular.ttf --unicodes="U+0020-007E" \
        --layout-features='*' --name-IDs='*' --notdef-outline \
        --output-file=NotoSans-Regular.subset.ttf

It is under the SIL Open Font License, Version 1.1
(`fonts/Noto-LICENSE-OFL.txt`). Copyright 2015 Google Inc.

`fonts/NotoColorEmojiCOLR.subset.ttf` (family "Noto Color Emoji COLR",
COLR version 1, under the same OFL) and
`fonts/NotoColorEmojiCBDT.subset.ttf` (family "Noto Color Emoji", CBDT
bitmaps, Apache License 2.0, `fonts/NotoColorEmojiCBDT-LICENSE_APACHE.txt`)
are resvg's own subsets of Noto Color Emoji, unchanged. Copyright 2013
and 2021 Google Inc.

`fonts/MPLUS1p-Regular.subset.ttf` is M PLUS 1p from the same place, cut
down the same way to `--text='日本「。ー'`, for the tests of vertical text
in `vertical_test.go`. OFL 1.1 (`fonts/MPLUS1p-LICENSE-OFL.txt`).
Copyright 2016 The M+ Project Authors.

The text cases were chosen to use only these fonts, and ASCII text and
the emoji in them. To add
a case, copy its .svg and .png from resvg and check that it passes with
the full suite first.
