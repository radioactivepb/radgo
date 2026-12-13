package pdf

import (
	"bytes"
	"strings"
	"unicode/utf8"

	"git.radon.win/radon/radlib-go/v2/text/textenc"
)

// Font flags from the font descriptor.
const (
	flagFixedPitch  = 1 << 0
	flagSerif       = 1 << 1
	flagSymbolic    = 1 << 2
	flagItalic      = 1 << 6
	flagNonsymbolic = 1 << 5
	flagForceBold   = 1 << 18
)

// font is a loaded font resource.
type font struct {
	dict     Dict
	ref      Ref
	subtype  Name
	base     string // BaseFont without the subset prefix
	std      string // matching standard 14 font, or ""
	flags    int
	ascent   float64 // text space units per 1000 em
	descent  float64
	bbox     Rect
	italic   float64
	symbolic bool

	// Simple fonts.
	enc         [256]string // glyph names
	hasEnc      bool        // an /Encoding was given
	diffs       map[byte]bool
	widths      [256]float64
	hasWidth    [256]bool
	missing     float64
	fontMatrix  Matrix // Type3: glyph to text space; others 1/1000
	charProcs   Dict
	t3Resources Dict

	// Composite fonts.
	composite bool
	encoding  *cmap
	legacy    *legacyCMap
	legacyDec *textenc.Encoding
	vertical  bool
	cidWidths map[uint32]float64
	dw        float64
	cidW2     map[uint32][3]float64
	dw2       [2]float64
	cidToGID  []uint16 // nil means identity
	ordering  string

	toUnicode *cmap

	prog     *fontProgram // embedded or substituted glyph outlines; loaded on demand
	progDone bool
}

// glyph space to text space for non-Type3 fonts
var thousandth = Matrix{0.001, 0, 0, 0.001, 0, 0}

func (r *Reader) loadFont(o Object, ps *pass) *font {
	ref, _ := o.(Ref)
	d, ok := r.Resolve(o).(Dict)
	if !ok {
		return defaultFont()
	}
	f := &font{dict: d, ref: ref, fontMatrix: thousandth, ascent: 800, descent: -200}
	f.subtype, _ = r.Resolve(d["Subtype"]).(Name)
	base, _ := r.Resolve(d["BaseFont"]).(Name)
	f.base = string(base)
	if i := strings.IndexByte(f.base, '+'); i == 6 {
		f.base = f.base[7:]
	}
	desc := d
	if f.subtype == "Type0" {
		f.composite = true
		r.loadComposite(f, ps)
		desc = f.descendant(r)
	}
	if fd, ok := r.Resolve(desc["FontDescriptor"]).(Dict); ok {
		if v, ok := Int(r.Resolve(fd["Flags"])); ok {
			f.flags = int(v)
		}
		if v, ok := Num(r.Resolve(fd["Ascent"])); ok && v != 0 {
			f.ascent = v
		}
		if v, ok := Num(r.Resolve(fd["Descent"])); ok && v != 0 {
			f.descent = v
		}
		if b, ok := r.RectOf(fd["FontBBox"]); ok {
			f.bbox = b
		}
		if v, ok := Num(r.Resolve(fd["ItalicAngle"])); ok {
			f.italic = v
		}
	}
	if f.ascent <= f.descent || f.ascent > 3000 || f.descent < -3000 {
		f.ascent, f.descent = 800, -200
	}
	f.symbolic = f.flags&flagSymbolic != 0 && f.flags&flagNonsymbolic == 0
	f.std = standardFont(f.base)
	if f.std == "Symbol" || f.std == "ZapfDingbats" {
		f.symbolic = true
	}
	if tu, ok := r.Resolve(d["ToUnicode"]).(*Stream); ok {
		if data, err := r.readStream(tu, ps); err == nil {
			f.toUnicode = parseCMap(data, nil)
		}
	} else if n, ok := r.Resolve(d["ToUnicode"]).(Name); ok && strings.HasPrefix(string(n), "Identity") {
		f.toUnicode = &cmap{uniR: []uniRange{{lo: 0, hi: 0xffff, n: 2, base: []uint16{0}}}}
	}
	if !f.composite {
		r.loadSimple(f, ps)
	}
	return f
}

