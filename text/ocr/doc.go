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
// reads).
//
// # Known issues
//
//   - Builtin is unreachable today: NewBuiltin returns ErrModel until a
//     trained model is added.
//   - Builtin.Recognize checks ctx only between text lines, not inside
//     line finding or within a line.
//   - findLines can be quadratic in the number of components; a budget
//     must be added before a model lands.
//   - The Windows engine has never been run on Windows.
//   - The licences of the fonts used for training are an open question
//     to settle before any model is merged.
//
// The Python scripts in tools/train generate training samples and
// train the model (they need numpy, scipy, Pillow and PyTorch, and font
// files given on the command line). They are training aids only; the Go
// code does not use them.
package ocr
