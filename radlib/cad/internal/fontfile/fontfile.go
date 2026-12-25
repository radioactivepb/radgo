// Package fontfile knows the file names of the bold and italic faces of
// common TrueType fonts.
package fontfile

import "strings"

// The families whose faces have files of their own on Windows, by the file
// of the regular face: the file names of bold, italic and both.
var faces = map[string]struct{ family, bold, italic, both string }{
	"arial.ttf":   {"Arial", "arialbd.ttf", "ariali.ttf", "arialbi.ttf"},
	"times.ttf":   {"Times New Roman", "timesbd.ttf", "timesi.ttf", "timesbi.ttf"},
	"cour.ttf":    {"Courier New", "courbd.ttf", "couri.ttf", "courbi.ttf"},
	"calibri.ttf": {"Calibri", "calibrib.ttf", "calibrii.ttf", "calibriz.ttf"},
	"consola.ttf": {"Consolas", "consolab.ttf", "consolai.ttf", "consolaz.ttf"},
	"verdana.ttf": {"Verdana", "verdanab.ttf", "verdanai.ttf", "verdanaz.ttf"},
}

// Face returns the file of the bold or italic face where file is that of the
// regular one of a font it knows, as AutoCAD stores it in a text style.
// Otherwise it returns file: also for one with a directory, and where family
// names another font. An empty family is that of the file.
func Face(file, family string, bold, italic bool) string {
	f, ok := faces[strings.ToLower(file)]
	if !ok || family != "" && !strings.EqualFold(family, f.family) {
		return file
	}
	switch {
	case bold && italic:
		return f.both
	case bold:
		return f.bold
	case italic:
		return f.italic
	}
	return file
}