func defaultFont() *font {
	f := &font{fontMatrix: thousandth, ascent: 800, descent: -200, std: "Helvetica", base: "Helvetica", subtype: "Type1"}
	f.enc = *encoding("Standard")
	f.fillStandardWidths()
	return f
}

func (f *font) descendant(r *Reader) Dict {
	if a, ok := r.Resolve(f.dict["DescendantFonts"]).(Array); ok && len(a) > 0 {
		if d, ok := r.Resolve(a[0]).(Dict); ok {
			return d
		}
	}
	return Dict{}
}

func (r *Reader) loadSimple(f *font, ps *pass) {
	if f.subtype == "Type3" {
		if m, ok := matrixOf(r.Resolve(f.dict["FontMatrix"])); ok {
			f.fontMatrix = m
		} else {
			f.fontMatrix = thousandth
		}
		f.charProcs, _ = r.Resolve(f.dict["CharProcs"]).(Dict)
		f.t3Resources, _ = r.Resolve(f.dict["Resources"]).(Dict)
	}
	// Base encoding.
	var base *[256]string
	switch {
	case f.std == "Symbol":
		base = encoding("SymbolSet")
	case f.std == "ZapfDingbats":
		base = encoding("ZapfDingbats")
	case f.subtype == "TrueType" && !f.symbolic:
		base = encoding("WinAnsi")
	case f.subtype == "Type3":
		base = nil
	default:
		base = encoding("Standard")
		if f.symbolic && f.std == "" {
			base = nil // the font's own built-in encoding applies
		}
	}
	var diffs Array
	switch e := r.Resolve(f.dict["Encoding"]).(type) {
	case Name:
		if t := namedEncoding(e); t != nil {
			base, f.hasEnc = t, true
		}
	case Dict:
		f.hasEnc = true
		if n, ok := r.Resolve(e["BaseEncoding"]).(Name); ok {
			if t := namedEncoding(n); t != nil {
				base = t
			}
		}
		diffs, _ = r.Resolve(e["Differences"]).(Array)
	}
	if base == nil || (f.symbolic && f.std == "" && f.subtype != "TrueType") {
		// Type1 fonts carry their own encoding; read it from the program.
		if be := r.builtinEncoding(f, ps); be != nil {
			if base == nil || !f.hasEnc {
				base = be
			}
		}
	}
	if base != nil {
		f.enc = *base
	}
	code := 0
	for _, o := range diffs {
		switch v := r.Resolve(o).(type) {
		case int64:
			code = int(v)
		case float64:
			code = int(v)
		case Name:
			if code >= 0 && code < 256 {
				f.enc[code] = string(v)
				if f.diffs == nil {
					f.diffs = map[byte]bool{}
				}
				f.diffs[byte(code)] = true
			}
			code++
		}
	}
	// Widths.
	first, _ := Int(r.Resolve(f.dict["FirstChar"]))
	if fd, ok := r.Resolve(f.dict["FontDescriptor"]).(Dict); ok {
		f.missing, _ = Num(r.Resolve(fd["MissingWidth"]))
	}
	if w, ok := r.Resolve(f.dict["Widths"]).(Array); ok && first >= 0 && first < 256 {
		for i, o := range w {
			c := int(first) + i
			if c > 255 {
				break
			}
			if v, ok := Num(r.Resolve(o)); ok {
				f.widths[c], f.hasWidth[c] = v, true
			}
		}
	} else if f.std != "" {
		f.fillStandardWidths()
	}
}

func (f *font) fillStandardWidths() {
	for c := 0; c < 256; c++ {
		if n := f.enc[c]; n != "" {
			if w, ok := standardWidth(f.std, n); ok {
				f.widths[c], f.hasWidth[c] = w, true
			}
		}
	}
}

