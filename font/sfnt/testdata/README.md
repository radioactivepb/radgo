# sfnt test data

Small subsets of three freely licensed fonts, made with
`python3 -m fontTools.subset` so that the tests stay fast and the repository
stays small. Each subset keeps the glyphs needed by `gen_golden.py`.

| File | Source | Outlines | License |
|------|--------|----------|---------|
| `dejavu-subset.ttf` | DejaVu Sans 2.37 | glyf, GPOS kerning | Bitstream Vera license plus public domain ([LICENSE-dejavu.txt](LICENSE-dejavu.txt)) |
| `dejavu-kern.ttf` | DejaVu Sans 2.37, GPOS dropped, legacy `kern` table kept | glyf | same as above |
| `inter-subset.otf` | Inter 4.0 | CFF, no subroutines | SIL Open Font License 1.1 ([LICENSE-inter.txt](LICENSE-inter.txt)) |
| `cantarell-subset.otf` | Cantarell 0.303 | CFF with subroutines | SIL Open Font License 1.1 ([LICENSE-cantarell.txt](LICENSE-cantarell.txt)) |
| `pair.ttc` | collection of `dejavu-subset.ttf` and `inter-subset.otf` | both | as above |
| `composite.ttf` | made by `gen_composite.py`: composite glyphs with USE_MY_METRICS, point matching, a self-reference, a component outside the font, a cut-off record | glyf | made for these tests |
| `notosansmono-vf-subset.ttf` | Noto Sans Mono variable (google/fonts `ofl/notosansmono/NotoSansMono[wdth,wght].ttf`), subset, layout tables dropped | glyf, fvar (wght, wdth), avar, gvar, HVAR, MVAR | SIL Open Font License 1.1 ([LICENSE-notosansmono.txt](LICENSE-notosansmono.txt)) |
| `jetbrainsmono-vf-subset.ttf` | JetBrains Mono variable (`fonts/variable/JetBrainsMono[wght].ttf` from github.com/JetBrains/JetBrainsMono), subset, layout tables dropped | glyf, fvar (wght), avar, gvar, HVAR | SIL Open Font License 1.1 ([LICENSE-jetbrainsmono.txt](LICENSE-jetbrainsmono.txt)) |
| `notosansmono-vf-w700-wd80.ttf` | static instance of `notosansmono-vf-subset.ttf` at wght 700, wdth 80, cut by fontTools' instancer (`gen_variable.py`) | glyf | as above |
| `seac.otf` | made by `gen_seac.py`: CFF glyphs drawn through seac (endchar with accent operands) and with dotsection | CFF | made for these tests |
| `cff2-vf.otf` | made by `gen_cff2.py`: a variable font built by fontTools' varLib from three synthetic masters (wght 100 to 900, default 100, an avar map, two variation regions, HVAR) | CFF2 with blends | made for these tests |
| `cantarell-cff2.otf` | `cantarell-subset.otf` converted to CFF2 by `gen_cff2.py` (fontTools `CFFToCFF2`) | CFF2 with subroutines | as `cantarell-subset.otf` |

The license files are the Debian copyright files for the packaged fonts,
which carry the full upstream license text; the two variable fonts' are
the upstream OFL.txt files.

The variable subsets were made with
`python3 -m fontTools.subset <font> --text="Aaoeéil .Wg0&Ǻ" --layout-features='' --no-hinting --notdef-outline --name-IDs='*' --drop-tables+=GSUB,GPOS,GDEF,STAT,gasp`
(fontTools 4.69).
`variable.golden.json` is HarfBuzz's (uharfbuzz 0.57, HarfBuzz 15) view of
them at several instances: normalized coordinates, advances with and
without HVAR, MVAR metrics and every glyph's outline, plus an avar
version 2 table and its coordinates: `python3 -I gen_variable.py`.

`*.golden.json` hold the expected metrics, cmap, advances, outline areas,
control bounds and kerning, computed by fontTools and HarfBuzz's `hb-shape`.
Those tools are only needed to regenerate the goldens, never to build or
test: `python3 -I gen_golden.py`.

`composite.golden.json` is HarfBuzz's outline of each glyph of
`composite.ttf` (control bounds and area through `hb_font_draw_glyph`, via
uharfbuzz): `python3 -I gen_composite.py`.
`seac.golden.json` is the same for `seac.otf`: `python3 -I gen_seac.py`.
`cff2.golden.json` is HarfBuzz's outline (every point) and advance of each
glyph of the two CFF2 fonts, the variable one at several weights, each
checked against fontTools' own instancing: `python3 -I gen_cff2.py`.
