// Package ico decodes Windows icon (ICO) and cursor (CUR) files: the
// directory, entries stored as BMP (DIB with AND mask) or PNG, cursor hot
// spots, and the choice of entry for a size and device pixel ratio.
//
// EXPERIMENTAL, WORK IN PROGRESS: unimplemented API sketch; function
// bodies panic or return an error until built, so do not use it in
// applications.
//
// BMP entries are decoded by image/bmp with bmp.DIBIcon rules; PNG entries
// by the standard library's image/png. Both follow Chromium where the
// browsers differ (see DESIGN.md).
//
// Entry choice:
//   - [Largest] is what an <img> or CSS image shows (Chromium: largest
//     area, then highest bit depth) and what image.Decode returns;
//   - [Select] is how Chromium picks a favicon frame for a pixel size,
//     and [PixelSize] turns a CSS size and devicePixelRatio into that
//     pixel size.
//
// Decode is meant to register with the standard image package under the
// name "ico" for both ICO and CUR magic numbers. Not registered with
// image.RegisterFormat until the decoder is implemented.
//
// Experimental: API sketch for review. Function bodies panic; DESIGN.md is
// the specification of intent. Nothing imports this package yet.
package ico
