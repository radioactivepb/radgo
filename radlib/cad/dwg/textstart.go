package dwg

import (
	"math"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// AutoCAD draws a TEXT where the DWG file says it starts, as wide and high
// as the file says; only when the text is changed, or read from a DXF file,
// does it work these out from the alignment and the font. So Write has to.

// Sizes in the units of Arial, 2048 to the em.
const (
	arialCapital = 1466 // the height of the capitals, which is a TEXT's height
	arialDescent = 434
	arialOther   = 1229 // the width taken for a character not in the tables
)

// Alignments that cad/drawing has no names for.
const (
	alignAligned drawing.HAlign = 3
	alignMiddle  drawing.HAlign = 4
)

// placed is where and how large a text is drawn.
type placed struct {
	start                   drawing.Point
	height, width, rotation float64 // rotation in degrees
}

// placeText works out how AutoCAD draws the text e of the style ts, whose
// width factor is width. A start or, for AlignFit, a width factor that e
// has and that fits its alignment is kept: it is what AutoCAD worked out, or
// a caller who knows the font.
func placeText(e *drawing.Text, ts drawing.TextStyle, width float64) placed {
	p := placed{e.Insert, e.Height, width, e.Rotation}
	if e.HAlign == drawing.AlignLeft && e.VAlign == drawing.VAlignBaseline {
		return p
	}
	natural, known := textWidth(e.Value, ts) // of a text 1 high, by a width factor of 1
	// How far, as a factor, what e has may be from what is worked out.
	slack := 1.5
	if known {
		slack = 1.01
	}
	near := func(v, want float64) bool { return v >= want/slack && v <= want*slack }

	switch e.HAlign {
	case alignAligned, drawing.AlignFit:
		dx, dy := e.Align.X-e.Insert.X, e.Align.Y-e.Insert.Y
		long := math.Hypot(dx, dy)
		if !(long > 0) || math.IsInf(long, 0) || !(natural > 0) {
			return p
		}
		q := p
		q.rotation = math.Atan2(dy, dx) * 180 / math.Pi
		if math.Abs(math.Remainder(q.rotation-p.rotation, 360)) < 1e-9 {
			q.rotation = p.rotation
		}
		if e.HAlign == alignAligned {
			if h := long / (natural * width); !near(e.Height, h) {
				q.height = h
			}
		} else if w := long / (natural * e.Height); !near(width, w) || width == 1 {
			q.width = w
		}
		if !q.sound() {
			return p
		}
		return q
	}

	along, up := 0.0, 0.0 // from the start to Align
	long := natural * e.Height * width
	switch e.HAlign {
	case drawing.AlignCenter, alignMiddle:
		along = long / 2
	case drawing.AlignRight:
		along = long
	}
	switch {
	case e.HAlign == alignMiddle || e.VAlign == drawing.VAlignMiddle:
		up = e.Height / 2
	case e.VAlign == drawing.VAlignTop:
		up = e.Height
	case e.VAlign == drawing.VAlignBottom:
		up = -e.Height * arialDescent / arialCapital
	}
	sin, cos := math.Sincos(rad(e.Rotation))
	// Where e says that it starts, seen the same way.
	dx, dy := e.Align.X-e.Insert.X, e.Align.Y-e.Insert.Y
	hasAlong, hasUp := dx*cos+dy*sin, dy*cos-dx*sin
	low, high := up-0.02*e.Height, up+0.02*e.Height
	switch { // the font tells
	case e.HAlign == alignMiddle:
		low, high = 0.3*e.Height, 0.7*e.Height
	case e.VAlign == drawing.VAlignBottom && !known:
		low, high = -0.5*e.Height, -0.1*e.Height
	}
	if hasUp >= low && hasUp <= high &&
		(along == 0 && math.Abs(hasAlong) <= 0.02*e.Height || along > 0 && near(hasAlong, along)) {
		return p
	}
	p.start = drawing.Point{X: e.Align.X - along*cos + up*sin, Y: e.Align.Y - along*sin - up*cos}
	if !p.sound() {
		p.start = e.Align
	}
	return p
}

// sound reports whether p can be written.
func (p placed) sound() bool {
	return finite(p.start.X) && finite(p.start.Y) && finite(p.rotation) &&
		p.height > 0 && finite(p.height) && p.width > 0 && finite(p.width)
}

// textWidth returns how wide s is, for capitals 1 high. It is known for
// Arial, and otherwise a guess: 1 for each character of an SHX font, about
// what txt.shx has, and Arial's width for other fonts.
func textWidth(s string, ts drawing.TextStyle) (width float64, known bool) {
	s, known = drawnText(s)
	file := strings.ToLower(path.Base(strings.ReplaceAll(ts.FontFile, `\`, "/")))
	if !strings.HasSuffix(file, ".ttf") { // Family counts for these only
		return float64(utf8.RuneCountInString(s)), false
	}
	bold := ts.Bold
	switch file {
	case "arialbd.ttf", "arialbi.ttf":
		bold = true
	case "arial.ttf", "ariali.ttf":
	default:
		known = known && ts.Family != ""
	}
	known = known && (ts.Family == "" || strings.EqualFold(ts.Family, "Arial"))
	table := &arialWidths
	if bold {
		table = &arialBoldWidths
	}
	units := 0.0
	for _, r := range s {
		switch {
		case r >= 0x20 && r < 0x7F:
			units += float64(table[r-0x20])
		case r >= 0xA0 && r <= 0xFF:
			units += float64(table[r-0xA0+0x5F])
		default:
			units += arialOther
			known = false
		}
	}
	return units / arialCapital, known
}

// charCode is a character given by its number, as %%065.
var charCode = regexp.MustCompile(`%%[0-9]{3}`)

// drawnText returns the characters that a TEXT of the value s shows. known
// is false where they are not all told: "0" stands for one given by number.
func drawnText(s string) (shown string, known bool) {
	if !strings.Contains(s, "%%") {
		return s, true
	}
	t := charCode.ReplaceAllString(s, "0")
	return controlCodes(t), t == s
}

// The advance widths of U+0020 to U+007E and U+00A0 to U+00FF in Arial, by
// way of Liberation Sans, which is made to have the same.
var (
	arialWidths = [...]uint16{
		569, 569, 727, 1139, 1139, 1821, 1366, 391, 682, 682, 797, 1196, 569, 682, 569, 569,
		1139, 1139, 1139, 1139, 1139, 1139, 1139, 1139, 1139, 1139, 569, 569, 1196, 1196, 1196, 1139,
		2079, 1366, 1366, 1479, 1479, 1366, 1251, 1593, 1479, 569, 1024, 1366, 1139, 1706, 1479, 1593,
		1366, 1593, 1479, 1366, 1251, 1479, 1366, 1933, 1366, 1366, 1251, 569, 569, 569, 961, 1139,
		682, 1139, 1139, 1024, 1139, 1139, 569, 1139, 1139, 455, 455, 1024, 455, 1706, 1139, 1139,
		1139, 1139, 682, 1024, 569, 1139, 1024, 1479, 1024, 1024, 1024, 684, 532, 684, 1196, 569,
		682, 1139, 1139, 1139, 1139, 532, 1139, 682, 1509, 758, 1139, 1196, 682, 1509, 1131, 819,
		1124, 682, 682, 682, 1180, 1100, 682, 682, 682, 748, 1139, 1708, 1708, 1708, 1251, 1366,
		1366, 1366, 1366, 1366, 1366, 2048, 1479, 1366, 1366, 1366, 1366, 569, 569, 569, 569, 1479,
		1479, 1593, 1593, 1593, 1593, 1593, 1196, 1593, 1479, 1479, 1479, 1479, 1366, 1366, 1251, 1139,
		1139, 1139, 1139, 1139, 1139, 1821, 1024, 1139, 1139, 1139, 1139, 569, 569, 569, 569, 1139,
		1139, 1139, 1139, 1139, 1139, 1139, 1124, 1251, 1139, 1139, 1139, 1139, 1024, 1139, 1024,
	}
	arialBoldWidths = [...]uint16{
		569, 682, 971, 1139, 1139, 1821, 1479, 487, 682, 682, 797, 1196, 569, 682, 569, 569,
		1139, 1139, 1139, 1139, 1139, 1139, 1139, 1139, 1139, 1139, 682, 682, 1196, 1196, 1196, 1251,
		1997, 1479, 1479, 1479, 1479, 1366, 1251, 1593, 1479, 569, 1139, 1479, 1251, 1706, 1479, 1593,
		1366, 1593, 1479, 1366, 1251, 1479, 1366, 1933, 1366, 1366, 1251, 682, 569, 682, 1196, 1139,
		682, 1139, 1251, 1139, 1251, 1139, 682, 1251, 1251, 569, 569, 1139, 569, 1821, 1251, 1251,
		1251, 1251, 797, 1139, 682, 1251, 1139, 1593, 1139, 1139, 1024, 797, 573, 797, 1196, 569,
		682, 1139, 1139, 1139, 1139, 573, 1139, 682, 1509, 758, 1139, 1196, 682, 1509, 1131, 819,
		1124, 682, 682, 682, 1180, 1139, 682, 682, 682, 748, 1139, 1708, 1708, 1708, 1251, 1479,
		1479, 1479, 1479, 1479, 1479, 2048, 1479, 1366, 1366, 1366, 1366, 569, 569, 569, 569, 1479,
		1479, 1593, 1593, 1593, 1593, 1593, 1196, 1593, 1479, 1479, 1479, 1479, 1366, 1366, 1251, 1139,
		1139, 1139, 1139, 1139, 1139, 1821, 1139, 1139, 1139, 1139, 1139, 569, 569, 569, 569, 1251,
		1251, 1251, 1251, 1251, 1251, 1251, 1124, 1251, 1251, 1251, 1251, 1251, 1139, 1251, 1139,
	}
)
