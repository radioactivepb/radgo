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
//     a quadrilateral, or else four straight edges) and its perspective is
//     removed, so a print photographed at an angle comes out rectangular;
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
// With Options.Unbend it also straightens folded and curled paper. Paper is
// cut straight and bends as one smooth surface, so the four edges of the
// sheet, as they run in the photo, and the long lines near horizontal and
// vertical drawn on it show how high it stands at each place; the sheet is
// then sampled from the photo once more, as that surface laid flat. The
// edges have to show the bend themselves, and lines have to agree with
// them: curves drawn on flat paper stay as they are. Result.Unbent tells
// that the sheet was straightened, Result.LooksBent that it looks bent but
// was left as it is.
//
// A scan or a tightly cropped photo, where no paper edge is visible, is
// only flattened, deskewed and thresholded.
//
//	res, err := docscan.Process(img, nil)
//	if err != nil { ... }
//	png.Encode(w, res.Ink) // 0 = ink, 255 = paper
//
// Coordinates are in pixels; pixel (x, y) covers the square from (x, y)
// to (x+1, y+1). Result.ToInput maps output positions back to the input
// image; Result.Homography is the same mapping as a matrix, but for a sheet
// that was straightened.
//
// # Status
//
// Experimental: EXPERIMENTAL, WORK IN PROGRESS. Tuned on synthetic photos
// of line drawings; not yet checked against a corpus of real phone
// photos. Page detection works on a downscaled copy: thresholds and the
// largest bright region, then, where no threshold separates the paper from
// the desk (a light desk, uneven light) or the sheet is turned far from
// the photo's directions, the strongest straight edges around the middle
// of the photo. The paper must be brighter than what lies next to it.
// Each outline is checked: every side must run along a sharp
// dark-to-bright edge for most of its length, and an outline put together
// from straight edges must pass more checks. The aim is no page
// (PageFound false) rather than a wrong outline, but objects as bright as
// the paper that touch it can still be taken in with it. A sheet cut off
// by the photo's edge gives an outline along that edge on a dark desk, and
// otherwise no page; FindSheet can return it in both cases and tells the
// sides that are cut. Its tests use drawn
// images only.
// tools/synth_photo.py (a Python helper, not used by the Go code) renders the synthetic photos
// and scans it was tuned on.
//
// # Known issues
//
//   - Anything bright with four straight sides can be taken for the sheet:
//     a window pane, a table top. On a light desk a long line of the
//     drawing can be taken for a side, when a threshold already gives four
//     sides that way. An outline that reaches the photo's edge, as most
//     wrong ones of a scan do, is checked for that.
//   - Something as bright as the paper that touches the sheet can become
//     part of the outline, and two sheets pushed together with hardly a
//     gap can be taken for one.
//   - On a light desk, a large rectangle inside the sheet that is lighter
//     than the paper around it, such as a white label on cream paper, can
//     be taken for the sheet: it looks like a sheet on a mat.
//   - Sheets turned more than about 20 degrees that also run out of the
//     photo are often not found.
//   - Options.Unbend needs the paper's edges against a clearly darker desk,
//     and long lines on the paper: a sheet with none or one, a page of
//     text, or a sheet over 8 times as long as wide stays bent, as does one
//     whose edges lie more than 2% of its length off the straight lines
//     between its corners. LooksBent tells of the plainer cases only, and
//     can miss even a high crease.
//   - Steep creases are taken out in part only. In the tests, lines on a
//     sheet 1300 pixels wide that wander by 4 to 10 pixels are left with 0.5
//     to 3, but a crease that moves them 17 pixels leaves 7; where one is so
//     steep that the paper's edge is lost there, lines can come out up to
//     half as much more bent than they were, and ToInput up to twice as
//     far off, although Unbent is set.
//   - On bent paper a long line that is drawn curved by up to about 0.2% of
//     the sheet's length can come out straight, and a drawing that
//     lies turned on the paper by a fraction of a degree is made level by
//     bending it, not by Skew.
//   - Unbend was tuned with sheets of line drawings folded or curled by a
//     few millimetres to about a centimetre. It adds about a third of a
//     second and one or two more passes over the image: Process took 2 to 5
//     times as long in tests, small photos the most.
//   - Process takes no context and cannot be cancelled.
//   - Peak memory is several times the input's pixel count (about 7
//     bytes per pixel measured on a 16-megapixel image, so roughly 1 GB
//     at the default DefaultMaxPixels limit); lower Options.MaxPixels
//     for untrusted input on small machines. A negative MaxPixels
//     removes the limit, for trusted input only.
package docscan