func namedEncoding(n Name) *[256]string {
	switch n {
	case "WinAnsiEncoding":
		return encoding("WinAnsi")
	case "MacRomanEncoding":
		return encoding("MacRoman")
	case "MacExpertEncoding":
		return encoding("MacExpert")
	case "StandardEncoding":
		return encoding("Standard")
	}
	return nil
}

// builtinEncoding reads the encoding of an embedded Type 1 font from the
// clear-text part of its program ("dup 65 /A put"), or of a bare CFF font.
func (r *Reader) builtinEncoding(f *font, ps *pass) *[256]string {
	fd, ok := r.Resolve(f.dict["FontDescriptor"]).(Dict)
	if !ok {
		return nil
	}
	if s, ok := r.Resolve(fd["FontFile"]).(*Stream); ok {
		data, err := r.readStream(s, ps)
		if err != nil {
			return nil
		}
		if len(data) > 6 && data[0] == 0x80 && data[1] == 1 {
			data = data[6:] // PFB segment header
		}
		return type1Encoding(data)
	}
	if s, ok := r.Resolve(fd["FontFile3"]).(*Stream); ok {
		if p := r.fontProgramOf(f, s, "FontFile3"); p != nil {
			return p.encoding
		}
	}
	return nil
}

func type1Encoding(data []byte) *[256]string {
	i := bytes.Index(data, []byte("/Encoding"))
	if i < 0 {
		return nil
	}
	rest := data[i+9:]
	if end := bytes.Index(rest, []byte("eexec")); end >= 0 {
		rest = rest[:end]
	}
	if bytes.HasPrefix(bytes.TrimSpace(rest), []byte("StandardEncoding")) {
		return encoding("Standard")
	}
	var enc [256]string
	l := newMemLexer(rest)
	found := false
	for n := 0; n < 1<<16; n++ {
		t := l.token()
		if t.kind == tEOF || (t.kind == tKeyword && (t.s == "readonly" || t.s == "def")) && found {
			break
		}
		if t.kind == tKeyword && t.s == "dup" {
			c, nm, put := l.token(), l.token(), l.token()
			if c.kind == tInt && nm.kind == tName && put.kind == tKeyword && put.s == "put" && c.i >= 0 && c.i < 256 {
				enc[c.i] = nm.s
				found = true
			}
		}
	}
	if !found {
		return nil
	}
	return &enc
}

// maxCID is the largest character identifier: CIDs are 16-bit. Width
// tables keep no more than 65536 entries, whatever ranges /W and /W2 list.
const maxCID = 0xFFFF

// maxWidthWork bounds the entries /W, and separately /W2, may write,
// counting a CID each time a range or array sets it: "0 65535 500"
// repeated thousands of times kept the table small but cost 65536 writes
// a triple. Real tables set each CID once or a few times.
const maxWidthWork = 8 * (maxCID + 1)

