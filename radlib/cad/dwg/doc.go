// Package dwg writes AutoCAD DWG files from the model in cad/drawing,
// and reads them back.
//
// [Write] produces R2000 files (version AC1015), or on request those of
// AutoCAD 2004, 2007, 2010, 2013 and 2018, holding LINE, CIRCLE, ARC,
// polylines with bulges and constant width, ELLIPSE, SPLINE, TEXT and solid
// HATCH entities in model space, with the layer, linetype and text style tables
// they use, and a layout tab for each [drawing.Layout] that shows its window of
// the model. Its interface mirrors cad/dxf, so an application can choose the
// format with a flag:
//
//	var d drawing.Drawing
//	d.Entities = append(d.Entities, &drawing.Line{P2: drawing.Point{X: 10}})
//	err := dwg.Write(w, &d, nil)
//
// Write refuses a drawing with entities, names or strings that a DWG file can't
// hold, where cad/dxf leaves them out or mends them. [Options].Mend does the
// same here, and says what it left out:
//
//	var left map[string]int
//	err := dwg.Write(w, &d, &dwg.Options{Mend: true, Skipped: &left})
//
// [Read] reads files of all these versions into a drawing: everything Write
// stores, in the form cad/dxf's Read gives for the same drawing written
// as DXF, so a DWG file can be checked against the DXF of the same
// drawing (but for where aligned text starts and how wide it is, which
// Write works out):
//
//	fromDWG, err := dwg.ReadFile("a.dwg", nil)
//	fromDXF, err := dxf.ReadFile("a.dxf", nil)
//
// Read knows the entities that Write makes. Files from other programs read
// where they hold only what Write stores, and polylines as LWPOLYLINE, the
// form AutoCAD gives them; anything else in model space
// (blocks, MTEXT, 3D entities, pattern hatches and so on) returns an
// error wrapping ErrUnsupported. When [ReadOptions].SkipUnsupported is set, Read
// does as cad/dxf's Read instead: entities at a height or in another plane are
// projected on the XY plane, and what it does not know is left out and counted.
// [ReadOptions].Expand also reads blocks, dimensions, MTEXT, tables and more, as
// the entities that show the same. Its default limits ([ReadOptions]) are
// safe for untrusted input; a negative limit, which means no limit, is
// not.
//
// Polylines are stored as 2D POLYLINE entities with VERTEX and SEQEND
// entities in R2000, and as LWPOLYLINE, as AutoCAD does, from R2004 on; Read
// takes both. Colours are colour indexes in R2000; the later versions have true
// colours too ([drawing.Style] and [drawing.Layer], TrueColor). In R2000 and
// R2004, strings are ASCII, with other characters written as \U+XXXX escapes
// (a surrogate pair of them beyond U+FFFF), as cad/dxf does for R2000. From
// R2007 on they are Unicode.
// Output is deterministic: the same drawing gives the same bytes, dated
// 2000-01-01.
//
// Experimental: see Status below.
//
// This package is a clean-room implementation written from the
// Open Design Alliance's "Open Design Specification for .dwg files"
// (version 5.4.1) and, where that is silent or wrong, from what drawings
// saved by AutoCAD 2004 and later hold. Every structure, constant and checksum it uses is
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
// Experimental: no AutoCAD after 2004 has been tried. AutoCAD 2004 opens
// the files Write makes: one line,
// a drawing with every entity and lineweight, and one of 3,060 entities.
// It opens a file of 12 sheets too, each on its tab, and its AUDIT finds
// no errors. Layers with a weight, a linetype, a colour and a state of
// their own look and behave as set there too. No other AutoCAD version and
// no other program has been tried. What the spec leaves open or gets wrong follows
// drawings that AutoCAD 2004 saved in the AutoCAD 2000
// format; see "Observed" in PROVENANCE.md. Files written by radgo 0.3.2
// and before crash AutoCAD 2004: write them again.
//
// All of that is about R2000, the default. R2004 follows four drawings that
// AutoCAD 2004 saved in that format. Read has read them, and gives what
// cad/dxf's Read gives for the DXF files they were made from, but for what
// AutoCAD works out again (see "R2004 drawings" in PROVENANCE.md). AutoCAD
// 2004 opens what Write makes of the same kinds of drawing: every entity,
// true colours, 3,300 entities, 12 sheets. No other version has been tried.
// Text that is not left-aligned started at its alignment point in files of
// radgo 0.5.1 and before, until it was edited; [Write] tells how its place is
// found now. Read is not tested on R2000 files that AutoCAD wrote.
//
// R2007, R2010, R2013 and R2018 (AC1021, AC1024, AC1027 and AC1032): files
// that Write makes have not yet been opened in AutoCAD, or in any other program,
// because no AutoCAD newer than 2004 was at hand. They follow drawings that
// AutoCAD saved in these versions, as far as they could be compared;
// PROVENANCE.md lists what is still different and why. Check one before you
// depend on them, or use R2000 or R2004, which later versions of AutoCAD are
// made to open too.
//
// Read has been tried on drawings that AutoCAD saved in them: every object
// this package knows, in every block, decodes to its exact end, and what it
// holds is what cad/dxf's Read gives for the DXF files beside them, but for the
// extents and a few small things (see "Drawings of AutoCAD 2007 and later" in
// PROVENANCE.md). About
// two in three hold something else in model space, such as MTEXT or an INSERT,
// for which Read returns ErrUnsupported unless SkipUnsupported or Expand is
// set. With Expand the 58 of them that have a DXF file beside them, and the
// four of R2004, give what cad/dxf's Read gives with its Expand, but for what
// [Read] lists.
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
// are off, frozen, locked or not plotted. A layer's true colour is stored from
// R2004 on, in place of its index: it reads back with the nearest index.
// That a layer is frozen in new viewports is not stored.
package dwg
