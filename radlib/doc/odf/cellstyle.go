package odf

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// CellStyle is how a spreadsheet cell looks. The zero value is a plain
// cell: one that looks as the document's default says. ReadSpreadsheet
// does not give that default, so a cell can be shown bold or in another
// size, because every cell of the document is, with neither set here.
//
// Reading keeps only a border's colour: a thick, dashed or double line
// becomes a thin one when written. Colours are read in upper case and
// sizes to a hundredth of a point.
//
// Writing fails for a colour that is not six hex digits, a Size below 0 or
// over 1000, a Font with a quotation mark or apostrophe in it, and an Align
// or VAlign that is not one of the constants.
type CellStyle struct {
	Bold, Italic, Underline, Strike bool
	Font                            string  // font family, or "" for the default (names over 256 bytes are not read)
	Size                            float64 // points, or 0 for the default
	// Color is the text's colour and Fill the background's, as "RRGGBB"
	// without a "#", or "" for the default.
	Color, Fill string
	// Align places text across the cell and VAlign from top to bottom;
	// AlignDefault and VAlignDefault place text and numbers as usual.
	Align  Align
	VAlign VAlign
	Wrap   bool   // break long text into lines
	Border string // "RRGGBB" of a thin line around the cell, or "" for none
	// BorderTop, BorderRight, BorderBottom and BorderLeft are "RRGGBB"
	// of a thin line on one side of the cell, or "". A side with "" has
	// Border's line. ReadSpreadsheet gives Border when all four sides
	// have a line of one colour, and the sides otherwise.
	BorderTop, BorderRight, BorderBottom, BorderLeft string
}

// Align is a cell's horizontal text alignment: "", "left", "center",
// "right" or "justify". Later versions may add values.
type Align string

// Horizontal alignments.
const (
	AlignDefault Align = ""        // text left, numbers right
	AlignLeft    Align = "left"    // at the left
	AlignCenter  Align = "center"  // in the middle
	AlignRight   Align = "right"   // at the right
	AlignJustify Align = "justify" // from edge to edge
)

// VAlign is a cell's vertical text alignment: "", "top", "middle" or
// "bottom". Later versions may add values.
type VAlign string

// Vertical alignments.
const (
	VAlignDefault VAlign = ""       // as usual
	VAlignTop     VAlign = "top"    // at the top
	VAlignMiddle  VAlign = "middle" // in the middle
	VAlignBottom  VAlign = "bottom" // at the bottom
)

// maxFontSize is the largest font size written, in points.
const maxFontSize = 1000

// borderSides are the sides of a cell, in the order of
// CellStyle.sides.
var borderSides = [4]string{"top", "right", "bottom", "left"}

// sides returns the colour of the line on each side, or "".
func (s *CellStyle) sides() [4]string {
	out := [4]string{s.BorderTop, s.BorderRight, s.BorderBottom, s.BorderLeft}
	for i := range out {
		if out[i] == "" {
			out[i] = s.Border
		}
	}
	return out
}

