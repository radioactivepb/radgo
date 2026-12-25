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
	ins := t.margins()
	left, top := float64(ins[0])/emuPerPoint, float64(ins[1])/emuPerPoint
	right, bottom := float64(ins[2])/emuPerPoint, float64(ins[3])/emuPerPoint
	if !(width > 0) {
		width = dw.textW
		if !(width > 0) {
			width = 216
		}
	}
	width = clampPt(width, min(left+right, 2*boxInset)+1, maxBoxSize)
	textW := max(width-left-right, 1)
	// Only a floating box is set to grow with its text: LibreOffice draws
	// the text of a growing box in a line outside the box. A box in the
	// line with no height gets an estimated one.
	grow := !(height > 0) && t.Float != nil

	var content bytes.Buffer
	saved, savedMarks := dw.textW, dw.noMarks
	dw.textW, dw.noMarks = textW, true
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
		height = textHeight(t.Blocks, textW, 0) + top + bottom
	}
	height = clampPt(height, min(top+bottom, 2*boxInsetV)+1, maxBoxSize)

	cx, cy := int64(width*emuPerPoint), int64(height*emuPerPoint)
	dw.drawingID++
	n := dw.drawingID

	b.WriteString("<w:r>" + rpr + `<mc:AlternateContent><mc:Choice Requires="wps"><w:drawing>`)
	docPr := fmt.Sprintf(`<wp:docPr id="%d" name="Text Box %d"/><wp:cNvGraphicFramePr/>`, n, n)
	f := t.Float
	if f == nil {
		fmt.Fprintf(b, `<wp:inline distT="0" distB="0" distL="0" distR="0"><wp:extent cx="%d" cy="%d"/>%s`, cx, cy, docPr)
	} else {
		behind := 0
		if f.Behind {
			behind = 1
		}
		fmt.Fprintf(b, `<wp:anchor distT="0" distB="0" distL="114300" distR="114300" simplePos="0" relativeHeight="%d" behindDoc="%d" locked="0" layoutInCell="1" allowOverlap="1"><wp:simplePos x="0" y="0"/>`, 251658240+n, behind)
		hFrom := "column"
		if f.HFrom == OriginMargin || f.HFrom == OriginPage {
			hFrom = string(f.HFrom)
		}
		vFrom := "paragraph"
		if f.VFrom == OriginMargin || f.VFrom == OriginPage {
			vFrom = string(f.VFrom)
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
		case HAlignLeft, HAlignCenter, HAlignRight:
			hAlign = string(f.HAlign)
		}
		switch f.VAlign {
		case VAlignTop, VAlignMiddle, VAlignBottom:
			vAlign = string(f.VAlign)
			if vFrom == "paragraph" {
				vFrom = "margin"
			}
		}
		pos("H", hFrom, hAlign, f.X)
		pos("V", vFrom, vAlign, f.Y)
		fmt.Fprintf(b, `<wp:extent cx="%d" cy="%d"/>`, cx, cy)
		switch f.Wrap {
		case WrapNone:
			b.WriteString("<wp:wrapNone/>")
		case WrapTopAndBottom:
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
	fmt.Fprintf(b, `</w:txbxContent></wps:txbx><wps:bodyPr rot="0" vert="horz" wrap="square" lIns="%d" tIns="%d" rIns="%d" bIns="%d" anchor="t" anchorCtr="0">%s</wps:bodyPr></wps:wsp></a:graphicData></a:graphic>`,
		ins[0], ins[1], ins[2], ins[3], fit)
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

// themed reports what a drawing leaves to the theme: only its VML copy,
// when there is one, states those colours plainly.
type themed struct{ fill, line bool }

// boxGeometry reads the size, position and look of the one text box of a
// drawing or VML picture.
func boxGeometry(e *elem) (TextBox, themed) {
	if d := e.child("inline"); d != nil {
		return drawingBox(d, false)
	}
	if d := e.child("anchor"); d != nil {
		return drawingBox(d, true)
	}
	return vmlBox(e), themed{}
}

// wordShapeBox returns the drawing of an mc:Choice that holds one text
// box in a WordprocessingShape, else nil. Such a drawing says more than
// its VML fallback, so it is the one to read.
func wordShapeBox(choice *elem) *elem {
	d := choice.child("drawing")
	if d == nil || len(choice.kids) != 1 || countTextBoxes(d) != 1 {
		return nil
	}
	for _, k := range d.kids {
		if (k.name == "inline" || k.name == "anchor") && k.path("graphic", "graphicData", "wsp", "txbx", "txbxContent") != nil {
			return d
		}
	}
	return nil
}

func emuAttr(e *elem, name string) float64 {
	v, err := strconv.ParseFloat(e.attr(name), 64)
	if err != nil || !(v > 0) {
		return 0
	}
	return min(v/emuPerPoint, maxBoxSize)
}

// defaultInsets are Word's text margins, left, top, right and bottom, in
// EMU.
var defaultInsets = [4]int64{91440, 45720, 91440, 45720} // boxInset, boxInsetV

// margins returns the box's text margins in EMU.
func (t *TextBox) margins() [4]int64 {
	if t.insets != nil {
		return *t.insets
	}
	return defaultInsets
}

// keepMargins records a file's text margins, in points, for Write. Word's
// defaults are not recorded, so such a box equals one made by hand.
func (t *TextBox) keepMargins(left, top, right, bottom float64) {
	var in [4]int64
	for i, v := range [4]float64{left, top, right, bottom} {
		in[i] = int64(math.Round(clampPt(v, 0, maxBoxSize) * emuPerPoint))
	}
	if in != defaultInsets {
		t.insets = &in
	}
}

// boxShape returns the first shape below e that holds a text box: a group
// can have others.
func boxShape(e *elem) *elem {
	for _, k := range e.kids {
		if k.name == "wsp" {
			if k.path("txbx", "txbxContent") != nil {
				return k
			}
		} else if k.name != "txbxContent" {
			if s := boxShape(k); s != nil {
				return s
			}
		}
	}
	return nil
}

func drawingBox(d *elem, float bool) (TextBox, themed) {
	var t TextBox
	var th themed
	ext := d.child("extent")
	t.Width, t.Height = emuAttr(ext, "cx"), emuAttr(ext, "cy")
	wsp := boxShape(d)
	body := wsp.child("bodyPr")
	if float && body.child("spAutoFit") != nil {
		t.Height = 0 // the box follows its text
	}
	inset := func(name string, def float64) float64 {
		if v, err := strconv.ParseFloat(body.attr(name), 64); err == nil && v >= 0 {
			return v / emuPerPoint
		}
		return def
	}
	t.keepMargins(inset("lIns", boxInset), inset("tIns", boxInsetV), inset("rIns", boxInset), inset("bIns", boxInsetV))
	if sp := wsp.child("spPr"); sp != nil {
		// A shape's style refers to the theme for what spPr leaves out.
		styled := func(ref string) bool {
			idx := wsp.path("style", ref).attr("idx")
			return idx != "" && idx != "0"
		}
		// plain returns the colour of a solid fill stated as one.
		plain := func(fill *elem) string {
			c := fill.child("srgbClr").attr("val")
			if c == "" {
				c = fill.child("sysClr").attr("lastClr")
			}
			if c == "" {
				c = vmlColors[fill.child("prstClr").attr("val")] // the same names
			}
			if hexColor(c) == "" {
				return ""
			}
			return c
		}
		// other reports a fill that is neither none nor solid.
		other := func(e *elem) bool {
			return e.child("gradFill") != nil || e.child("pattFill") != nil || e.child("blipFill") != nil || e.child("grpFill") != nil
		}
		switch solid := sp.child("solidFill"); {
		case sp.child("noFill") != nil:
		case solid != nil:
			t.Fill = plain(solid)
			th.fill = t.Fill == ""
		default:
			th.fill = other(sp) || styled("fillRef")
		}
		switch ln := sp.child("ln"); {
		case ln.child("noFill") != nil:
			t.Outline = "none"
		case ln.child("solidFill") != nil:
			c := plain(ln.child("solidFill"))
			th.line = c == ""
			if c != "000000" {
				t.Outline = c
			}
		case other(ln) || styled("lnRef"):
			th.line = true
		default:
			t.Outline = "none" // DrawingML draws no line unasked
		}
	}
	if !float {
		return t, th
	}
	f := &FloatPosition{Behind: xmlTrue(d.attr("behindDoc"))}
	// child also looks into mc:AlternateContent, where Word keeps a
	// position in percent next to one any reader knows.
	child := func(name string) *elem {
		if c := d.child(name); c != nil {
			return c
		}
		for _, k := range d.kids {
			if k.name == "AlternateContent" {
				if c := k.path("Fallback", name); c != nil {
					return c
				}
			}
		}
		return nil
	}
	pos := func(p *elem) (from Origin, align string, offset float64) {
		if p == nil {
			return "", "", 0
		}
		switch v := Origin(p.attr("relativeFrom")); v {
		case OriginPage, OriginMargin:
			from = v
		}
		if a := p.child("align"); a != nil {
			return from, strings.TrimSpace(a.text), 0
		}
		if o := p.child("posOffset"); o != nil {
			// The left and top margins start where the page does.
			switch p.attr("relativeFrom") {
			case "leftMargin", "topMargin":
				from = OriginPage
			}
			if v, err := strconv.ParseFloat(strings.TrimSpace(o.text), 64); err == nil {
				offset = signedPt(v / emuPerPoint)
			}
		}
		return from, "", offset
	}
	var hAlign, vAlign string
	f.HFrom, hAlign, f.X = pos(child("positionH"))
	f.VFrom, vAlign, f.Y = pos(child("positionV"))
	if boxHAlign[HAlign(hAlign)] {
		f.HAlign = HAlign(hAlign)
	}
	if boxVAlign[VAlign(vAlign)] {
		f.VAlign = VAlign(vAlign)
	}
	switch {
	case child("wrapNone") != nil:
		f.Wrap = WrapNone
	case child("wrapTopAndBottom") != nil:
		f.Wrap = WrapTopAndBottom
	}
	t.Float = f
	return t, th
}

// The alignments of each axis: a file can give one the other's, which is
// no value of its type.
var (
	boxHAlign = map[HAlign]bool{HAlignLeft: true, HAlignCenter: true, HAlignRight: true}
	boxVAlign = map[VAlign]bool{VAlignTop: true, VAlignMiddle: true, VAlignBottom: true}
)

// vmlColors are the colour names VML takes from HTML, and orange.
var vmlColors = map[string]string{
	"aqua": "00FFFF", "black": "000000", "blue": "0000FF", "fuchsia": "FF00FF",
	"gray": "808080", "green": "008000", "lime": "00FF00", "maroon": "800000",
	"navy": "000080", "olive": "808000", "orange": "FFA500", "purple": "800080",
	"red": "FF0000", "silver": "C0C0C0", "teal": "008080", "white": "FFFFFF",
	"yellow": "FFFF00",
}

// vmlColor returns a VML colour ("red", "#f60", "#4472c4 [3204]") as
// RRGGBB, "" when it is none of these.
func vmlColor(v string) string {
	v, _, _ = strings.Cut(strings.TrimSpace(v), " ")
	if c, ok := vmlColors[strings.ToLower(v)]; ok {
		return c
	}
	if len(v) == 4 && v[0] == '#' {
		v = string([]byte{'#', v[1], v[1], v[2], v[2], v[3], v[3]})
	}
	return hexColor(v)
}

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
	textbox := sh.find("textbox")
	if style["position"] == "absolute" && strings.Contains(textbox.attr("style"), "mso-fit-shape-to-text:t") {
		t.Height = 0
	}
	insets := [4]float64{boxInset, boxInsetV, boxInset, boxInsetV} // left, top, right, bottom
	for i, v := range strings.SplitN(textbox.attr("inset"), ",", 4) {
		if v = strings.TrimSpace(v); v != "" {
			insets[i] = clampPt(parseCSSLength(v), 0, maxBoxSize)
		}
	}
	t.keepMargins(insets[0], insets[1], insets[2], insets[3])
	off := func(v string) bool { return v == "f" || v == "false" }
	// VML shapes are white with a black line unless they say otherwise,
	// in an attribute or in a child element.
	fill, stroke := sh.child("fill"), sh.child("stroke")
	if !off(sh.attr("filled")) && !off(fill.attr("on")) {
		c := sh.attr("fillcolor")
		if c == "" {
			c = fill.attr("color")
		}
		if c == "" && fill.attrNS("relationships", "id") == "" { // not a picture
			c = "white"
		}
		t.Fill = vmlColor(c)
	}
	if off(sh.attr("stroked")) || off(stroke.attr("on")) {
		t.Outline = "none"
	} else {
		c := sh.attr("strokecolor")
		if c == "" {
			c = stroke.attr("color")
		}
		if c = vmlColor(c); c != "000000" {
			t.Outline = c
		}
	}
	if style["position"] != "absolute" {
		return t
	}
	z, _ := strconv.ParseFloat(style["z-index"], 64)
	f := &FloatPosition{
		X:      signedPt(parseCSSLength(style["margin-left"])),
		Y:      signedPt(parseCSSLength(style["margin-top"])),
		Behind: z < 0,
	}
	from := func(v string) Origin {
		if o := Origin(v); o == OriginPage || o == OriginMargin {
			return o
		}
		return OriginDefault
	}
	f.HFrom = from(style["mso-position-horizontal-relative"])
	f.VFrom = from(style["mso-position-vertical-relative"])
	if a := style["mso-position-horizontal"]; boxHAlign[HAlign(a)] {
		f.HAlign, f.X = HAlign(a), 0
	}
	if a := style["mso-position-vertical"]; boxVAlign[VAlign(a)] {
		f.VAlign, f.Y = VAlign(a), 0
	}
	// No w10:wrap is no wrapping.
	switch sh.child("wrap").attr("type") {
	case "topAndBottom":
		f.Wrap = WrapTopAndBottom
	case "", "none":
		f.Wrap = WrapNone
	}
	t.Float = f
	return t
}
