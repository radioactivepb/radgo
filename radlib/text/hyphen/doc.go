// Package hyphen finds the places where words may be hyphenated, using
// Liang's pattern algorithm: the same patterns and results as TeX, and as
// libhyphen, the hyphenation library of LibreOffice, Firefox and many
// other programs.
//
// Two kinds of dictionaries load:
//
//   - LibreOffice/libhyphen dictionaries (hyph_en_US.dic and so on),
//     which Linux distributions install under /usr/share/hyphen. These
//     support everything libhyphen does: 8-bit encodings, compound word
//     levels (NEXTLEVEL), letter minimums and non-standard breaks that
//     change letters, such as the pre-1996 German "Schiffahrt", which
//     breaks as "Schiff-" and "fahrt". Parse, Open and OpenLang read them;
//     Find and Languages look for installed ones.
//   - TeX patterns (the hyph-utf8 files of TeX Live, or patterns and
//     exceptions as text), read by ParseTeX and ParsePatterns. The
//     patterns subpackage bundles 77 languages of these, so programs can
//     hyphenate without relying on installed dictionaries (macOS ships
//     none).
//
// Then:
//
//	d, _ := patterns.Open("en-US")
//	d.Hyphenated("hyphenation", "-")      // "hy-phen-ation"
//	d.Hyphenated("hyphenation", "­") // soft hyphens for a layout engine
//	for _, b := range d.Hyphenate("Hyphenation") {
//		// b.Offset is a byte offset in the word where a line may break.
//	}
//
// Words are UTF-8 in any case. A Dict is not changed after loading and
// is safe for concurrent use; Hyphenate takes a few microseconds per
// word.
//
// The libhyphen engine is a port of libhyphen 2.8 and gives the same
// results on its test suite and on the 51 LibreOffice dictionaries
// that Pyphen bundles; TeX patterns give the same breaks as TeX's own
// algorithm. Two places differ from libhyphen on purpose, in Hyphenate
// only: a break that libhyphen allows closer to the end of a two-letter
// word than the right minimum is dropped, and work on deeply compounded
// words is bounded.
//
// The files of this package ported from libhyphen (engine.go, load.go
// and dict.go) are licensed under the Mozilla Public License 2.0 (see the
// SPDX header of each file and NOTICE); the rest of radlib is MIT.
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package hyphen
