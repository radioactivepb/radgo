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
| `seac.otf` | made by `gen_seac.py`: CFF glyphs drawn through seac (endchar with accent operands) and with dotsection | CFF | made for these tests |

The license files are the Debian copyright files for the packaged fonts,
which carry the full upstream license text.

`*.golden.json` hold the expected metrics, cmap, advances, outline areas,
control bounds and kerning, computed by fontTools and HarfBuzz's `hb-shape`.
Those tools are only needed to regenerate the goldens, never to build or
test: `python3 -I gen_golden.py`.

`composite.golden.json` is HarfBuzz's outline of each glyph of
`composite.ttf` (control bounds and area through `hb_font_draw_glyph`, via
uharfbuzz): `python3 -I gen_composite.py`.
`seac.golden.json` is the same for `seac.otf`: `python3 -I gen_seac.py`.
