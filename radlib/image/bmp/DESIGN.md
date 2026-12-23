# image/bmp: API sketch

Status: implemented in `image/bmp` (Stable since radgo 0.4, radlib #342,
2026-12-17). This file is the design record; where it and the package
doc differ, the package doc is right. Changes made at implementation:

- **Encoding added** (#342 asks for it): `Encode` and `EncodeDIB` write
  24-bit BI_RGB for opaque images and 32-bit BITMAPV5HEADER BI_BITFIELDS
  with an alpha mask otherwise (CF_DIB / CF_DIBV5 for `EncodeDIB`).
- **RLE runs past the end of a row are cut there** (Firefox), not a
  failure: Chromium's exact tolerated cases could not be checked without
  its source or the oracle, and cutting never shows wrong pixels inside
  the row.
- **Registered** with `image.RegisterFormat("bmp", "BM", ...)`.
- `icc.NewRGB` (section 6, open question 4) is added to image/icc, so
  `Info.Profile` builds calibrated-RGB profiles.
- `Decode` from an `io.Reader` refuses pixel data that starts more than
  about 4 MiB into the file (ErrTooLarge), so a hostile offset cannot
  make it buffer gigabytes of gap.
- **Not done yet:** the bmpsuite files and the Chrome/Firefox oracle
  (section 8; the sandbox could not reach either). Tests use files made
  by Pillow 13 and ImageMagick 6.9 (testdata/gen.py) and hand-built
  headers for each rule in section 3.

## 1. Goals and non-goals

Goals (Stage 1):
- Decode every BMP that Chromium or Firefox shows, with the pixels they
  show, including their quirks for broken files.
- Headerless DIBs for ICO/CUR entries (`DIBIcon`) and the Windows
  clipboard (`DIBClipboard`, for the rich clipboard item later).
- Colour-space data from V4/V5 headers handed to `image/icc`.
- Register with `image.Decode` ("bmp", magic `BM`).
- Prefix decoding (`DecodePrefix`) so `image/incremental` can show rows
  as they arrive.
- jpegmeta-style limits: `DefaultMaxPixels`, `DecodeMax`, `ErrTooLarge`.

Non-goals:
- Encoding.
- OS/2 Huffman 1D (both browsers reject it), OS/2 bitmap arrays (`BA`
  files) and icon/pointer types (`IC`, `CI`, `CP`, `PT`).
- 64 bpp BMPs (bmpsuite `q/rgba64.bmp`; neither browser decodes them).
- Linked profiles (`PROFILE_LINKED`): never opened.
- Output other than 8-bit NRGBA. 10-bit masks (`q/rgba32-1010102.bmp`)
  are reduced to 8 bits, as Chromium does.

## 2. Sources

There is no web standard for BMP; HTML leaves image formats to the
browser. Behaviour is defined by:
- Microsoft: [BITMAPINFOHEADER](https://learn.microsoft.com/en-us/windows/win32/api/wingdi/ns-wingdi-bitmapinfoheader),
  [BITMAPV4HEADER](https://learn.microsoft.com/en-us/windows/win32/api/wingdi/ns-wingdi-bitmapv4header),
  [BITMAPV5HEADER](https://learn.microsoft.com/en-us/windows/win32/api/wingdi/ns-wingdi-bitmapv5header),
  [Bitmap compression](https://learn.microsoft.com/en-us/windows/win32/gdi/bitmap-compression).
- OS/2: [fileformat.info OS/2 BMP](http://www.fileformat.info/format/os2bmp/egff.htm).
- Chromium `third_party/blink/renderer/platform/image-decoders/bmp/bmp_image_reader.cc`
  (read for this sketch at main, 2026-12-08). It is still the decoder for
  BMP entries in ICO files. Standalone BMPs in current Chromium go through
  Skia's Rust codec (`SkBmpRustCodec`, built on the image-rs BMP decoder)
  via `bmp_image_decoder.cc`. Chromium's bmpsuite goldens (Skia Gold,
  `bmp_image_decoder_test.cc`) were made with BMPImageReader, so the
  rules below follow BMPImageReader. The current Chrome output is the test
  oracle (section 8).
- Firefox `image/decoders/nsBMPDecoder.cpp` (gecko-dev master, read
  2026-12-08).
- [bmpsuite](https://entropymine.com/jason/bmpsuite/) by Jason Summers.

## 3. Browser rules

| Topic | Chromium (BMPImageReader) | Firefox | This package |
|---|---|---|---|
| Info header sizes | 12; 40; 52, 56, 108, 124 (masks in header); OS/2 2.x 16-64 in steps of 4, or 42, 46 | 12, 40, 108, 124, OS/2 16-64 | Chromium |
| Bit depths | 1, 4, 8, 24; Windows V3+ also 2, 16, 32 (0 for JPEG/PNG) | 1, 4, 8, 16, 24, 32 | Chromium |
| Compression | RGB, RLE8, RLE4, BITFIELDS, ALPHABITFIELDS, OS/2 RLE24; rejects JPEG, PNG, Huffman 1D | RGB, RLE8, RLE4, BITFIELDS | Chromium, plus JPEG/PNG behind `AllowEmbedded` |
| Size limits | width and height < 65536; INT32_MIN height rejected | width <= 65535; INT_MIN height rejected | `MaxDimension` 65535, plus `MaxPixels` |
| Top-down | negative height, not for OS/2 or ICO | negative height | Chromium |
| Palette | `biClrUsed`, 0 or too large means 2^bpp; cut to the bytes before the pixel data | similar | Chromium |
| Index past palette | opaque black | opaque black (zeroed table) | same |
| RLE skipped pixels (delta, EOL, EOF) | transparent | transparent | same |
| RLE run past end of row | fail, except the tolerated cases in `ProcessRLEData` | clip | Chromium |
| 16/32 bpp without BITFIELDS | 5-5-5 and 8-8-8 | same | same |
| Mask to 8 bits | lookup tables, round(v*255/(2^n-1)); masks over 8 bits keep the top 8 | bit replication | Chromium |
| Overlapping masks | fail | not checked | Chromium |
| Calibrated RGB | x, y from the XYZ endpoints, D65 white, 16.16 gamma | same (qcms) | same, through `icc.NewRGB` (section 6) |
| Embedded ICC (V5) | parsed; offset from the info header | same | same |
| sRGB, Windows, linked, unknown | sRGB; linked ignored | same | same |

### Alpha (Chromium's rules, which this package follows)

1. A V3 (56), V4 or V5 header's alpha mask is honoured with every
   compression. `BI_ALPHABITFIELDS` reads four masks after a 40-byte
   header.
2. With no alpha mask, alpha is ignored. One exception: 32 bpp `BI_RGB`
   inside an ICO (`DIBIcon`) uses 0xff000000.
3. Masks are trimmed to the bit depth (some V4 files claim alpha in bits
   24-31 of 24-bit data).
4. A zero alpha everywhere means opaque. The decoder treats alpha 0 as
   255 until it meets the first non-zero alpha. Then every pixel decoded
   so far becomes transparent black, and decoding continues with real
   alpha (bmpsuite `q/rgb32fakealpha.bmp`). In a prefix decode, rows
   shown opaque can therefore turn transparent later. `DecodePrefix`
   reports the whole valid rectangle as changed when that happens.
5. ICO AND mask: applied only when the colour data has no alpha
   (bit depth below 16, or no alpha mask, or no non-zero alpha seen).
   Where the mask bit is 1 the pixel becomes transparent; XOR inversion
   cannot be shown and is not attempted (both browsers).

## 4. Data model

- `Info` holds the parsed headers after normalisation: positive
  `Height` plus `TopDown`, effective `Masks`, `PaletteSize` after
  truncation, `ColorSpace`/`Calibrated`/`Intent`/`ICC`.
- Pixels are always `*image.NRGBA` (paletted files too), so there is one
  output path and alpha from RLE skips or AND masks needs no type switch.
  Values stay in the file's colour space.
- `Info.Profile()` turns the colour fields into an `*icc.Profile`; the
  caller (or `image/incremental`) converts with
  `icc.NewTransform(p, icc.SRGB(), info.Intent, 0)`.
- `HeaderKind`, `Compression`, `ColorSpace` are typed enums. A zero
  `HeaderKind` is invalid. A zero `DIBKind` is rejected.

## 5. Concurrency and ownership

`Decoder` is a value with options only. Its methods do not modify it,
so one Decoder may be used from many goroutines. Inputs are read, never
written. Returned images and `Info` (including `ICC`, a copy) belong to
the caller.

## 6. Plugging into radlib

- `image` (stdlib): `image.RegisterFormat("bmp", "BM", Decode,
  DecodeConfig)` in `init`, as `image/webp` and `image/avif` do.
- `image/icc`: `icc.Intent` (Info.Intent), `icc.Parse` (embedded
  profiles), `icc.SRGB()`, and for callers `icc.NewTransform` /
  `Transform.Image` / `icc.ToSRGB`.
- `image/jpeg`, `image/png` (stdlib): embedded `BI_JPEG`/`BI_PNG` data,
  only with `AllowEmbedded`.
- `image/jpegmeta`: the limit pattern (`DefaultMaxPixels = 1 << 26`,
  `DecodeMax(r, maxPixels)`, `ErrTooLarge` returned with the Info) is
  copied as is.
- `net/mimesniff`: already sniffs `BM` as `image/bmp`. No change.
- `sys/win32`: has `BitmapInfoHeader` and `BI_RGB` for GDI. No import in
  either direction. A future Windows clipboard reader passes CF_DIB bytes
  to `DecodeDIB(b, DIBClipboard)`.
- `image/ico` calls `DecodeDIB(entry, DIBIcon)`.
- `image/incremental` calls `DecodePrefix`.

**Add-only proposal for image/icc.** `icc` builds RGB profiles from
primaries internally (`newRGB` in `virtual.go`, used by `SRGB()`), but
exports no constructor. Proposed:

```go
// NewRGB returns a matrix/TRC profile with the given white point and
// primaries (CIE xy) and a pure power-law decoding gamma per channel,
// as LittleCMS's cmsCreateRGBProfile with cmsBuildGamma curves.
func NewRGB(white, red, green, blue [2]float64, gamma [3]float64) (*Profile, error)
```

Without it, calibrated-RGB BMPs decode as sRGB, which is a small
visible difference on a rare variant.

## 7. Limits for untrusted input

- Headers: the info header size must be one of the accepted values (at
  most 124). Masks are 12 or 16 bytes. The palette is at most 256
  entries. `DataOffset` must not lie inside the headers (bmpsuite
  `q/pal8offs.bmp` puts it later, which is fine). Offsets are int64;
  every `offset+length` is checked before slicing.
- Pixels: `Width*Height <= MaxPixels` (default 2^26) and each side <=
  65535, checked before allocating. On failure, `ErrTooLarge` comes with
  the Info.
- Bytes read by `Decode`/`DecodeMax` from an `io.Reader` stop at a
  bound worked out from the headers:
  - uncompressed: `DataOffset + stride*Height`;
  - RLE: `DataOffset + 2*W*H + 4*H + 4`. A valid stream needs at most
    2 bytes per pixel plus end-of-line codes. Past this bound, decoding
    stops, and pixels not yet written stay transparent. This caps
    streams of zero-length deltas, which do nothing and could otherwise
    go on for ever.
  - embedded JPEG/PNG: `biSizeImage`, or at most `4*MaxPixels`, and the
    inner decoder's frame size is checked against the header before it
    allocates (jpegmeta.Parse, png.DecodeConfig);
  - the V5 profile: read only if `size <= MaxProfileBytes` (4 MiB) and it
    ends within `MaxProfileBytes` after the pixel data.
- CPU time is O(bytes read + pixels). No step loops without consuming
  input or writing a pixel.

## 8. Conformance and test plan

1. **bmpsuite 2.8** (g/, q/, b/; about 120 files; licence permits
   redistribution) goes in `testdata/bmpsuite`.
   - g/: every file decodes.
   - b/: every file returns an error or the image Chromium shows; none
     panic.
   - q/: every file matches the oracle.
2. **Oracle.** Chromium's expected images are Skia Gold goldens, which
   are not in the source tree. Its test asserts only that g/ decodes.
   So the oracle is generated once and checked in, as other radlib
   packages do with "Chrome oracle" data:
   - a small script loads each bmpsuite file into headless Chrome, draws
     it to a canvas, and saves `getImageData` (unpremultiplied RGBA) as
     PNG, or records "failed";
   - the same run in Firefox gives a second column;
   - tests require pixel equality with Chrome. Firefox differences are
     listed in a table in testdata/README, not asserted.
   The script runs outside the repo; only its output is committed.
   Chromium's test list (`bmp_image_decoder_test.cc`, 89 entries over
   g/q/b) is the minimum set.
3. **Unit tests** for each rule in section 3, built from bytes in Go:
   - palette truncation, index past the palette;
   - RLE delta, EOL and EOF transparency;
   - the zero-alpha switch-over;
   - mask trimming and overlap;
   - INT32_MIN height;
   - 65536 width;
   - calibrated RGB fields;
   - a V5 profile placed after the pixel data.
4. **DecodePrefix**: for every prefix length of every g/ and q/ file,
   - no panic;
   - rows inside `valid` equal the full decode;
   - the final call returns nil and the full image.
5. **Fuzzing**: `FuzzDecode` (DecodeImage, with MaxPixels 1<<16), and
   `FuzzDecodeDIB` for both kinds. Seeds: bmpsuite. The targets assert
   these hold:
   - no panic;
   - bytes read stay within the section 7 bound;
   - allocation stays within `4*MaxPixels + 1 MiB`.
   Run 10 minutes per target before merge, as for other radlib decoders.
6. `go vet`, gofmt, builds on linux/amd64, darwin/arm64 and
   windows/amd64.

## 9. Risks

- Chromium now decodes standalone BMPs with Skia's Rust codec, whose
  rules may differ in detail from BMPImageReader. For example, calibrated
  RGB may not be kept there (the bridge only reads an ICC profile).
  Mitigation: the Chrome oracle in section 8 shows the current behaviour.
  A difference from BMPImageReader becomes an open question for Josh, not
  a silent choice.
- The zero-alpha switch-over makes earlier progressive rows change. This
  is cosmetic, and only for broken 32 bpp files.
- Size: about 1,000 lines plus tests, within the S estimate.

## 10. Open questions

1. **BI_JPEG and BI_PNG.** The task asks for them; neither browser
   decodes them (Chromium fails, Firefox rejects the compression).
   *Recommendation:* implement them behind `AllowEmbedded`, off by
   default. niton matches browsers; toolkit users can opt in.
2. **Chromium-only variants** (52/56-byte headers, 2 bpp,
   ALPHABITFIELDS, RLE24). Firefox rejects them. *Recommendation:*
   accept them, as Chromium does. bmpsuite q/ shows these as images that
   other software also displays.
3. **Mid-stream errors.** Example: an RLE run past the end of the row
   after 100 good rows. `DecodeImage` returns no image (fail closed).
   `DecodePrefix` returns the rows so far with the error.
   *Recommendation:* keep both. What niton shows is decided in
   image/incremental open question 6.
4. **icc.NewRGB** (section 6). *Recommendation:* approve the add-only
   export. It wraps existing code.
5. **Rust codec drift** (section 9). *Recommendation:* the Chrome oracle
   output is authoritative where it differs from BMPImageReader, except
   for crashes and failures in g/.
