// Package bmp decodes Windows and OS/2 bitmap files (BMP) and headerless
// device-independent bitmaps (DIBs, as found inside ICO and CUR files and
// on the Windows clipboard) the way Chromium and Firefox display them.
//
// EXPERIMENTAL, WORK IN PROGRESS: unimplemented API sketch; function bodies panic or return an error until built, so do not use it in applications.
//
// Supported: every info header size browsers accept (OS/2 1.x 12 bytes,
// OS/2 2.x 16 to 64 bytes, BITMAPINFOHEADER 40, the 52- and 56-byte
// variants with masks in the header, V4 108 and V5 124), bit depths 1, 2,
// 4, 8, 16, 24 and 32, BI_RGB, BI_BITFIELDS and BI_ALPHABITFIELDS masks of
// any width, RLE4, RLE8 and OS/2 RLE24, top-down and bottom-up rows, and
// the colour-space fields of V4 and V5 headers (calibrated RGB, sRGB and
// embedded ICC profiles, reported in [Info] for image/icc).
//
// Browser rules this package follows, with the reason each one exists, are
// listed in DESIGN.md. The ones callers notice most:
//   - alpha in a 32-bit BITMAPINFOHEADER file is ignored outside ICO files,
//     and an alpha channel that is zero everywhere is treated as opaque;
//   - pixels that RLE skips (delta, early end of line or end of bitmap)
//     are transparent, and palette indexes past the table are opaque black;
//   - width and height are each at most 65535;
//   - BI_JPEG and BI_PNG, which neither browser decodes, are rejected
//     unless [Decoder].AllowEmbedded is set.
//
// Decode is meant to register with the standard image package under the
// name "bmp". Not registered with image.RegisterFormat until the decoder is
// implemented.
//
// Decoded images are as stored: no colour conversion is applied. Pass
// [Info.Profile] to image/icc to convert to sRGB, as browsers do.
//
// Experimental: API sketch for review. Function bodies panic; DESIGN.md is
// the specification of intent. Nothing imports this package yet.
package bmp
