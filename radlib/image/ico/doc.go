// Package ico decodes and encodes Windows icon (ICO) and cursor (CUR)
// files: the directory, entries stored as BMP (DIB with AND mask) or PNG,
// cursor hot spots, and the choice of entry for a size and device pixel
// ratio.
//
//	info, err := new(ico.Decoder).Parse(data)
//	...
//	i, _ := ico.Select(info.Entries, ico.PixelSize(16, scale))
//	img, err := new(ico.Decoder).DecodeEntry(data, i)
//
// Importing the package registers it with the standard image package
// under the name "ico", for both the ICO and the CUR magic numbers;
// image.Decode returns the [Largest] entry.
//
// BMP entries are decoded by image/bmp with bmp.DIBIcon rules; PNG entries
// by the standard library's image/png, converted to *image.NRGBA (16-bit
// samples rounded). Both follow Chromium where the browsers differ (see
// DESIGN.md), except that a directory size of 0 accepts an entry of any
// size, as Firefox does.
//
// Entry choice:
//   - [Largest] is what an <img> or CSS image shows (Chromium: largest
//     area, then highest bit depth) and what image.Decode returns;
//   - [Select] is how Chromium picks a favicon frame for a pixel size,
//     and [PixelSize] turns a CSS size and devicePixelRatio into that
//     pixel size.
//
// [Encode] and [EncodeCursor] write multi-size files: 256-pixel entries
// as PNG, smaller ones as 32-bit BMP with alpha and an AND mask.
//
// Not supported: animated cursors (.ani), and a PNG entry's colour
// profile (the pixels are returned as stored).
//
// # Limits
//
//   - [DefaultMaxEntries]: at most 4096 directory entries (64 KiB of
//     directory); more is ErrTooLarge, not a cut list. [Decoder].MaxEntries
//     changes it (zero is the default, a negative value no limit).
//   - [DefaultMaxPixels]: one decoded entry at most 2^24 pixels, checked
//     on the DIB header or the PNG header before pixels are allocated;
//     [Decoder].MaxPixels or [DecodeMax] change it (zero is the default,
//     a negative value no limit). A DIB entry whose header disagrees with
//     the directory's size is ErrFormat before its pixels are allocated.
//   - [Decode] and [DecodeMax] read the directory, then only the chosen
//     entry: one of more than 4*MaxPixels + 1 MiB bytes, or starting more
//     than 64 MiB into the stream, is refused with ErrTooLarge first.
//   - Only the entry asked for is decoded.
//
// # Concurrency
//
// A Decoder holds options only and may be used from many goroutines.
// Largest, Select and PixelSize are pure functions. Results belong to the
// caller.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"). Checked against icons written by
// Pillow 13 and ImageMagick 6.9 (decoded by Pillow) and Chromium's favicon
// scoring rules, not yet against real-world icon sets or a browser oracle
// (DESIGN.md section 8).
package ico
