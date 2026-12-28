# Where the bundled fonts come from

- `LiberationSans-Regular.ttf` and `LiberationSans-Bold.ttf`: Liberation
  Sans under the SIL Open Font License 1.1 (`OFL.txt`).
- `DejaVuSansCondensed-Regular.ttf` and `DejaVuSansCondensed-Bold.ttf`:
  DejaVu Sans Condensed 2.37 under the Bitstream Vera and Arev licences
  (`DejaVu-LICENSE.txt`), cut down to the characters of `charset` (font.go)
  and the space.

The DejaVu files must be made again when `charset` grows
(TestBundledFontsHaveCharset says so). With the characters in `chars.txt`,
fontTools makes each one:

    pyftsubset DejaVuSansCondensed.ttf --text-file=chars.txt \
      --output-file=DejaVuSansCondensed-Regular.ttf --no-hinting \
      --name-IDs='*' --layout-features='' \
      --drop-tables+=GPOS,GSUB,GDEF,kern,FFTM,MATH --no-recalc-timestamp

and the same for Bold.
