# image/tiff: design

Status: design for #342, 2026-12-17, written before the code as the
issue asks (TIFF had no sketch). Implemented in the same branch, Stable
since 2026-12-25; the package doc is right where the two differ.

## 1. Goals and non-goals

Goals:
- Read baseline TIFF 6.0 and the common extensions: strips and tiles;
  no compression, PackBits, LZW (with horizontal predictor), Deflate
  (Adobe 8 and the old 32946), JPEG-in-TIFF (compression 7, through
  the standard library's image/jpeg), and since 0.4 CCITT fax (2, 3 and
  4, through internal/ccitt; #91); 1, 2, 4, 8 and 16 bits per sample;
  bilevel and grey (WhiteIsZero, BlackIsZero), palette, RGB with or
  without alpha (associated or not), CMYK; chunky and planar layouts;
  FillOrder 2.
- Every page of a multi-page file (`File.Pages`, `File.Decode(i)`).
- Write uncompressed, LZW and Deflate, with the horizontal predictor,
  for Gray, Gray16, Paletted, RGBA/NRGBA (and 16-bit), CMYK.
- Register with `image.Decode` ("tiff", both byte orders).
- Metadata: the ICC profile (tag 34675) and XMP packet (700) of each
  page, read on demand by `File.ICC(i)` and `File.XMP(i)`; EXIF through `image/exif.Parse` on the file bytes (a TIFF file
  is a TIFF structure, which is what exif reads).
- Limits on everything a hostile file controls (section 5).

Non-goals (refused with `ErrUnsupported`):
- BigTIFF (version 43), old-style JPEG (compression 6), other
  compressions; floating-point and signed samples
  (SampleFormat 2, 3); bit depths other than 1, 2, 4, 8, 16 (and 1-8
  for palette); YCbCr outside JPEG; CIELab.
- Writing tiles, multiple pages, JPEG, CCITT or PackBits.

## 2. Sources

- TIFF Revision 6.0 (Adobe, 1992), Part 1 (baseline) and Part 2
  (extensions: LZW predictor, tiles, CMYK, JPEG in section 22 as
  replaced by TIFF Technical Note 2, 1995).
- Adobe Photoshop TIFF Technical Notes (Deflate, compression 8).
- libtiff 4.5.1 (through ImageMagick and Pillow) as the oracle: the
  test files are written by those tools, and expected pixels come from
  Pillow's decode (section 6).
- No code is taken from libtiff or golang.org/x/image/tiff.

## 3. API

```go
type Decoder struct{ MaxPixels int; MaxPages int }
func (d *Decoder) Open(r io.ReaderAt, size int64) (*File, error)
type File struct{ Pages []Page; ... }
func (f *File) Decode(i int) (image.Image, error)
type Page struct{ Width, Height, BitsPerSample, SamplesPerPixel int;
    Photometric Photometric; Compression Compression; Tiled bool;
    ExtraSamples int (alpha kind); ... }
func (f *File) ICC(i int) ([]byte, error)  // read on demand
func (f *File) XMP(i int) ([]byte, error)
func Decode(r io.Reader) (image.Image, error)        // first page
func DecodeConfig(r io.Reader) (image.Config, error)
func Encode(w io.Writer, m image.Image, o *Options) error
type Options struct{ Compression Compression; Predictor bool }
```

Random access is needed (IFDs and strips may be anywhere), so `Open`
takes an `io.ReaderAt` and a size. `Decode` from a plain `io.Reader`
uses it directly when the reader is an `io.ReaderAt` and `io.Seeker`,
else reads the stream into memory, up to the bound in section 5.

Decoded image types, chosen to keep the data: Gray, Gray16, Paletted
(palette up to 8 bits), RGBA or NRGBA (associated or unassociated
alpha), RGBA64 or NRGBA64 for 16 bits, CMYK (16-bit CMYK reduced to 8
bits, rounding; the standard library has no 16-bit CMYK type). Bilevel
and 2/4-bit grey give Gray scaled to 8 bits. JPEG pages give Gray, RGBA,
NRGBA or CMYK as the page's tags say.

## 4. Decoding

- IFD entries are parsed lazily by tag; values of the tags the decoder
  uses are read with bounds checks against the file size.
- Strips or tiles: offsets and byte counts arrays must have one entry
  per strip or tile (per plane when planar). Each chunk is decompressed
  into a buffer of exactly the bytes it should hold (rows x row bytes);
  a chunk that decodes short leaves the rest zero (libtiff warns and
  continues the same way); one that decodes long is cut.
- Predictor 2 is undone per row, per sample, at 8 or 16 bits.
- Tiles at the right and bottom edges are cropped.
- JPEG: JPEGTables (347), without its EOI, is put before each chunk's
  data (without its SOI), and the result decoded by image/jpeg; the
  decoded tile or strip must have the expected size and component count.
  image/jpeg guesses the colour space from JFIF and Adobe markers, so the
  stream's own are dropped and one that says what Photometric says is put
  in (libtiff goes by the tag alone). Four components come out of
  image/jpeg inverted, as Adobe stores CMYK, and are inverted back. A valid stream that
  image/jpeg fails on (#144) is then rewritten by internal/jpegrecode and
  decoded again. image/jpeg goes first, so what it reads stays the same.
- CCITT: white is 0 before Photometric applies, as in libtiff. T4Options
  bit 0 allows 2D rows; its other bits and T6Options change nothing (fill
  before an EOL is skipped wherever it is, and uncompressed mode is
  refused only where the data uses it). A damaged Group 3 row repeats the
  row above, since the next EOL finds the place again; in the other two a
  bad code is ErrFormat, where libtiff may go on with wrong rows.

## 5. Limits

- `MaxPixels` per page (default 2^26 = `DefaultMaxPixels`), checked
  before any pixel buffer is allocated; `ErrTooLarge`. Zero is the
  default and a negative value is no limit (clamped, like larger values,
  to `math.MaxInt/8` pixels, so RGBA64 sizes fit an int), as in
  image/webp, apng, avif and jpegmeta (#559). Bounds derived from it
  saturate.
- One strip or tile's buffers are at most `8*MaxPixels` bytes in all
  (#557): SamplesPerPixel up to 16 of 16 bits would otherwise make them
  32 bytes per MaxPixels pixel.
- `MaxPages` (default 1024, negative: no limit): the IFD chain is
  followed at most that far, and a loop (an IFD offset seen before) is
  `ErrFormat`.
- At most 4096 entries per IFD (`maxIFDEntries`); offset and count
  arrays at most one entry per strip or tile the image size allows.
- Decompression is bounded per chunk by the chunk's expected size, so
  a small LZW or Deflate chunk cannot expand past it (decompression
  bombs stop at the expected size), and the total work is bounded by
  `MaxPixels` times the bytes per pixel. JPEG pages must have 8-bit
  samples (1, 3 or 4), and each strip or tile is charged its decoded
  samples as well as its stored bytes (#558), both again if it is
  rewritten, and its pixels for each scan after the 16th (#144).
- `Decode` from a plain `io.Reader` reads at most 8*MaxPixels + 16 MiB
  bytes (`ErrTooLarge` past it): enough for any uncompressed page
  within the pixel limit plus metadata.
- Open keeps no metadata bytes (review 1: 1024 IFDs sharing one blob
  cost 3 GiB). ICC and XMP over 16 MiB are `ErrTooLarge` from
  `File.ICC`/`File.XMP`; JPEGTables over 64 KiB are `ErrTooLarge`, and
  are reduced once per page to their DQT/DHT segments.
- Stored bytes read for a page: at most 2x its decoded bytes plus the
  file size in all (4 KiB slack per chunk), so strips sharing data
  cannot multiply reading.

## 6. Tests

- Files written by Pillow 13 (libtiff 4.5) and ImageMagick 6.9 from a
  procedural image (testdata/gen.py): every compression, strips and
  tiles, 1/4/8/16-bit grey, palette, RGB, RGBA (both alpha kinds), CMYK,
  planar, FillOrder 2, multi-page. Expected pixels from Pillow. The CCITT
  files are written with libtiff's own API (ctypes), to choose T4Options,
  FillOrder, strips and tiles; 504 random pages made the same way (widths
  1 to 7000, both photometrics and fill orders) also gave equal pixels.
- Encode then decode round trips for every image type and compression;
  Pillow reads the encoder's output in gen.py's check mode.
- Hostile cases built in Go: IFD loops, huge dimensions, byte counts
  past the file, LZW and Deflate bombs.
- Fuzz `Open` plus `Decode` of every page.

## 7. Conformance run (2026-12-25)

By hand, not in `go test` (the pictures are not ours to copy): each page
this package decodes against libtiff 4.5.1 through ctypes (decoded
samples, mapped to the image type by the rules in the package doc), on
libtiff 4.5.1's `test/images`, libtiff-pics (from
gitlab.com/libtiff/libtiff-pics), Pillow 13.0.0's `Tests/images/*.tif*`,
and `tiffcp` rewrites of libtiff's images. It found four faults, each
now with a test: tiles listed under the strip tags read as strips; a
missing Photometric taken for WhiteIsZero; JPEG colour space left to the
stream's markers (GIMP's RGB pages had wrong colours, libtiff's CMYK ones
did not open); and empty CCITT runs that libtiff keeps
(`testfax4.tiff`).

## 8. Open questions

1. Writing BigTIFF and multi-page files: not asked for; add when needed.
