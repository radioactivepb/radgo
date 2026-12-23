// Package bmp decodes and encodes Windows and OS/2 bitmap files (BMP) and
// headerless device-independent bitmaps (DIBs, as found inside ICO and
// CUR files and on the Windows clipboard as CF_DIB and CF_DIBV5), the way
// Chromium and Firefox display them.
//
//	m, err := bmp.Decode(r) // or image.Decode with this package imported
//	...
//	err = bmp.Encode(w, m)
//
// Importing the package registers it with the standard image package
// under the name "bmp" (magic "BM"), so image.Decode and
// image.DecodeConfig read BMP files.
//
// Decoded: every info header size browsers accept (OS/2 1.x 12 bytes,
// OS/2 2.x 16 to 64 bytes, BITMAPINFOHEADER 40, the 52- and 56-byte
// variants with masks in the header, V4 108 and V5 124), bit depths 1, 2,
// 4, 8, 16, 24 and 32, BI_RGB, BI_BITFIELDS and BI_ALPHABITFIELDS masks of
// any width, RLE4, RLE8 and OS/2 RLE24, top-down and bottom-up rows, and
// the colour-space fields of V4 and V5 headers (calibrated RGB, sRGB and
// embedded ICC profiles, reported in [Info] for image/icc). Decoded images
// are always *image.NRGBA.
//
// Encoded ([Encode], [EncodeDIB]): 24-bit BI_RGB for opaque images,
// 32-bit BITMAPV5HEADER with an alpha mask otherwise.
//
// Browser rules this package follows, with the reason each one exists, are
// listed in DESIGN.md. The ones callers notice most:
//   - alpha in a 32-bit BITMAPINFOHEADER file is ignored outside ICO files,
//     and an alpha channel that is zero everywhere is treated as opaque;
//   - pixels that RLE skips (delta, early end of line or end of bitmap)
//     are transparent, and palette indexes past the table are opaque black;
//   - a file cut short decodes, with the missing rows transparent;
//   - width and height are each at most 65535;
//   - BI_JPEG and BI_PNG, which neither browser decodes, are rejected
//     unless [Decoder].AllowEmbedded is set.
//
// Decoded images are as stored: no colour conversion is applied. Pass
// [Info.Profile] to image/icc to convert to sRGB, as browsers do.
//
// Not supported: OS/2 Huffman 1D (ErrUnsupported), OS/2 bitmap arrays and
// icon or pointer files ("BA", "IC", "CI", "CP", "PT"; ErrFormat), 64 bpp
// files, linked profiles (never opened; treated as sRGB). RLE runs that
// pass the end of a row are cut at the row's end, as Firefox does.
//
// # Limits
//
//   - [DefaultMaxPixels]: width times height at most 2^26 (256 MiB as
//     NRGBA), checked from the headers before anything is allocated;
//     [Decoder].MaxPixels or [DecodeMax] change it (zero is the default,
//     a negative value no limit). Over it, ErrTooLarge is returned with
//     the Info.
//   - [MaxDimension]: width and height each at most 65535, whatever
//     MaxPixels says.
//   - [MaxProfileBytes]: an embedded V5 profile over 4 MiB is ignored.
//   - [Decode] and [DecodeMax] read from an io.Reader only the bytes the
//     headers bound: the headers, the colour table and the pixel data
//     (stride times height uncompressed; 2 bytes per pixel plus 4 per row
//     for RLE4 and RLE8, 4 per pixel for RLE24), plus a V5 profile within
//     MaxProfileBytes after it. Pixel data that starts more than about
//     4 MiB into the file is refused with ErrTooLarge by them (not by
//     DecodeImage, which is handed all the bytes).
//   - Time is linear in the bytes read plus the pixels; every RLE step
//     consumes input.
//
// # Concurrency
//
// A Decoder is not changed by its methods and may be used from many
// goroutines at once. Package functions are safe for concurrent use.
// Returned images and Info values (including Info.ICC, a copy) belong to
// the caller.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"). Checked against files written by
// Pillow and ImageMagick and against hand-built headers for each browser
// rule, not yet against bmpsuite or a browser oracle (DESIGN.md section
// 8).
package bmp
