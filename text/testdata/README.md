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
