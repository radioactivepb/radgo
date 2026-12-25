// Package render draws a CAD drawing: a [drawing.Drawing], as cad/dxf and
// cad/dwg read it, or one of its sheets, on a [gfx.Canvas]. That gives a
// preview in a window, a PNG, an SVG or a page of a PDF from the same code.
//
// Use it to show a drawing or to print one. It doesn't edit or measure one,
// and what the drawing model lacks it can't draw: hatch patterns, pictures,
// 3D, and the several viewports of one sheet. Read a file with
// ReadOptions.Expand, which cad/dxf and cad/dwg both have, or its blocks,
// dimensions and the like are missing in the picture too.
//
// # Quick start
//
// [Image] makes a picture, which is an image.Image:
//
//	img, err := render.Image(ctx, d, &render.Options{Width: 1600})
//	if err != nil {
//		return err
//	}
//	err = png.Encode(f, img)
//
// [WriteSVG] writes an SVG, and [Draw] paints on any canvas, such as that of a
// radui window or a page of radui/gfx/pdfcanvas. For a PDF give the size, as
// the canvas has a transform, and the resolution of that size:
//
//	c := pdfcanvas.NewDocument(w).NewCanvas(w.NewPage(pdf.A4), nil)
//	c.Scale(c.Resolution(), c.Resolution()) // now in points
//	err := render.Draw(ctx, c, d, &render.Options{Width: pdf.A4.Width, Height: pdf.A4.Height, DPI: 72})
//
// To let a user move around in a drawing, get a [View] from [Fit] once, change
// it with its Pan and Zoom, and give it to Draw in Options.View.
//
// # What it looks like
//
//   - Entities are drawn in their order, on the layers that are neither off nor
//     frozen. Options.Plot leaves out those that are not plotted too, and
//     Options.Show takes the choice over.
//   - Colours, lineweights and linetypes that are ByLayer come from the layer.
//     ByBlock ones are those of an entity in no block: index 7, the default
//     weight and a solid line. Index 7 is black or white, whichever the
//     background is not.
//   - Lines are as wide as their lineweight, 0.25 mm where they have none, and
//     at least a pixel. In the model that is by Options.DPI and doesn't change
//     with the zoom; on a sheet it is to the scale of the paper.
//   - Dashes are laid out as AutoCAD does: each line, and each segment of a
//     polyline, begins and ends in a dash and is solid if too short for its
//     pattern. A pattern of less than three pixels is drawn solid. The scale
//     of linetypes that a file has isn't in the drawing model: see
//     Options.LinetypeScale.
//   - Text is drawn as shapes, in the font of its style if that is installed
//     and in one like it if not, so its width can differ from that in the CAD
//     program. Capitals are as high as the text. Styles with an SHX font get
//     the package's stroke font, which has ASCII and a few signs; other
//     characters come from an installed font. See [Fonts]. A text with no
//     height isn't drawn, unless it is fitted to two points. Text less than one
//     and a half pixels high is a grey bar.
//
// # Untrusted drawings
//
// A drawing can hold any numbers. Memory is bounded: by the size of the
// picture, and by the longest entity. Time is bounded too. What is out of the
// view is cut off, and after some four million dashes the rest of the lines
// are solid. Painting has an allowance of a few seconds, which grows with the
// picture and the number of entities and their points: a small file can stand
// for so many lines on top of each other that they would take many minutes.
// What goes beyond it is left out, and so is, after some eight million bytes of long
// texts, the lettering of the rest, which are grey bars. In both cases the
// error wraps [ErrTooLarge]. A deadline on ctx ends a drawing sooner, between
// two entities, and within long ones, though not while the canvas paints one
// large shape. An SVG grows with the drawing; bound it in the writer. One far
// point is enough to make the rest tiny in a picture that shows all.
//
// # Concurrency
//
// The functions only read the drawing and the options, so several can run at
// once on one drawing, each with its own canvas. A Fonts can be shared.
//
// # Status
//
// Experimental: new in 0.6, and the API may change. The pictures may change in
// any release.
package render
