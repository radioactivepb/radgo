package docx

import (
	"bytes"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Text boxes are written as Word writes them since 2010: a DrawingML
// drawing holding a WordprocessingShape ([MS-DOCX] wps), inside
// mc:AlternateContent.

const (
	// maxBoxSize and maxBoxOffset bound a text box's size and position in
	// points: Word's largest page is 22 inches.
	maxBoxSize   = 1584
	maxBoxOffset = 31680
	// boxInset is a box's left and right text margin, boxInsetV its top
	// and bottom one, in points (Word's defaults).
	boxInset, boxInsetV = 7.2, 3.6
)

// realBoxes reports whether text boxes are written as such here; Word has
// none inside each other, in notes or in comments.
func (dw *docWriter) realBoxes() bool { return dw.tbDepth == 0 && !dw.flat }

// hexColor returns c as RRGGBB, "" when it is not a colour.
func hexColor(c string) string {
	if c = strings.TrimPrefix(c, "#"); len(c) == 6 && isHex(c) {
		return strings.ToUpper(c)
	}
	return ""
}

// signedPt bounds a position; NaN gives 0.
func signedPt(v float64) float64 {
	if math.IsNaN(v) {
		return 0
	}
	return max(-maxBoxOffset, min(v, maxBoxOffset))
}

// textBox writes a run holding a text box; rpr are the run's properties.
func (dw *docWriter) textBox(b *bytes.Buffer, t *TextBox, rpr string) {
	width, height := t.Width, t.Height
	if !(width > 0) {
		width = dw.textW
		if !(width > 0) {
			width = 216
		}
	}
	width = clampPt(width, 2*boxInset+1, maxBoxSize)
	// Only a floating box is set to grow with its text: LibreOffice draws
	// the text of a growing box in a line outside the box. A box in the
	// line with no height gets an estimated one.
	grow := !(height > 0) && t.Float != nil

	var content bytes.Buffer
	saved, savedMarks := dw.textW, dw.noMarks
	dw.textW, dw.noMarks = width-2*boxInset, true
	dw.tbDepth++
	dw.blocks(&content, t.Blocks)
	dw.tbDepth--
	dw.textW, dw.noMarks = saved, savedMarks
	if n := len(t.Blocks); n == 0 {
		content.WriteString("<w:p/>")
	} else if _, ok := t.Blocks[n-1].(*Table); ok {
		content.WriteString("<w:p/>")
	}
	if !(height > 0) {
		// For a growing box this is only the size it starts with.
		height = textHeight(t.Blocks, width-2*boxInset, 0) + 2*boxInsetV
	}
	height = clampPt(height, 2*boxInsetV+1, maxBoxSize)

	cx, cy := int64(width*emuPerPoint), int64(height*emuPerPoint)
	dw.drawingID++
	n := dw.drawingID

	b.WriteString("<w:r>" + rpr + `<mc:AlternateContent><mc:Choice Requires="wps"><w:drawing>`)
	docPr := fmt.Sprintf(`<wp:docPr id="%d" name="Text Box %d"/><wp:cNvGraphicFramePr/>`, n, n)
	f := t.Float
	if f == nil {
		fmt.Fprintf(b, `<wp:inline distT="0" distB="0" distL="0" distR="0"><wp:extent cx="%d" cy="%d"/>%s`, cx, cy, docPr)
	} else {
		fmt.Fprintf(b, `<wp:anchor distT="0" distB="0" distL="114300" distR="114300" simplePos="0" relativeHeight="%d" behindDoc="0" locked="0" layoutInCell="1" allowOverlap="1"><wp:simplePos x="0" y="0"/>`, 251658240+n)
		hFrom := "column"
		if f.HFrom == "margin" || f.HFrom == "page" {
			hFrom = f.HFrom
		}
		vFrom := "paragraph"
		if f.VFrom == "margin" || f.VFrom == "page" {
			vFrom = f.VFrom
		}
		pos := func(tag, from, align string, offset float64) {
			fmt.Fprintf(b, `<wp:position%s relativeFrom="%s">`, tag, from)
			if align != "" {
				b.WriteString("<wp:align>" + align + "</wp:align>")
			} else {
				fmt.Fprintf(b, "<wp:posOffset>%d</wp:posOffset>", int64(signedPt(offset)*emuPerPoint))
			}
			fmt.Fprintf(b, `</wp:position%s>`, tag)
		}
		hAlign, vAlign := "", ""
		switch f.HAlign {
		case "left", "center", "right":
			hAlign = f.HAlign
		}
		switch f.VAlign {
		case "top", "center", "bottom":
			vAlign = f.VAlign
			if vFrom == "paragraph" {
				vFrom = "margin"
			}
		}
		pos("H", hFrom, hAlign, f.X)
		pos("V", vFrom, vAlign, f.Y)
		fmt.Fprintf(b, `<wp:extent cx="%d" cy="%d"/>`, cx, cy)
		switch f.Wrap {
		case "none":
			b.WriteString("<wp:wrapNone/>")
		case "topAndBottom":
			b.WriteString("<wp:wrapTopAndBottom/>")
		default:
			b.WriteString(`<wp:wrapSquare wrapText="bothSides"/>`)
		}
		b.WriteString(docPr)
	}
	fill := "<a:noFill/>"
	if c := hexColor(t.Fill); c != "" {
		fill = `<a:solidFill><a:srgbClr val="` + c + `"/></a:solidFill>`
	}
	line := "<a:noFill/>"
	if !strings.EqualFold(t.Outline, "none") {
		c := hexColor(t.Outline)
		if c == "" {
			c = "000000"
		}
		line = `<a:solidFill><a:srgbClr val="` + c + `"/></a:solidFill>`
	}
	fit := ""
	if grow {
		fit = "<a:spAutoFit/>"
	}
	fmt.Fprintf(b, `<a:graphic><a:graphicData uri="http://schemas.microsoft.com/office/word/2010/wordprocessingShape"><wps:wsp><wps:cNvSpPr txBox="1"/>`+
		`<wps:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="%d" cy="%d"/></a:xfrm><a:prstGeom prst="rect"><a:avLst/></a:prstGeom>%s<a:ln w="6350">%s</a:ln></wps:spPr>`+
		`<wps:txbx><w:txbxContent>`, cx, cy, fill, line)
	b.Write(content.Bytes())
	fmt.Fprintf(b, `</w:txbxContent></wps:txbx><wps:bodyPr rot="0" vert="horz" wrap="square" lIns="91440" tIns="45720" rIns="91440" bIns="45720" anchor="t" anchorCtr="0">%s</wps:bodyPr></wps:wsp></a:graphicData></a:graphic>`, fit)
	if f == nil {
		b.WriteString("</wp:inline>")
	} else {
		b.WriteString("</wp:anchor>")
	}
	b.WriteString("</w:drawing></mc:Choice></mc:AlternateContent></w:r>")
}

// textHeight estimates the height of blocks laid out width points wide,
// generously: 22 points a line of body text, at 6 points a character.
func textHeight(blocks []Block, width float64, depth int) float64 {
	h := 0.0
	for _, bl := range blocks {
		switch x := bl.(type) {
		case *Paragraph:
			chars, breaks, images := 0, 0, 0.0
			for _, r := range x.Runs {
				for _, c := range r.Text {
					if c == '\n' {
						breaks++
					} else {
						chars++
					}
				}
				if r.Image != nil {
					images += r.Image.Height
				}
			}
			per, line := max(int(width/6), 1), 22.0
			if x.Heading > 0 || x.Style == "Title" {
				per, line = max(per*2/3, 1), 36
			}
			h += float64(1+breaks+max(chars-1, 0)/per)*line + images
		case *Table:
			for _, row := range x.Rows {
				tall := 22.0
				for _, c := range row.Cells {
					if depth < maxTextBoxDepth {
						tall = max(tall, textHeight(c.Blocks, width/float64(max(len(row.Cells), 1)), depth+1))
					}
				}
				h += tall
			}
		}
		if h > maxBoxSize {
			return maxBoxSize
		}
	}
	return max(h, 22)
}

// Reading.

// countTextBoxes counts the text box contents below e, up to 2.
func countTextBoxes(e *elem) int {
	n := 0
	for _, k := range e.kids {
		if k.name == "txbxContent" {
			n++
		} else {
			n += countTextBoxes(k)
		}
		if n > 1 {
			break
		}
	}
	return n
}

// boxGeometry reads the size, position and look of the one text box of a
// drawing or VML picture.
func boxGeometry(e *elem) TextBox {
	if d := e.child("inline"); d != nil {
		return drawingBox(d, false)
	}
	if d := e.child("anchor"); d != nil {
		return drawingBox(d, true)
	}
	return vmlBox(e)
}

func emuAttr(e *elem, name string) float64 {
	v, err := strconv.ParseFloat(e.attr(name), 64)
	if err != nil || !(v > 0) {
		return 0
	}
	return min(v/emuPerPoint, maxBoxSize)
}

func drawingBox(d *elem, float bool) TextBox {
	var t TextBox
	ext := d.child("extent")
	t.Width, t.Height = emuAttr(ext, "cx"), emuAttr(ext, "cy")
	wsp := d.find("wsp")
	if float && wsp.path("bodyPr", "spAutoFit") != nil {
		t.Height = 0 // the box follows its text
	}
	if sp := wsp.child("spPr"); sp != nil {
		t.Fill = sp.path("solidFill", "srgbClr").attr("val")
		switch ln := sp.child("ln"); {
		case ln.child("noFill") != nil:
			t.Outline = "none"
		default:
			if c := ln.path("solidFill", "srgbClr").attr("val"); c != "000000" {
				t.Outline = c
			}
		}
		if t.Fill != "" && hexColor(t.Fill) == "" {
			t.Fill = ""
		}
		if t.Outline != "none" && hexColor(t.Outline) == "" {
			t.Outline = ""
		}
	}
	if !float {
		return t
	}
	f := &BoxPosition{}
	pos := func(p *elem) (from, align string, offset float64) {
		if p == nil {
			return "", "", 0
		}
		switch v := p.attr("relativeFrom"); v {
		case "page", "margin":
			from = v
		}
		if a := p.child("align"); a != nil {
			return from, strings.TrimSpace(a.text), 0
		}
		if o := p.child("posOffset"); o != nil {
			if v, err := strconv.ParseFloat(strings.TrimSpace(o.text), 64); err == nil {
				offset = signedPt(v / emuPerPoint)
			}
		}
		return from, "", offset
	}
	f.HFrom, f.HAlign, f.X = pos(d.child("positionH"))
	f.VFrom, f.VAlign, f.Y = pos(d.child("positionV"))
	if !boxAlign[f.HAlign] {
		f.HAlign = ""
	}
	if !boxAlign[f.VAlign] {
		f.VAlign = ""
	}
	switch {
	case d.child("wrapNone") != nil:
		f.Wrap = "none"
	case d.child("wrapTopAndBottom") != nil:
		f.Wrap = "topAndBottom"
	}
	t.Float = f
	return t
}

var boxAlign = map[string]bool{"left": true, "center": true, "right": true, "top": true, "bottom": true}

// vmlBox reads the geometry of the VML shape that holds a text box.
func vmlBox(e *elem) TextBox {
	var t TextBox
	var sh *elem
	for _, k := range e.kids {
		if k.find("txbxContent") != nil {
			sh = k
		}
	}
	if sh == nil || sh.name == "group" {
		return t
	}
	style := map[string]string{}
	for _, decl := range strings.Split(sh.attr("style"), ";") {
		k, v, ok := strings.Cut(decl, ":")
		if ok {
			style[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	size := func(v string) float64 {
		if strings.HasSuffix(v, "%") {
			return 0
		}
		return clampPt(parseCSSLength(v), 0, maxBoxSize)
	}
	t.Width, t.Height = size(style["width"]), size(style["height"])
	if style["position"] == "absolute" && strings.Contains(sh.find("textbox").attr("style"), "mso-fit-shape-to-text:t") {
		t.Height = 0
	}
	color := func(v string) string {
		v, _, _ = strings.Cut(v, " ") // "#4472c4 [3204]"
		switch v {
		case "white":
			return "FFFFFF"
		case "black":
			return "000000"
		}
		return hexColor(v)
	}
	off := func(v string) bool { return v == "f" || v == "false" }
	if !off(sh.attr("filled")) && sh.attr("fillcolor") != "" {
		t.Fill = color(sh.attr("fillcolor"))
	}
	if off(sh.attr("stroked")) {
		t.Outline = "none"
	} else if c := color(sh.attr("strokecolor")); c != "000000" {
		t.Outline = c
	}
	if style["position"] != "absolute" {
		return t
	}
	f := &BoxPosition{
		X: signedPt(parseCSSLength(style["margin-left"])),
		Y: signedPt(parseCSSLength(style["margin-top"])),
	}
	from := func(v string) string {
		if v == "page" || v == "margin" {
			return v
		}
		return ""
	}
	f.HFrom = from(style["mso-position-horizontal-relative"])
	f.VFrom = from(style["mso-position-vertical-relative"])
	if a := style["mso-position-horizontal"]; boxAlign[a] {
		f.HAlign, f.X = a, 0
	}
	if a := style["mso-position-vertical"]; boxAlign[a] {
		f.VAlign, f.Y = a, 0
	}
	if sh.child("wrap").attr("type") == "topAndBottom" {
		f.Wrap = "topAndBottom"
	}
	t.Float = f
	return t
}