// properties returns the property elements of a cell style that looks
// like s.
func (s *CellStyle) properties() (string, error) {
	for _, c := range []string{s.Color, s.Fill, s.Border, s.BorderTop, s.BorderRight, s.BorderBottom, s.BorderLeft} {
		if c != "" && !validColor(c) {
			return "", fmt.Errorf("colour %q is not RRGGBB", c)
		}
	}
	switch s.Align {
	case AlignDefault, AlignLeft, AlignCenter, AlignRight, AlignJustify:
	default:
		return "", fmt.Errorf("unknown alignment %q", s.Align)
	}
	switch s.VAlign {
	case VAlignDefault, VAlignTop, VAlignMiddle, VAlignBottom:
	default:
		return "", fmt.Errorf("unknown vertical alignment %q", s.VAlign)
	}
	if s.Size < 0 || s.Size > maxFontSize || math.IsNaN(s.Size) {
		return "", errors.New("font size out of range")
	}
	if strings.ContainsAny(s.Font, `'"`) {
		return "", fmt.Errorf("font name %q has a quote", s.Font)
	}
	var cell, para, text strings.Builder
	if s.Fill != "" {
		cell.WriteString(` fo:background-color="#` + strings.ToLower(s.Fill) + `"`)
	}
	line := func(attr, color string) {
		cell.WriteString(` ` + attr + `="0.75pt solid #` + strings.ToLower(color) + `"`)
	}
	if sides := s.sides(); sides == ([4]string{sides[0], sides[0], sides[0], sides[0]}) {
		if sides[0] != "" {
			line("fo:border", sides[0])
		}
	} else {
		for i, c := range sides {
			if c != "" {
				line("fo:border-"+borderSides[i], c)
			}
		}
	}
	if s.Wrap {
		cell.WriteString(` fo:wrap-option="wrap"`)
	}
	if s.VAlign != VAlignDefault {
		cell.WriteString(` style:vertical-align="` + string(s.VAlign) + `"`)
	}
	if s.Align != AlignDefault {
		a := string(s.Align)
		switch s.Align {
		case AlignLeft:
			a = "start"
		case AlignRight:
			a = "end"
		}
		// Without "fix" the value's type decides.
		cell.WriteString(` style:text-align-source="fix" style:repeat-content="false"`)
		para.WriteString(` fo:text-align="` + a + `"`)
	}
	if s.Color != "" {
		text.WriteString(` fo:color="#` + strings.ToLower(s.Color) + `"`)
	}
	if s.Font != "" {
		name := s.Font
		if strings.ContainsAny(name, " ,") {
			name = "'" + name + "'"
		}
		text.WriteString(` fo:font-family="` + esc(name) + `"`)
	}
	// The same for western, Asian and complex scripts.
	all := func(attr, value string) {
		for _, a := range []string{"fo:" + attr, "style:" + attr + "-asian", "style:" + attr + "-complex"} {
			text.WriteString(" " + a + `="` + value + `"`)
		}
	}
	if s.Size > 0 {
		all("font-size", strconv.FormatFloat(s.Size, 'f', -1, 64)+"pt")
	}
	if s.Bold {
		all("font-weight", "bold")
	}
	if s.Italic {
		all("font-style", "italic")
	}
	if s.Underline {
		text.WriteString(` style:text-underline-style="solid" style:text-underline-width="auto" style:text-underline-color="font-color"`)
	}
	if s.Strike {
		text.WriteString(` style:text-line-through-style="solid"`)
	}
	var out strings.Builder
	for _, p := range []struct{ tag, attrs string }{
		{"style:table-cell-properties", cell.String()},
		{"style:paragraph-properties", para.String()},
		{"style:text-properties", text.String()},
	} {
		if p.attrs != "" {
			out.WriteString("<" + p.tag + p.attrs + "/>")
		}
	}
	return out.String(), nil
}

func validColor(c string) bool {
	return len(c) == 6 && strings.Trim(c, "0123456789abcdefABCDEF") == ""
}

// cellStyles reads the looks of a spreadsheet's cell styles.
//
// A file can give one name, or one style's attributes, to millions of
// cells and styles, so each name is looked up once where it is written
// and each style's own properties are applied once.
type cellStyles struct {
	styles *styles
	named  map[string]*CellStyle
	// resolved holds each style's properties over its parents'.
	resolved map[*style]cellLook
	// shared holds one CellStyle for each look.
	shared map[CellStyle]*CellStyle
}

// cellLook is a CellStyle being read: the border is kept by side, and
// look's border fields are unset.
type cellLook struct {
	look  CellStyle
	sides [4]string
}

// style returns l as a CellStyle.
func (l cellLook) style() CellStyle {
	s := l.look
	if c := l.sides[0]; l.sides == ([4]string{c, c, c, c}) {
		s.Border = c
	} else {
		s.BorderTop, s.BorderRight, s.BorderBottom, s.BorderLeft = l.sides[0], l.sides[1], l.sides[2], l.sides[3]
	}
	return s
}

func newCellStyles(st *styles) *cellStyles {
	return &cellStyles{styles: st, named: map[string]*CellStyle{}, resolved: map[*style]cellLook{}, shared: map[CellStyle]*CellStyle{}}
}

// get returns the look of the named cell style, or nil for a plain one.
func (cs *cellStyles) get(name string) *CellStyle {
	if cs == nil || name == "" {
		return nil
	}
	if s, ok := cs.named[name]; ok {
		return s
	}
	var s *CellStyle
	if look := cs.resolve(name).style(); look != (CellStyle{}) {
		if s = cs.shared[look]; s == nil {
			s = &look
			cs.shared[look] = s
		}
	}
	cs.named[name] = s
	return s
}

// resolve returns what the named style and its parents say.
func (cs *cellStyles) resolve(name string) cellLook {
	var look cellLook
	chain := cs.styles.chain("table-cell", name)
	// Start from the nearest ancestor already resolved.
	n := 0
	for ; n < len(chain); n++ {
		if l, ok := cs.resolved[chain[n]]; ok {
			look = l
			break
		}
	}
	// From the farthest parent, so that nearer styles win. "Default" is
	// what every cell has.
	for i := n - 1; i >= 0; i-- {
		if st := chain[i]; st.name != "Default" || st.auto {
			cs.apply(&look, st)
		}
		cs.resolved[chain[i]] = look
	}
	return look
}