func (r *Reader) loadComposite(f *font, ps *pass) {
	desc := f.descendant(r)
	switch e := r.Resolve(f.dict["Encoding"]).(type) {
	case Name:
		switch e {
		case "Identity-H", "Identity-V":
			f.encoding = identityCMap(e == "Identity-V")
		default:
			if lc := predefinedCMap(string(e)); lc != nil {
				f.legacy = lc
				f.legacyDec = textenc.Lookup(lc.textenc)
				f.encoding = &cmap{name: string(e), vertical: lc.vertical, space: lc.space}
			} else {
				f.encoding = identityCMap(strings.HasSuffix(string(e), "-V"))
			}
		}
	case *Stream:
		if data, err := r.readStream(e, ps); err == nil {
			f.encoding = parseCMap(data, func(name string) *cmap {
				if strings.HasPrefix(name, "Identity") {
					return identityCMap(strings.HasSuffix(name, "-V"))
				}
				if lc := predefinedCMap(name); lc != nil {
					return &cmap{name: name, space: lc.space}
				}
				return nil
			})
			if v, ok := Int(r.Resolve(e.Dict["WMode"])); ok && v == 1 {
				f.encoding.vertical = true
			}
		}
	}
	if f.encoding == nil {
		f.encoding = identityCMap(false)
	}
	f.vertical = f.encoding.vertical
	if si, ok := r.Resolve(desc["CIDSystemInfo"]).(Dict); ok {
		reg := TextString(r.Resolve(si["Registry"]))
		ord := TextString(r.Resolve(si["Ordering"]))
		f.ordering = reg + "-" + ord
	}
	f.dw = 1000
	if v, ok := Num(r.Resolve(desc["DW"])); ok {
		f.dw = v
	}
	f.cidWidths = map[uint32]float64{}
	if w, ok := r.Resolve(desc["W"]).(Array); ok {
		work := 0
		for i := 0; i < len(w) && work < maxWidthWork; {
			c1, ok := Int(r.Resolve(w[i]))
			if !ok || i+1 >= len(w) {
				break
			}
			if a, ok := r.Resolve(w[i+1]).(Array); ok {
				for k, o := range a {
					if c1 < 0 || c1+int64(k) > maxCID || work >= maxWidthWork {
						break
					}
					work++
					if v, ok := Num(r.Resolve(o)); ok {
						f.cidWidths[uint32(c1)+uint32(k)] = v
					}
				}
				i += 2
				continue
			}
			if i+2 >= len(w) {
				break
			}
			c2, _ := Int(r.Resolve(w[i+1]))
			v, _ := Num(r.Resolve(w[i+2]))
			if c1 >= 0 && c2 >= c1 && c2-c1 < 1<<16 {
				for c := c1; c <= min(c2, maxCID) && work < maxWidthWork; c++ {
					work++
					f.cidWidths[uint32(c)] = v
				}
			}
			i += 3
		}
	}
	f.dw2 = [2]float64{880, -1000}
	if a, ok := r.Resolve(desc["DW2"]).(Array); ok && len(a) >= 2 {
		f.dw2[0], _ = Num(r.Resolve(a[0]))
		f.dw2[1], _ = Num(r.Resolve(a[1]))
	}
	if f.vertical {
		f.cidW2 = map[uint32][3]float64{}
		if w, ok := r.Resolve(desc["W2"]).(Array); ok {
			work := 0
			for i := 0; i < len(w) && work < maxWidthWork; {
				c1, ok := Int(r.Resolve(w[i]))
				if !ok || i+1 >= len(w) {
					break
				}
				if a, ok := r.Resolve(w[i+1]).(Array); ok {
					for k := 0; k+2 < len(a); k += 3 {
						if c1 < 0 || c1+int64(k/3) > maxCID || work >= maxWidthWork {
							break
						}
						work++
						var t [3]float64
						for j := range t {
							t[j], _ = Num(r.Resolve(a[k+j]))
						}
						f.cidW2[uint32(c1)+uint32(k/3)] = t
					}
					i += 2
					continue
				}
				if i+4 >= len(w) {
					break
				}
				c2, _ := Int(r.Resolve(w[i+1]))
				var t [3]float64
				for j := range t {
					t[j], _ = Num(r.Resolve(w[i+2+j]))
				}
				if c1 >= 0 && c2 >= c1 && c2-c1 < 1<<16 {
					for c := c1; c <= min(c2, maxCID) && work < maxWidthWork; c++ {
						work++
						f.cidW2[uint32(c)] = t
					}
				}
				i += 5
			}
		}
	}
	if s, ok := r.Resolve(desc["CIDToGIDMap"]).(*Stream); ok {
		if data, err := r.readStream(s, ps); err == nil {
			f.cidToGID = make([]uint16, len(data)/2)
			for i := range f.cidToGID {
				f.cidToGID[i] = uint16(data[2*i])<<8 | uint16(data[2*i+1])
			}
		}
	}
}

