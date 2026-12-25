// Package ocr reads printed text from images.
//
// EXPERIMENTAL, WORK IN PROGRESS: the only engine is the one built into
// Windows, which has so far only been tried on drawn text. See Status below.
//
// Engine is the interface to a text recognizer. NewWindows gives the one
// that implements it here: the Windows.Media.Ocr engine built into
// Windows 10 and 11, called through WinRT without cgo. It needs an
// installed OCR language (Settings, Time and language, Language). On
// other systems NewWindows returns ErrUnsupported. There is no engine in
// pure Go yet, because no character model has been trained.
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
// Engine (the Windows one included). It runs on every system:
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
// comparisons between ink shapes and lines, and FindText returns
// ErrWorkBudget past it.
//
// # Status
//
// Experimental: EXPERIMENTAL, WORK IN PROGRESS. The Windows engine has
// run on a Windows 11 PC on two drawn lines of large text, which it read
// correctly. FindText has been tested on synthetic drawings only.
//
// The package holds the unfinished parts of a pure-Go engine (line
// reading, character splitting and a small convolutional network), meant
// for sans-serif and single-stroke CAD lettering. No model has been
// trained, so it is not part of the API. The tests run it with an
// all-zero stand-in network, so they check that it runs safely, not what
// it reads.
//
// # Known issues
//
//   - FindText cannot tell which way vertical text reads (up or down).
//     A shape that fits a horizontal and a vertical line goes with the
//     line whose shapes are taller across it (median), so text set in
//     characters as wide as they are tall or wider (a column of W, M or
//     wide symbols) can come out in the wrong direction.
//   - The Windows engine has not been tried on scans or photographs.
//   - The licences of the fonts used for training are an open question
//     to settle before any model is merged.
//
// The Python scripts in tools/train generate training samples and
// train the model (they need numpy, scipy, Pillow and PyTorch, and font
// files given on the command line). They are training aids only; the Go
// code does not use them.
package ocr
