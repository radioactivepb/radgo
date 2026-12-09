// Package docscan turns a photo or scan of a paper document into a clean,
// flat, upright grayscale image and a black-and-white ink image, ready
// for vectorizing or text recognition.
//
// EXPERIMENTAL, WORK IN PROGRESS: tuned on synthetic photos only, and the
// API may change; see Status below.
//
// Process runs the whole chain:
//
//   - the sheet of paper is found (the largest bright region, fitted with
//     a quadrilateral) and its perspective is removed, so a print
//     photographed at an angle comes out rectangular;
//   - the sheet's true width-to-height ratio is estimated from the
//     perspective (Zhang and He's whiteboard method), and callers may
//     replace it with a known paper size;
//   - uneven lighting and shadows are flattened by dividing by a smooth
//     estimate of the paper's brightness;
//   - the remaining small rotation (skew) is measured on the ink and
//     removed in the same resampling step;
//   - ink is separated from paper with a hysteresis threshold, which
//     keeps faint parts of lines that touch dark parts, and specks are
//     removed.
//
// A scan or a tightly cropped photo, where no paper edge is visible, is
// only flattened, deskewed and thresholded.
//
//	res, err := docscan.Process(img, nil)
//	if err != nil { ... }
//	png.Encode(w, res.Ink) // 0 = ink, 255 = paper
//
// Coordinates are in pixels; pixel (x, y) covers the square from (x, y)
// to (x+1, y+1). Result.Homography maps output pixels back to the input
// image.
//
// # Status
//
// Experimental: EXPERIMENTAL, WORK IN PROGRESS. Tuned on synthetic photos
// of line drawings; not yet checked against a corpus of real phone
// photos. Page detection needs the paper to be brighter than what
// surrounds it. Its tests are smoke tests on drawn images only.
// tools/synth_photo.py (a Python helper, not used by the Go code) renders the synthetic photos
// and scans it was tuned on.
package docscan
