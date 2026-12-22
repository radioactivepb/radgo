# shape test data

| File | Source | License |
|------|--------|---------|
| `dejavu-shape.ttf` | DejaVu Sans 2.37, subset by `gen.py` | Bitstream Vera license plus public domain ([LICENSE-dejavu.txt](LICENSE-dejavu.txt)) |
| `notosansmono-vf-layout.ttf` | Noto Sans Mono variable (google/fonts `ofl/notosansmono/NotoSansMono[wdth,wght].ttf`), subset by `gen_variable.py` with GSUB, GPOS and GDEF kept | SIL Open Font License 1.1 ([LICENSE-notosansmono.txt](LICENSE-notosansmono.txt)) |
| `notosansmono-vf-featvar.ttf` | the above with GSUB FeatureVariations added by `gen_variable.py` (rvrn records from fontTools' `addFeatureVariations`, plus hand-built records using condition formats 2 to 5) | as above |
| `notosans-vf-layout.ttf` | Noto Sans variable (google/fonts `ofl/notosans/NotoSans[wdth,wght].ttf`), subset by `gen_variable.py`; GPOS kerning with VariationIndex devices | SIL Open Font License 1.1 ([LICENSE-notosans.txt](LICENSE-notosans.txt)) |
| `jetbrainsmono-vf-layout.ttf` | JetBrains Mono variable (`fonts/variable/JetBrainsMono[wght].ttf` from github.com/JetBrains/JetBrainsMono), subset by `gen_variable.py` | SIL Open Font License 1.1 ([LICENSE-jetbrainsmono.txt](LICENSE-jetbrainsmono.txt)) |
| `morx.ttf` | made by `gen_morx.py` | as this repository |

`shape.golden.txt` is HarfBuzz's output for `dejavu-shape.ttf`
(`python3 -I gen.py`). `variable.golden.txt` and
`variable-extents.golden.txt` are HarfBuzz's (uharfbuzz 0.57, HarfBuzz 15)
shaping output and glyph extents for the variable fonts at several
instances: `python3 -I gen_variable.py SRC_DIR`, with the upstream fonts in
SRC_DIR (fontTools 4.69). These tools are only needed to regenerate the
files, never to build or test.
`morx.golden.txt` holds random morx tables with HarfBuzz's output for them
(`python3 -I gen_morx.py`, uharfbuzz with HarfBuzz 15).
`vertical-marks.golden.txt` is HarfBuzz 15.2.0's output for `morx.ttf`
(`hb_shape` with default options, the direction as listed). Versions up to
15.1 give other x offsets for marks in vertical text (issue #86).
