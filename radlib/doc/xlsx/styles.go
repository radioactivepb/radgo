package xlsx

import (
	"bytes"
	"fmt"
	"image/color"
	"strconv"

	"git.radon.win/radon/radgo/radlib/doc/internal/opc"
)

// styleTable collects the distinct styles of a workbook.
type styleTable struct {
	fonts, fills, borders, numFmts []string
	fontIdx, fillIdx, borderIdx    map[string]int
	fmtIdx                         map[string]int // format code to id
	xfs                            []string
	xfIdx                          map[string]int
	dxfs                           []string // differential formats
	dxfIdx                         map[string]int
}

func newStyleTable() *styleTable {
	t := &styleTable{
		fontIdx: map[string]int{}, fillIdx: map[string]int{}, borderIdx: map[string]int{},
		fmtIdx: map[string]int{}, xfIdx: map[string]int{}, dxfIdx: map[string]int{},
	}
	t.font(&Style{})
	t.fills = []string{`<fill><patternFill patternType="none"/></fill>`, `<fill><patternFill patternType="gray125"/></fill>`}
	t.borders = []string{`<border><left/><right/><top/><bottom/><diagonal/></border>`}
	t.borderIdx[t.borders[0]] = 0
	t.index(&Style{})
	return t
}

func argb(c color.Color) string {
	r, g, b, a := color.NRGBAModel.Convert(c).RGBA()
	return fmt.Sprintf("%02X%02X%02X%02X", a>>8, r>>8, g>>8, b>>8)
}

func intern(list *[]string, idx map[string]int, s string) int {
	if i, ok := idx[s]; ok {
		return i
	}
	*list = append(*list, s)
	idx[s] = len(*list) - 1
	return len(*list) - 1
}

func (t *styleTable) font(s *Style) int {
	var b bytes.Buffer
	b.WriteString("<font>")
	if s.Bold {
		b.WriteString("<b/>")
	}
	if s.Italic {
		b.WriteString("<i/>")
	}
	if s.Strike {
		b.WriteString("<strike/>")
	}
	if s.Underline {
		b.WriteString("<u/>")
	}
	size := s.FontSize
	if size <= 0 {
		size = 11
	}
	fmt.Fprintf(&b, `<sz val="%s"/>`, strconv.FormatFloat(size, 'g', -1, 64))
	if s.Color != nil {
		fmt.Fprintf(&b, `<color rgb="%s"/>`, argb(s.Color))
	} else {
		b.WriteString(`<color theme="1"/>`)
	}
	name := s.FontName
	if name == "" {
		name = "Calibri"
	}
	fmt.Fprintf(&b, `<name val="%s"/><family val="2"/>`, opc.Escape(name))
	if s.FontName == "" {
		b.WriteString(`<scheme val="minor"/>`)
	}
	b.WriteString("</font>")
	return intern(&t.fonts, t.fontIdx, b.String())
}

// numFmt returns the id of a format code: a built-in id when Excel has
// one, else a custom id from 164.
func (t *styleTable) numFmt(code string) int {
	if code == "" || code == "General" {
		return 0
	}
	for id, c := range builtinFormats {
		if c == code && id != 14 && id != 22 { // 14 and 22 vary with the locale
			return id
		}
	}
	if id, ok := t.fmtIdx[code]; ok {
		return id
	}
	id := 164 + len(t.numFmts)
	t.numFmts = append(t.numFmts, code)
	t.fmtIdx[code] = id
	return id
}

// index returns the cellXfs index of a style.
func (t *styleTable) index(s *Style) int {
	font := t.font(s)
	fill := 0
	if s.Fill != nil {
		fill = intern(&t.fills, t.fillIdx, fmt.Sprintf(`<fill><patternFill patternType="solid"><fgColor rgb="%s"/><bgColor indexed="64"/></patternFill></fill>`, argb(s.Fill)))
	}
	border := 0
	if s.Border != nil {
		c := argb(s.Border)
		side := func(n string) string { return fmt.Sprintf(`<%s style="thin"><color rgb="%s"/></%s>`, n, c, n) }
		border = intern(&t.borders, t.borderIdx, "<border>"+side("left")+side("right")+side("top")+side("bottom")+"<diagonal/></border>")
	}
	nf := t.numFmt(s.NumFormat)
	var b bytes.Buffer
	fmt.Fprintf(&b, `<xf numFmtId="%d" fontId="%d" fillId="%d" borderId="%d" xfId="0"`, nf, font, fill, border)
	if nf != 0 {
		b.WriteString(` applyNumberFormat="1"`)
	}
	if font != 0 {
		b.WriteString(` applyFont="1"`)
	}
	if fill != 0 {
		b.WriteString(` applyFill="1"`)
	}
	if border != 0 {
		b.WriteString(` applyBorder="1"`)
	}
	if s.Align != AlignDefault || s.Wrap {
		b.WriteString(` applyAlignment="1"><alignment`)
		switch s.Align {
		case AlignLeft:
			b.WriteString(` horizontal="left"`)
		case AlignCenter:
			b.WriteString(` horizontal="center"`)
		case AlignRight:
			b.WriteString(` horizontal="right"`)
		}
		if s.Wrap {
			b.WriteString(` wrapText="1"`)
		}
		b.WriteString("/></xf>")
	} else {
		b.WriteString("/>")
	}
	return intern(&t.xfs, t.xfIdx, b.String())
}

func (t *styleTable) xml() []byte {
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n")
	b.WriteString(`<styleSheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">`)
	if len(t.numFmts) > 0 {
		fmt.Fprintf(&b, `<numFmts count="%d">`, len(t.numFmts))
		for i, c := range t.numFmts {
			fmt.Fprintf(&b, `<numFmt numFmtId="%d" formatCode="%s"/>`, 164+i, opc.Escape(c))
		}
		b.WriteString("</numFmts>")
	}
	list := func(tag string, items []string) {
		fmt.Fprintf(&b, `<%s count="%d">`, tag, len(items))
		for _, it := range items {
			b.WriteString(it)
		}
		fmt.Fprintf(&b, `</%s>`, tag)
	}
	list("fonts", t.fonts)
	list("fills", t.fills)
	list("borders", t.borders)
	b.WriteString(`<cellStyleXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0"/></cellStyleXfs>`)
	list("cellXfs", t.xfs)
	b.WriteString(`<cellStyles count="1"><cellStyle name="Normal" xfId="0" builtinId="0"/></cellStyles>`)
	if len(t.dxfs) > 0 {
		list("dxfs", t.dxfs)
	}
	b.WriteString(`</styleSheet>`)
	return b.Bytes()
}
