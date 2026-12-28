// Package jpx decodes JPEG 2000 pictures (ITU-T T.800, ISO/IEC 15444-1):
// JP2 files and bare codestreams, as archives, maps, medical pictures and
// the JPXDecode images of PDF files have them.
//
// [Decode] gives the samples at the depth at which they are stored, and
// [Picture.Image] turns them into an image.Image:
//
//	p, err := jpx.Decode(ctx, data, nil)
//	if p == nil {
//		return err // with a picture, err says that a part of it is missing
//	}
//	img, err := p.Image()
//
// [DecodeConfig] reads only the size and the channels. The JPXDecode images
// of a PDF are decoded by doc/pdf's Reader.DecodeImage, which uses this
// package. It does not register with the image package.
//
// Decoded: all of part 1 that concerns pixels. Both wavelet filters and
// colour transforms, every code-block style, all five progression orders and
// changes between them, tiles and tile-parts, layers, precincts, regions of
// interest, subsampled and signed components, packet headers kept apart from
// their packets (PPM and PPT); of the JP2 file the palette, the channel
// definitions (order of the colours, opacity, premultiplied opacity) and the
// colour spaces grey, sRGB, sYCC and, from part 2, CMYK.
//
// Not supported (ErrUnsupported): the extensions of part 2, high-throughput
// blocks (part 15), more than 64 components, components of more than 24 bits,
// and blocks of more than 31 bit-planes. Samples of more than 16 bits are
// rounded to 16. Other colour spaces, such as CIELab, are reported as
// SpaceOther with their samples as stored. ICC profiles are returned, not
// applied. An opacity that belongs to one colour alone is left out. There is
// no encoder.
//
// # Limits
//
//   - [DefaultMaxPixels]: a picture of at most 2^26 pixels, checked before
//     its memory is taken; Options.MaxPixels changes it.
//   - [DefaultMaxMemory]: 2 GiB besides the data, 1 GiB on 32-bit systems;
//     Options.MaxMemory changes it. A picture of one tile takes a byte (two
//     above 8 bits) for each sample of the result and five more for each
//     sample of a component; the components of a tile without a colour
//     transform are decoded one after another. Options.MaxShrink gives a
//     picture that needs more memory at half its size, a quarter and so on.
//   - Time: Options.MaxWork, by default [DefaultMaxWorkPerSample] steps
//     for each sample of the picture, plus 1024 for each byte of data and 2^20. A step is
//     one sample in one coding pass; a scan takes 10 to 30 for each sample.
//
// Data that needs more of any is ErrTooLarge.
//
// # Concurrency
//
// Decode may be called from many goroutines. It uses up to GOMAXPROCS
// goroutines of its own, which have ended when it returns. The returned
// picture belongs to the caller, and the data is not kept.
//
// # Status
//
// Experimental: new in 1.3; may change in any release (API.md, "Stability
// and experimental packages").
//
// Written from the text of ITU-T T.800, first for the scans that RadTrace
// reads. The tests' pictures were written by OpenJPEG with different
// settings and come out as they went in.
package jpx