// apply sets in l what a style says.
func (cs *cellStyles) apply(l *cellLook, st *style) {
	look := &l.look
	color := func(v string) string {
		v = strings.TrimPrefix(v, "#")
		if !validColor(v) {
			return ""
		}
		return strings.ToUpper(v)
	}
	if t := st.text; t != nil {
		if v := t.attr(nsFO, "font-weight"); v != "" {
			n, _ := strconv.Atoi(v)
			look.Bold = v == "bold" || n >= 600
		}
		if v := t.attr(nsFO, "font-style"); v != "" {
			look.Italic = v == "italic" || v == "oblique"
		}
		if v := t.attr(nsStyle, "text-underline-style"); v != "" {
			look.Underline = v != "none"
		}
		if v := t.attr(nsStyle, "text-line-through-style"); v != "" {
			look.Strike = v != "none"
		}
		if v := firstFamily(cs.styles.fontFaces[t.attr(nsStyle, "font-name")]); v != "" {
			look.Font = v
		}
		if v := firstFamily(t.attr(nsFO, "font-family")); v != "" {
			look.Font = v
		}
		// Sizes relative to the parent's ("120%") are not followed.
		if v := length(t.attr(nsFO, "font-size")); v > 0 && v <= maxFontSize {
			look.Size = math.Round(v*100) / 100
		}
		// The window's own colour, the automatic one, sets a parent's
		// aside, and the style's fo:color with it.
		if t.attr(nsStyle, "use-window-font-color") == "true" {
			look.Color = ""
		} else if v := t.attr(nsFO, "color"); v != "" {
			look.Color = color(v)
		}
	}
	if c := st.cell; c != nil {
		if v := c.attr(nsFO, "background-color"); v != "" {
			look.Fill = color(v) // "" for "transparent"
		}
		switch v := VAlign(c.attr(nsStyle, "vertical-align")); v {
		case VAlignTop, VAlignMiddle, VAlignBottom:
			look.VAlign = v
		case "automatic":
			look.VAlign = VAlignDefault
		}
		if v := c.attr(nsFO, "wrap-option"); v != "" {
			look.Wrap = v == "wrap"
		}
		line := func(v string) string {
			if i := strings.LastIndexByte(v, '#'); i >= 0 {
				return color(v[i:])
			}
			return "" // "none"
		}
		// fo:border is every side; a side's own attribute wins.
		if v := c.attr(nsFO, "border"); v != "" {
			colour := line(v)
			l.sides = [4]string{colour, colour, colour, colour}
		}
		for i, side := range borderSides {
			if v := c.attr(nsFO, "border-"+side); v != "" {
				l.sides[i] = line(v)
			}
		}
	}
	// The alignment counts unless the value's type decides, which a
	// style can say to undo its parent's.
	if st.cell.attr(nsStyle, "text-align-source") == "value-type" {
		look.Align = AlignDefault
	} else if p := st.para; p != nil {
		switch p.attr(nsFO, "text-align") {
		case "start", "left":
			look.Align = AlignLeft
		case "end", "right":
			look.Align = AlignRight
		case "center":
			look.Align = AlignCenter
		case "justify":
			look.Align = AlignJustify
		}
	}
}

// firstFamily returns the first name of a CSS font family list, without
// quotes, or "" for one longer than a font name can be
// (maxFontNameScan).
func firstFamily(s string) string {
	// One long list can be shared by every style, and one name by every
	// cell: look at the start of it only.
	if len(s) > 4*maxFontNameScan {
		s = s[:4*maxFontNameScan]
	}
	s = strings.TrimSpace(s)
	switch {
	case strings.HasPrefix(s, "'"):
		s, _, _ = strings.Cut(s[1:], "'")
	case strings.HasPrefix(s, `"`):
		s, _, _ = strings.Cut(s[1:], `"`)
	default:
		s, _, _ = strings.Cut(s, ",")
	}
	s = strings.TrimSpace(strings.NewReplacer(`'`, "", `"`, "").Replace(s))
	if len(s) > maxFontNameScan {
		return ""
	}
	return s
}

// columnStyles are the default cell styles of a table's columns: run i
// covers the columns before end[i] that no earlier run covers.
type columnStyles struct {
	end   []int
	looks []*CellStyle
}

func (c *columnStyles) at(col int) *CellStyle {
	if i := sort.SearchInts(c.end, col+1); i < len(c.end) {
		return c.looks[i]
	}
	return nil
}

// add collects the columns below e.
func (c *columnStyles) add(e *node, cs *cellStyles, depth int) {
	for _, k := range e.kids {
		switch {
		case k.is(nsTable, "table-columns"), k.is(nsTable, "table-header-columns"), k.is(nsTable, "table-column-group"):
			if depth < 32 {
				c.add(k, cs, depth+1)
			}
		case k.is(nsTable, "table-column"):
			n := 1
			if v, err := strconv.Atoi(k.attr(nsTable, "number-columns-repeated")); err == nil && v > 1 {
				n = min(v, 1<<20)
			}
			before := 0
			if len(c.end) > 0 {
				before = c.end[len(c.end)-1]
			}
			c.end = append(c.end, min(before+n, 1<<21))
			c.looks = append(c.looks, cs.get(k.attr(nsTable, "default-cell-style-name")))
		}
	}
}
