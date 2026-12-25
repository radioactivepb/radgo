// Package sfntpart gives package radui/text a font of a file of which only
// some tables were read, which is not exported API of radlib/font/sfnt.
// Package sfnt fills Read when it is initialised; nothing else may set it.
package sfntpart

import "io"

// Read reads font i of a font file or collection as sfnt.ParseCollection
// and its Font do, but of its tables only those of tags, in full, and what
// tells that sfnt can read the font. The result is an *sfnt.Font: its
// characters (with cmap), names (with name) and axes with their
// normalization (with fvar and avar) are those of the whole font, and
// HasTable reports the tables of tags and the colour tables. It has no
// outlines, metrics or advances.
//
// It refuses what sfnt.ReadInfo refuses, so a font that it reads can be
// parsed, unless its outlines are damaged.
var Read func(r io.ReaderAt, i int, tags ...string) (font any, err error)
