// Package dxf reads and writes AutoCAD DXF files in the ASCII form, from
// and to the model in cad/drawing.
//
// [Write] produces R2000 to R2018 files (AC1015 to AC1032). ezdxf's auditor
// accepts them, and AutoCAD 2004 has opened some; no newer AutoCAD and no
// other CAD program has been tried. It writes LINE,
// CIRCLE, ARC, LWPOLYLINE, ELLIPSE, SPLINE, TEXT and solid HATCH entities
// in model space, with the layer, linetype and text style tables they
// use, and a layout tab for each [drawing.Layout] that shows its window
// of the model.
//
//	var d drawing.Drawing
//	d.Entities = append(d.Entities, &drawing.Line{P2: drawing.Point{X: 10}})
//	err := dxf.Write(w, &d, nil)
//
// [Read] reads the same entity types back from any ASCII DXF file, along
// with the layer, linetype and text style tables and the drawing units
// and extents, and the sheets, and skips what it does not model (blocks,
// inserts, dimensions, what is drawn on a sheet itself, other objects).
// Most drawings made in CAD programs keep much in such entities: with
// [ReadOptions].Expand, Read turns them into the types above, and
// [ReadOptions].Skipped tells what it left out.
//
//	var left map[string]int
//	d, err := dxf.ReadFile("plan.dxf", &dxf.ReadOptions{Expand: true, Skipped: &left})
//
// It is bounded by [ReadOptions] limits, so with its default limits it is
// safe on untrusted input; a negative limit, which means no limit, is not.
//
// The reference is Autodesk's DXF Reference for AutoCAD 2018. Writer
// output is checked with ezdxf's auditor (an interop test, gated by
// DXF_EZDXF=1) and read back by [Read].
//
// # Status
//
// Experimental: not yet opened in AutoCAD by an automated test; Read
// does not handle binary DXF, and without Expand no HATCH edges other than
// polyline loops and no old POLYLINE/VERTEX entities. Expand is checked
// against another reader, ezdxf, on drawings saved by AutoCAD 2007 to 2018,
// but where multiline text wraps and how it is lined up at its middle or
// bottom are estimates. Entities in a plane tilted
// from world XY are read as their projection on it (see [Read]), which
// has not been checked against another reader. Layers keep their colour,
// lineweight, linetype and states, but not their plot style, their
// description or that they are frozen in new viewports. AutoCAD 2004 shows
// a layer's own lineweight, linetype, true colour and states as set.
//
// Write and Read are safe for concurrent use with different arguments.
package dxf
