# testfont data

Subsets made with fontTools 4.69 (`python3 -m fontTools.subset`, default
layout features, `--no-hinting --notdef-outline --name-IDs='*'
--name-languages='*'`), from the Debian/Ubuntu packages fonts-inter
(Inter 4.000) and fonts-dejavu-core (DejaVu 2.37):

- `inter-regular.otf`, `inter-bold.otf`, `inter-italic.otf`,
  `inter-bolditalic.otf`: Inter, ASCII, Latin-1, OE/oe, dotless i,
  general punctuation, euro, trademark, arrows, the macOS modifier and
  key symbols (U+21E5, U+21E7, U+21DE, U+21DF, U+2303, U+2318, U+2325,
  U+232B, U+238B, U+23CE), check mark, U+FFFD. SIL Open Font License 1.1
  ([LICENSE-inter.txt](LICENSE-inter.txt)).
- `inter-gap.otf`: `inter-regular.otf` with a line gap of 410 units (0.2
  em) in hhea and OS/2 and the family renamed "Inter Gap Test", for line
  spacing tests.
- `dejavu-sans.ttf`: DejaVu Sans, ASCII, Latin Extended-A, combining
  marks, Greek, basic Cyrillic, Hebrew, Arabic-Indic digits, general
  punctuation, arrows, miscellaneous technical, geometric shapes, check
  and cross marks, U+FFFD.
- `dejavu-sans-arabic.ttf`: DejaVu Sans, Arabic letters and vowel signs, for
  the terminal's tests, which read it themselves.
- `dejavu-sans-mono.ttf`: DejaVu Sans Mono, ASCII, Latin-1, dashes and
  quotes, arrows, box drawing.

DejaVu: Bitstream Vera license plus public domain
([LICENSE-dejavu.txt](LICENSE-dejavu.txt)).

Unicode ranges, Inter:
`U+0020-007E,U+00A0-00FF,U+0131,U+0152-0153,U+2010-2027,U+2030-203A,U+20AC,U+2122,U+2190-2195,U+21E5,U+21E7,U+21DE,U+21DF,U+2303,U+2318,U+2325,U+232B,U+238B,U+23CE,U+2713,U+FFFD`;
DejaVu Sans:
`U+0020-007E,U+00A0-017F,U+0300-036F,U+0370-03FF,U+0400-045F,U+0590-05FF,U+0660-0669,U+2000-206F,U+2190-21FF,U+2300-23FF,U+25A0-25FF,U+2713,U+2715,U+FFFD`;
DejaVu Sans, Arabic: `U+0621-0655,U+200C-200D`;
DejaVu Sans Mono:
`U+0020-007E,U+00A0-00FF,U+2010-2027,U+2190-2195,U+2500-257F,U+FFFD`.
