// Package tiff reads and writes TIFF images (TIFF 6.0 baseline plus the
// common extensions): every page of a file, strips and tiles, the usual
// compressions, and samples of 1, 2, 4, 8 and 16 bits.
//
//	f, err := new(tiff.Decoder).Open(file, size) // an io.ReaderAt
//	...
//	for i := range f.Pages {
//		img, err := f.Decode(i)
//		...
//	}
//	err = tiff.Encode(w, img, &tiff.Options{Compression: tiff.CompressionLZW, Predictor: true})
//
// Importing the package registers it with the standard image package
// under the name "tiff" (both byte orders), so image.Decode reads the
// first page of a TIFF file.
//
// Decoded: strips and tiles; no compression, PackBits, LZW (with the
// horizontal predictor), Deflate (8 and the old 32946), JPEG
// (compression 7, TIFF Technical Note 2, through the standard library's
// image/jpeg) and CCITT fax (compressions 2, 3 and 4: one-dimensional,
// Group 3 with 1D or 2D rows, and Group 4) for bilevel pages; chunky and planar layouts; FillOrder 2; bilevel and grey
// (WhiteIsZero or BlackIsZero; 1, 2, 4, 8, 16 bits), palette (1 to 8
// bits), RGB and CMYK (8 or 16 bits), with associated or unassociated
// alpha. A page with no PhotometricInterpretation tag is read as libtiff
// reads it: RGB with three colour samples, otherwise grey (WhiteIsZero
// for CCITT, BlackIsZero for the rest). The image type follows the page: *image.Gray (1 to 8 bits,
// scaled), *image.Gray16, *image.Paletted, *image.RGBA (no alpha, or
// associated alpha), *image.NRGBA (unassociated alpha, including grey
// with alpha), *image.RGBA64 and *image.NRGBA64 for 16 bits, and
// *image.CMYK (16-bit CMYK is rounded to 8 bits: the standard library has
// no 16-bit CMYK type). JPEG pages (8 bits) give *image.Gray, *image.RGBA,
// *image.NRGBA or *image.CMYK. Their colour space is the one the
// PhotometricInterpretation tag names, whatever the JPEG stream's own
// markers say, as in libtiff. Subsampled chroma is upsampled as
// image/jpeg does it, by repeating samples; libjpeg smooths them, so
// colours at sharp edges differ from what libtiff shows.
//
// Pixels are returned as stored: the Orientation tag is not applied
// (Page.Orientation has it, for Orient in image/exif). A fourth sample of
// an RGB page with no ExtraSamples tag is ignored; TIFF does not say what
// it is.
//
// Encoded ([Encode]): one page in strips, uncompressed, LZW or Deflate,
// optionally with the predictor, in the layout of the image's type (see
// Encode).
//
// Metadata: [File.ICC] and [File.XMP] read a page's ICC profile and XMP
// packet when asked for (Open records only where they are). For EXIF,
// pass the file's bytes to image/exif's Parse: a TIFF file is the TIFF
// structure it reads, and IFD0's EXIF and GPS IFDs are found from there.
// Colours are returned as stored; convert with image/icc and File.ICC.
//
// Runs of no pixels in CCITT data, which the standard does not have but
// some writers make, are read as libtiff reads them. A damaged Group 3 row repeats the row above it (a row that
// damage made too long is cut), and rows
// that are missing at the end are white where 0 is white. Other damage is
// ErrFormat.
//
// Not supported (ErrUnsupported): BigTIFF, old-style JPEG (compression
// 6), other compressions (LZMA, Zstandard, WebP, JBIG, ThunderScan,
// SGILog and the rest), the uncompressed mode of CCITT data, old-style
// (pre-5.0) LZW, floating-point and signed samples, other sample sizes
// (such as 10, 12, 14, 24 or 32 bits, or 2 and 4 bits of RGB), mixed bit
// depths, YCbCr without JPEG, CIELab, planar JPEG, lossless or 12-bit
// JPEG, and writing tiles, several pages, JPEG, CCITT or PackBits.
//
// image/jpeg fails on some valid JPEGs with a scan of one component that is
// sampled more than once per MCU: those with restart markers in it, such as
// progressive ones with 4:2:0 chroma, and some with a component sampled 2
// where another is sampled 4. A strip or tile like that is rewritten, without
// loss, as a single scan without restart markers, and decoded then. That needs
// sampling factors that fit one scan (a sum of h*v of at most 10); a valid one
// with larger factors, such as 2x2 for all three components, is still
// ErrFormat.
//
// # Limits
//
//   - [DefaultMaxPixels]: each page at most 2^26 pixels, checked before
//     its pixel buffer is allocated; [Decoder].MaxPixels changes it (zero
//     is the default, a negative value no limit). Also bounded by it: one
//     strip or tile (at most MaxPixels pixels, and its buffers at most 8
//     bytes per MaxPixels pixel in all, the size of an RGBA64 page at the
//     limit; a page whose single strip holds more than 8 bytes a pixel
//     needs a larger MaxPixels), and the total decompression work for a
//     page (at most 4 times the bytes of a page at the limit), so
//     overhanging tiles cannot multiply the work. For JPEG pages the work
//     counts each strip or tile's decoded samples as well as its stored
//     bytes, both once more if it has to be rewritten (see above), and
//     its pixels for each scan after the 16th. Bounds derived from
//     MaxPixels saturate instead of wrapping.
//   - [DefaultMaxPages]: the IFD chain at most 1024 long; [Decoder].MaxPages
//     changes it (a negative value: no limit). A chain that loops is
//     ErrFormat.
//   - At most 4096 entries per IFD and 2^20 strips or tiles per page.
//     Setting up a decoder for each counts too: a JPEG strip or tile as
//     32 KiB, a Deflate or LZW one as 4 KiB. A page where that is more
//     than its decompression work bound plus 1 GiB is ErrTooLarge, so with
//     the default limits a page has at most about 40,000 JPEG or 320,000
//     Deflate or LZW strips or tiles for grey and more for colour.
//   - Decompression stops at each strip or tile's expected size, so LZW,
//     Deflate and PackBits bombs cannot expand past it; at most twice that
//     size plus 4 KiB of stored data is read per strip or tile (for
//     CCITT six times, plus 8 bytes a row), and at
//     most twice the page's decoded bytes plus the file's size for the
//     whole page, so strips that share their data cannot multiply the
//     reading (ErrTooLarge).
//   - CCITT rows are at most 2^17 pixels wide, and the strips or tiles of
//     a CCITT page hold at most 4*MaxPixels + 2^20 pixels in all
//     (ErrTooLarge).
//   - [Decode] and [DecodeConfig] given a plain io.Reader (not an
//     io.ReaderAt and io.Seeker) read it into memory, at most
//     8*DefaultMaxPixels + 16 MiB bytes; past that, ErrTooLarge. They
//     buffer the whole stream even for DecodeConfig.
//   - Open keeps no metadata values, so its memory does not grow with
//     what the pages point at. File.ICC and File.XMP read at most 16 MiB
//     (ErrTooLarge past that), into a new slice each call.
//   - JPEGTables over 64 KiB are ErrTooLarge. The value is parsed once
//     per page and only its DQT and DHT segments (at most about 2.7 KiB)
//     go to image/jpeg with each strip or tile; the bytes image/jpeg
//     parses count against the page's decompression work bound.
//
// # Concurrency
//
// A Decoder is not changed by its methods. A File may be used from many
// goroutines when its io.ReaderAt may (an *os.File or *bytes.Reader may).
// Returned images belong to the caller.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
//
// Checked against libtiff 4.5.1, called directly, on its own test images,
// its picture set (libtiff-pics) and Pillow 13's test files, and on
// rewrites of libtiff's images by tiffcp into the layouts and
// compressions read here. Every page decoded has libtiff's samples, but
// for JPEG (IDCT rounding, and the upsampling above) and for a damaged
// file that libtiff gives up on, which is read as far as it goes. libtiff
// reads what Encode writes, from each of those pages, with the same
// samples.
package tiff
