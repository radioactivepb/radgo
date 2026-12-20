// Package ocr reads printed text from images.
//
// EXPERIMENTAL, WORK IN PROGRESS: the builtin engine is unimplemented in
// practice, because no character model has been trained yet:
// [NewBuiltin] always returns [ErrModel]. The Windows engine has not been
// run on Windows. See Status below.
//
// Two engines implement the Engine interface:
//
//   - Builtin is a pure-Go recognizer meant to carry an embedded
//     character model (a small convolutional network) trained on
//     sans-serif and single-stroke CAD lettering in Latin letters,
//     digits and common technical symbols (° ± Ω µ Ø). It would need no
//     files and run everywhere. It expects dark text on a light
//     background with even lighting (see image/docscan) and reads
//     horizontal lines; rotate the image for vertical text.
//
//   - Windows uses the Windows.Media.Ocr engine built into Windows 10
//     and 11, called through WinRT without cgo. It needs an installed
//     OCR language (Settings, Time and language, Language). On other
//     systems NewWindows returns ErrUnsupported.
//
// Usage:
//
//	eng, err := ocr.NewWindows(nil)
//	if err != nil { ... }
//	lines, err := eng.Recognize(ctx, img)
//	for _, l := range lines {
//		fmt.Println(l.Text(), l.Bounds)
//	}
//
// Positions are in pixels of the input image.
//
// # Finding text
//
// FindText finds the blocks and lines of text in a drawing, horizontal
// and vertical, without reading them, so they can be cropped for any
// Engine (the Windows one included):
//
//	blocks, err := ocr.FindText(ctx, img, nil)
//	sub := img.(interface { // *image.Gray, *image.RGBA and most others
//		SubImage(image.Rectangle) image.Image
//	})
//	for _, b := range blocks {
//		crop := sub.SubImage(b.Bounds) // turn Vertical crops upright first
//		lines, err := eng.Recognize(ctx, crop)
//		...
//	}
//
// Line finding is bounded: Options.MaxWork (DefaultMaxWork) caps the
// comparisons between ink shapes and lines, and FindText and
// Builtin.Recognize return ErrWorkBudget past it.
//
// # Status
//
// Experimental: EXPERIMENTAL, WORK IN PROGRESS. Builtin has no trained
// model, so NewBuiltin returns ErrModel until one is added; the line
// finding, character splitting and network code around it have only been
// checked on synthetic photos of electrical drawings. It does not read
// handwriting, joined scripts or non-Latin text. Windows has not been
// run on Windows yet. Its tests cover the error paths, the no-model
// state, and the Builtin pipeline run with an untrained all-zero
// stand-in network (so they check that it runs safely, not what it
// reads). FindText has been tested on synthetic drawings only.
//
// # Known issues
//
//   - Builtin is unreachable today: NewBuiltin returns ErrModel until a
//     trained model is added.
//   - Builtin.Recognize checks ctx during line finding and between
//     text lines, not within a line.
//   - FindText cannot tell which way vertical text reads (up or down).
//     A shape that fits a horizontal and a vertical line goes with the
//     line whose shapes are taller across it (median), so text set in
//     characters as wide as they are tall or wider (a column of W, M or
//     wide symbols) can come out in the wrong direction.
//   - The Windows engine has never been run on Windows.
//   - The licences of the fonts used for training are an open question
//     to settle before any model is merged.
//
// The Python scripts in tools/train generate training samples and
// train the model (they need numpy, scipy, Pillow and PyTorch, and font
// files given on the command line). They are training aids only; the Go
// code does not use them.
package ocr
