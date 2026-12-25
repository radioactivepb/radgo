// Package dwg writes AutoCAD DWG files from the model in cad/drawing,
// and reads them back.
//
// [Write] produces R2000 files (version AC1015) holding LINE, CIRCLE,
// ARC, polylines with bulges and constant width, ELLIPSE, SPLINE, TEXT
// and solid HATCH entities in model space, with the layer, linetype and
// text style tables they use, and a layout tab for each
// [drawing.Layout] that shows its window of the model. Its interface mirrors cad/dxf, so an
// application can choose the format with a flag:
//
//	var d drawing.Drawing
//	d.Entities = append(d.Entities, &drawing.Line{P2: drawing.Point{X: 10}})
//	err := dwg.Write(w, &d, nil)
//
// [Read] reads R2000 files back into a drawing: everything Write
// stores, in the form cad/dxf's Read gives for the same drawing written
// as DXF, so a DWG file can be checked against the DXF of the same
// drawing (but for where aligned text starts and how wide it is, which
// Write works out):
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
// Experimental: see Status below.
//
// This package is a clean-room implementation written from the
// Open Design Alliance's "Open Design Specification for .dwg files"
// (version 5.4.1) and, where that is silent or wrong, from what drawings
// saved by AutoCAD 2004 hold. Every structure, constant and checksum it uses is
// cited in PROVENANCE.md next to this file, with the spec section and
// page or the observation. Its tests use the spec's worked examples and a strict form of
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
// Experimental. AutoCAD 2004 opens the files Write makes: one line,
// a drawing with every entity and lineweight, and one of 3,060 entities.
// It opens a file of 12 sheets too, each on its tab, and its AUDIT finds
// no errors. Layers with a weight, a linetype, a colour and a state of
// their own look and behave as set there too. No other AutoCAD version and
// no other program has been tried. Text that is not left-aligned started at
// its alignment point in files of radgo 0.5.1 and before, until it was
// edited; [Write] tells how its place is found now. What the spec leaves open or gets wrong follows
// drawings that AutoCAD 2004 saved in the AutoCAD 2000
// format; see "Observed" in PROVENANCE.md. Files written by radgo 0.3.2
// and before crash AutoCAD 2004: write them again. Only R2000 is written
// and read; R2004 and later are not implemented. Read is tested on files
// Write produced only.
//
// # Lineweights
//
// Lineweights go in and come out only as [drawing.Style] values
// (Lineweight in 1/100 mm, [drawing.LineweightByLayer],
// [drawing.LineweightByBlock], zero for the default weight, Hairline
// for 0.00 mm), the same values cad/dxf reads and writes. The codes DWG
// stores for them are the ones AutoCAD 2004 stores. A [drawing.Layer]
// has a lineweight too, which entities with ByLayer take, but no ByLayer
// or ByBlock.
//
// # Layers
//
// Layers keep their colour index, lineweight, linetype, and whether they
// are off, frozen, locked or not plotted. A layer's true colour is not
// stored, since R2000 has none, nor is that it is frozen in new viewports.
package dwg