// charCode is one character code read from a string.
type charCode struct {
	code uint32
	n    int    // bytes
	cid  uint32 // composite fonts; the code for simple fonts
}

// codes splits a shown string into character codes.
func (f *font) codes(s []byte, out []charCode) []charCode {
	out = out[:0]
	if !f.composite {
		for _, c := range s {
			out = append(out, charCode{uint32(c), 1, uint32(c)})
		}
		return out
	}
	for len(s) > 0 {
		code, n := f.encoding.next(s)
		cid, ok := f.encoding.lookupCID(code, n)
		if !ok {
			if f.legacy != nil || len(f.encoding.cidR) == 0 && len(f.encoding.cid) == 0 && f.encoding.parent == nil {
				cid = code
			}
		}
		out = append(out, charCode{code, n, cid})
		s = s[n:]
	}
	return out
}

// width returns the horizontal advance of a code in glyph space units
// (thousandths of text space for non-Type3 fonts).
func (f *font) width(c charCode) float64 {
	if f.composite {
		if w, ok := f.cidWidths[c.cid]; ok {
			return w
		}
		return f.dw
	}
	if f.hasWidth[c.code&0xff] {
		return f.widths[c.code&0xff]
	}
	if f.std != "" {
		if w, ok := standardWidth(f.std, f.enc[c.code&0xff]); ok {
			return w
		}
	}
	if p := f.prog; p != nil {
		if w, ok := p.advance(f, c); ok {
			return w
		}
	}
	return f.missing
}

// vmetrics returns the vertical advance w1y and the position vector
// (vx, vy) of a code in vertical writing, in glyph space units.
func (f *font) vmetrics(c charCode) (w1, vx, vy float64) {
	if t, ok := f.cidW2[c.cid]; ok {
		return t[0], t[1], t[2]
	}
	return f.dw2[1], f.width(c) / 2, f.dw2[0]
}

// unicode returns the text of a code.
func (f *font) unicode(c charCode, raw []byte) string {
	if f.toUnicode != nil {
		if s, ok := f.toUnicode.lookupUni(c.code, c.n); ok {
			return s
		}
	}
	if f.composite {
		if f.legacy != nil && f.legacyDec != nil {
			return f.legacyDec.DecodeString(raw)
		}
		if f.prog != nil {
			if s := f.prog.unicodeOf(f, c); s != "" {
				return s
			}
		}
		switch f.ordering {
		case "Adobe-Identity", "":
			return ""
		}
		return ""
	}
	name := f.enc[c.code&0xff]
	if name != "" {
		if f.std == "ZapfDingbats" {
			if s := zapfUnicode(name); s != "" {
				return s
			}
		}
		if s := glyphUnicode(name); s != "" {
			return s
		}
		// Names such as "g12", "cid12", "c65" or "Gxx" carry no text;
		// some writers use the hex or decimal code: "G41" -> 'A'.
		if s := numericGlyphName(name); s != "" {
			return s
		}
	}
	if f.prog != nil {
		if s := f.prog.unicodeOf(f, c); s != "" {
			return s
		}
	}
	// Like other extractors, fall back to the code itself.
	if code := c.code & 0xff; code >= 32 {
		return string(pdfDocEncoding[code])
	}
	return ""
}

// numericGlyphName handles names like "c65", "C65", "a65", "g3" (from
// TrueType conversions); only those that look like character codes.
func numericGlyphName(n string) string {
	if len(n) < 2 || len(n) > 5 {
		return ""
	}
	switch n[0] {
	case 'c', 'C', 'a':
		v := 0
		for _, ch := range n[1:] {
			if ch < '0' || ch > '9' {
				return ""
			}
			v = v*10 + int(ch-'0')
		}
		if v >= 32 && v < 256 {
			return string(rune(v))
		}
	}
	return ""
}

var _ = utf8.RuneError
