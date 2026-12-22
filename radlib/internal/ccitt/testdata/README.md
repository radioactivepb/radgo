# CCITT test vectors

Made by `gen_vectors.py` in this directory (Pillow with libtiff). The script
draws the test pages itself, so the files carry no outside licence; they are
under the radgo licence.

For each NAME:

- `NAME.bin`: the compressed strip libtiff wrote (TIFF compression 2, 3 or 4).
- `NAME.raw`: the expected decoded rows, packed 8 pixels a byte, 0 = black,
  unused bits at a row's end white (1).
- `vectors.json`: the decode parameters (ccitt.Params field names).

Through Pillow, libtiff codes Pillow's white bits as black runs, so the script
saves the inverse of each page; the coded page is the page drawn.
