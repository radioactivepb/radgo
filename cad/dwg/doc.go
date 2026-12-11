// Package dwg writes AutoCAD DWG files from the model in cad/drawing,
// and reads them back.
//
// [Write] produces R2000 files (version AC1015) holding LINE, CIRCLE,
// ARC, polylines with bulges and constant width, ELLIPSE, SPLINE, TEXT
// and solid HATCH entities in model space, with the layer, linetype and
// text style tables they use. Its interface mirrors cad/dxf, so an
// application can choose the format with a flag:
//
//	var d drawing.Drawing
//	d.Entities = append(d.Entities, &drawing.Line{P2: drawing.Point{X: 10}})
//	err := dwg.Write(w, &d, nil)
//
// [Read] reads R2000 files back into a drawing: everything Write
// stores, in the form cad/dxf's Read gives for the same drawing written
// as DXF, so a DWG file can be checked against the DXF of the same
// drawing:
//
//	fromDWG, err := dwg.ReadFile("a.dwg", nil)
//	fromDXF, err := dxf.ReadFile("a.dxf", nil)
//
// Read is for the files Write produces. Files from other programs read
// where they hold only what Write stores; anything else in model space
// (blocks, MTEXT, 3D entities, pattern hatches and so on) returns an
// error wrapping ErrUnsupported. Its default limits ([ReadOptions]) are
// safe for untrusted input; a negative limit, which means no limit, is
// not.
//
// Polylines are stored as 2D POLYLINE entities with VERTEX and SEQEND
// entities, which DWG gives fixed type codes, rather than as
// LWPOLYLINE. Colours are colour indexes (R2000 has no true colour), and
// strings are ASCII, with other characters written as \U+XXXX escapes
// (a surrogate pair of them beyond U+FFFF), as cad/dxf does for R2000.
// Output is deterministic: the same drawing gives the same bytes, dated
// 2000-01-01.
//
// EXPERIMENTAL, WORK IN PROGRESS: see Status below.
//
// This package is a clean-room implementation written only from the
// Open Design Alliance's "Open Design Specification for .dwg files"
// (version 5.4.1). Every structure, constant and checksum it uses is
// cited in PROVENANCE.md next to this file, with the spec section and
// page. Its tests use the spec's worked examples and a strict form of
// Read, written from the same spec by the same author (so it checks the
// writer's consistency more than its reading of the spec), that checks
// every section, CRC, handle reference and object of the output and
// reads the drawing back.
//
// Write and WriteFile are safe for concurrent use with different
// arguments; Read and ReadFile are safe for concurrent use.
//
// # Status
//
// Experimental: EXPERIMENTAL, WORK IN PROGRESS. No AutoCAD or ODA
// viewer has opened the output yet.
// The spec leaves some values open; until a check in AutoCAD settles
// them they are educated choices, listed under "Open items" in
// PROVENANCE.md. In particular, lineweights are UNVERIFIED (entity and
// layer lineweight codes come from no source, so lineweights may show
// wrong), and the class records written for HATCH, LAYOUT and the plot
// style objects use names from Autodesk's DXF Reference that are
// unverified for DWG, as is giving those objects class-based type
// numbers (the spec lists them both ways). Also UNVERIFIED: the object
// map and classes CRC seeds, the size of the empty preview area, the
// layer "on" bit, the layer's trailing handle, the string item of a
// TrueType text style's extended data, and the multiline style's
// linetype index. The second file header of R13-R15 files is not
// written. Only R2000 is written and read; R2004 and later are not
// implemented. Read has only been run on files Write produced.
package dwg
