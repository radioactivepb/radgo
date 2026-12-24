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
// cell.
//
// Experimental: new in 0.5.
type CellStyle struct {
	Bold, Italic, Underline, Strike bool
	Font                            string  // font family, or "" for the default
	Size                            float64 // points, or 0 for the default
	// Color is the text's colour and Fill the background's, as "RRGGBB",
	// or "" for the default.
	Color, Fill string
	// Align is "left", "center", "right" or "justify", and VAlign "top",
	// "middle" or "bottom"; "" places text and numbers as usual.
	Align, VAlign string
	Wrap          bool   // break long text into lines
	Border        string // "RRGGBB" of a thin line around the cell, or "" for none
}

// maxFontSize is the largest font size written, in points.
const maxFontSize = 1000

// properties returns the property elements of a cell style that looks
// like s.
func (s *CellStyle) properties() (string, error) {
	for _, c := range []string{s.Color, s.Fill, s.Border} {
		if c != "" && !validColor(c) {
			return "", fmt.Errorf("colour %q is not RRGGBB", c)
		}
	}
	switch s.Align {
	case "", "left", "center", "right", "justify":
	default:
		return "", fmt.Errorf("unknown alignment %q", s.Align)
	}
	switch s.VAlign {
	case "", "top", "middle", "bottom":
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
	if s.Border != "" {
		cell.WriteString(` fo:border="0.75pt solid #` + strings.ToLower(s.Border) + `"`)
	}
	if s.Wrap {
		cell.WriteString(` fo:wrap-option="wrap"`)
	}
	if s.VAlign != "" {
		cell.WriteString(` style:vertical-align="` + s.VAlign + `"`)
	}
	if a := s.Align; a != "" {
		switch a {
		case "left":
			a = "start"
		case "right":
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
		if strings.Contains(name, " ") {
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
type cellStyles struct {
	styles *styles
	named  map[string]*CellStyle
	// shared holds one CellStyle for each look.
	shared map[CellStyle]*CellStyle
}

// get returns the look of the named cell style, or nil for a plain one.
func (cs *cellStyles) get(name string) *CellStyle {
	if cs == nil || name == "" {
		return nil
	}
	if s, ok := cs.named[name]; ok {
		return s
	}
	var look CellStyle
	chain := cs.styles.chain("table-cell", name)
	// From the farthest parent, so that nearer styles win. "Default" is
	// what every cell has.
	for i := len(chain) - 1; i >= 0; i-- {
		if st := chain[i]; st.name != "Default" || st.auto {
			cs.apply(&look, st)
		}
	}
	var s *CellStyle
	if look != (CellStyle{}) {
		if s = cs.shared[look]; s == nil {
			s = &look
			cs.shared[look] = s
		}
	}
	cs.named[name] = s
	return s
}

// apply sets in look what a style says.
func (cs *cellStyles) apply(look *CellStyle, st *style) {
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
		if v := t.attr(nsFO, "color"); v != "" {
			look.Color = color(v)
		}
	}
	if c := st.cell; c != nil {
		if v := c.attr(nsFO, "background-color"); v != "" {
			look.Fill = color(v) // "" for "transparent"
		}
		switch v := c.attr(nsStyle, "vertical-align"); v {
		case "top", "middle", "bottom":
			look.VAlign = v
		case "automatic":
			look.VAlign = ""
		}
		if v := c.attr(nsFO, "wrap-option"); v != "" {
			look.Wrap = v == "wrap"
		}
		for _, side := range []string{"border", "border-top", "border-left", "border-bottom", "border-right"} {
			v := c.attr(nsFO, side)
			if v == "" {
				continue
			}
			look.Border = ""
			if i := strings.LastIndexByte(v, '#'); i >= 0 {
				look.Border = color(v[i:])
			}
			if look.Border != "" {
				break
			}
		}
	}
	// The alignment counts unless the value's type decides.
	if p := st.para; p != nil && st.cell.attr(nsStyle, "text-align-source") != "value-type" {
		switch p.attr(nsFO, "text-align") {
		case "start", "left":
			look.Align = "left"
		case "end", "right":
			look.Align = "right"
		case "center":
			look.Align = "center"
		case "justify":
			look.Align = "justify"
		}
	}
}

// firstFamily returns the first name of a CSS font family list, without
// quotes.
func firstFamily(s string) string {
	s = strings.TrimSpace(s)
	switch {
	case strings.HasPrefix(s, "'"):
		s, _, _ = strings.Cut(s[1:], "'")
	case strings.HasPrefix(s, `"`):
		s, _, _ = strings.Cut(s[1:], `"`)
	default:
		s, _, _ = strings.Cut(s, ",")
	}
	return strings.TrimSpace(strings.NewReplacer(`'`, "", `"`, "").Replace(s))
}

// columnStyles are the default cell styles of a table's columns: run i
// covers the columns before end[i] that no earlier run covers.
type columnStyles struct {
	end   []int
	names []string
}

func (c *columnStyles) at(col int) string {
	if i := sort.SearchInts(c.end, col+1); i < len(c.end) {
		return c.names[i]
	}
	return ""
}

// add collects the columns below e.
func (c *columnStyles) add(e *node, depth int) {
	for _, k := range e.kids {
		switch {
		case k.is(nsTable, "table-columns"), k.is(nsTable, "table-header-columns"), k.is(nsTable, "table-column-group"):
			if depth < 32 {
				c.add(k, depth+1)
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
			c.names = append(c.names, k.attr(nsTable, "default-cell-style-name"))
		}
	}
}
