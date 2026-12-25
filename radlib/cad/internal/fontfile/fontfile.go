// Package fontfile tells the TrueType and OpenType font files of text
// styles from AutoCAD's own SHX fonts, and knows the file names of the bold
// and italic faces of common fonts, for the cad/dxf and cad/dwg writers.
package fontfile

import "strings"

// TrueType reports whether the font file of a text style is a TrueType or
// OpenType font (.ttf, .ttc or .otf, in any case). name is the file name
// without that ending, which stands for the family when a style has none.
func TrueType(file string) (name string, ok bool) {
	if len(file) < 4 {
		return file, false
	}
	cut := len(file) - 4
	switch strings.ToLower(file[cut:]) {
	case ".ttf", ".ttc", ".otf":
		return file[:cut], true
	}
	return file, false
}
