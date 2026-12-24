# text test data

Subsets made with `python3 -m fontTools.subset`, keeping only the `kern`
layout feature:

- `dejavu.ttf`: DejaVu Sans 2.37, ASCII, Latin-1, combining marks, Hebrew
  letters, ellipsis. Bitstream Vera license plus public domain
  ([LICENSE-dejavu.txt](LICENSE-dejavu.txt)).
- `inter.otf`: Inter 4.0, ASCII, Latin-1, ellipsis. SIL Open Font License
  1.1 ([LICENSE-inter.txt](LICENSE-inter.txt)).
- `dejavu-shape.ttf`: DejaVu Sans 2.37, ASCII, Latin-1, combining marks,
  pointed Hebrew and basic Arabic, keeping the `kern`, `liga`, `ccmp`,
  `locl`, `calt`, `rlig`, `init`, `medi`, `fina`, `isol`, `mark` and `mkmk`
  features, for the shaping tests. `shape.json` is HarfBuzz's output for
  it, from `shape.py`.
- `colr.ttf` and `bitmap.ttf`: small colour fonts made from scratch by
  radlib-go's `font/color/testdata/gen.py` (COLR v0 and v1 with every
  paint type; sbix PNG strikes). `color/*.png` are HarfBuzz's renderings
  of them (`hb-view`, cairo), from `color.sh`.
- `cjk-vf.ttc`: a collection of two copies of radlib-go's
  `font/sfnt/testdata/cff2-vf.otf` (a CFF2 variable font made from
  scratch for tests, mapping A, B and U+65E5), renamed "Noto Sans CJK JP"
  and "Noto Sans CJK KR" to stand in for Fedora's `NotoSansCJK-VF.ttc`
  (issue #89). Made by `cjk-vf.py`.
- `gamma/*.png`: this package's own renderings of 12 px DejaVu Sans with
  gamma-correct coverage and stem darkening, black on white and white on
  black (`go test -run GammaGolden -update-gamma`), kept as a regression
  check after review by eye.
- `notosansmono-vf-subset.ttf` and `notosansmono-vf-w700-wd80.ttf`:
  copied from radlib-go's `font/sfnt/testdata` (radlib-go e456347): Noto
  Sans Mono variable (wght, wdth; glyf, gvar, avar, HVAR, MVAR) subset to
  ` &.0AWaegilo`, and the static instance at wght 700, wdth 80 that
  fontTools' instancer cuts from it. SIL Open Font License 1.1
  ([LICENSE-notosansmono.txt](LICENSE-notosansmono.txt)). `variable/*.png`
  are this package's own renderings at wght 300, 400 and 700
  (`go test -run VariableWeightGolden -update`), kept as a regression
  check after review by eye.
- `hint/freetype.json`: FreeType 2.13.2's light hinting of `dejavu.ttf`
  and `inter.otf` (ASCII letters, digits and punctuation; the two subsets
  have no Greek or Cyrillic) at 9 to 20, 12.5 and 13.33 px, for the
  hinter's tests (`hintfixture_test.go`). Written by
  `python3 scripts/ft-hint-fixtures.py` from the repository root, which
  needs `libfreetype.so.6` 2.13.2 and describes the format; CI does not run
  it. The values are FreeType's output for the fonts above, under their
  licenses.
- `sf-widths.csv`: CoreText's width of "The quick brown fox jumps over
  0123456789", ascent and descent in the system font at 9 to 34 points,
  regular and semibold, on macOS 27.3. No font data.
