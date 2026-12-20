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
