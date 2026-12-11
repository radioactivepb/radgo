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
//     replace it with a known paper size; a sheet tilted about one axis
//     only cannot fix the camera's focal length, so a typical phone lens
//     is assumed there (Options.FocalLength35mm overrides it, for
//     example from EXIF);
//   - uneven lighting and shadows are flattened by dividing by a smooth
//     estimate of the paper's brightness;
//   - the remaining small rotation (skew) is measured on the ink and
//     removed in the same resampling step;
//   - ink is separated from paper by a local test: the paper level is
//     the image's median brightness, and a pixel is ink when the
//     darkest pixel near it is clearly darker than the paper (by at
//     least 30 levels, more on noisy images) and the pixel itself is
//     at or below halfway between the paper and that darkest pixel.
//     Cutting each stroke halfway down its own profile keeps faint thin
//     text and heavy dark lines at their true widths. Options.Threshold
//     replaces this with one global threshold. Ink specks of a few
//     pixels are then removed.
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
// photos. Page detection (thresholds on a downscaled copy, then the
// largest bright region) needs the paper to be brighter than what
// surrounds it. Each outline is checked: every side must run along a
// sharp dark-to-bright edge for most of its length, so an object nearly
// as bright as the paper touching the sheet, or a shadow across it, gives
// no page (PageFound false) rather than a wrong outline. A sheet cut off
// by the photo's edge still gives an outline along that edge. Its tests use drawn images only.
// tools/synth_photo.py (a Python helper, not used by the Go code) renders the synthetic photos
// and scans it was tuned on.
//
// # Known issues
//
//   - Process takes no context and cannot be cancelled.
//   - Peak memory is several times the input's pixel count (about 7
//     bytes per pixel measured on a 16-megapixel image, so roughly 1 GB
//     at the default DefaultMaxPixels limit); lower Options.MaxPixels
//     for untrusted input on small machines. A negative MaxPixels
//     removes the limit, for trusted input only.
package docscan
