// Package dwg writes AutoCAD DWG files, release R2000 (AC1015), from the
// model in cad/drawing, with no external CAD library.
//
//	err := dwg.WriteFile("out.dwg", d, nil)
//
// It writes LINE, CIRCLE, ARC, LWPOLYLINE, ELLIPSE, SPLINE, TEXT and solid
// HATCH entities in model space, with layers, linetypes, text styles and
// lineweights. Later releases (R2004 and on, with their compressed
// sections) and reading DWG files are not supported.
//
// The reference is the Open Design Alliance's Open Design Specification
// for .dwg files, version 5.4.1, sections 2 to 20 (R2000).
//
// # Status
//
// Experimental: the output is checked by a reader written from the same
// specification (in this package's tests), which also accepts
// AutoCAD-written R2000 files (DWG_REFERENCE_DIR), and has been opened by
// hand in AutoCAD-compatible viewers; no automated test opens it in
// AutoCAD.
//
// Write is safe for concurrent use with different arguments.
package dwg
