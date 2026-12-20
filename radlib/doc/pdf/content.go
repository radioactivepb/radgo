package pdf

import (
	"bytes"
	"io"
)

// Op is one operator of a content stream with its operands. An inline
// image (BI ... ID ... EI) is one Op named "BI" whose only operand is a
// *Stream holding the image dictionary, with abbreviations expanded, and
// its data.
type Op struct {
	Name string
	Args []Object
}

// ParseContent splits a content stream into operators. Syntax errors are
// skipped the way viewers skip them; the result holds every operator
// that could be read.
func ParseContent(data []byte) []Op {
	var ops []Op
	parseContent(data, func(op Op) bool {
		ops = append(ops, op)
		return true
	})
	return ops
}

const maxOperands = 1 << 16

// parseContent calls fn for each operator until fn returns false.
func parseContent(data []byte, fn func(Op) bool) {
	l := newMemLexer(data)
	var args []Object
	for {
		o, err := l.object(0)
		if err == io.ErrUnexpectedEOF && o == nil {
			return
		}
		if err != nil && o == nil {
			args = args[:0]
			continue
		}
		kw, ok := o.(keyword)
		if !ok {
			if len(args) < maxOperands {
				args = append(args, o)
			}
			continue
		}
		switch kw {
		case "]", ">>", "{", "}":
			continue
		case "BI":
			s := inlineImage(l)
			if s == nil {
				return
			}
			if !fn(Op{Name: "BI", Args: []Object{s}}) {
				return
			}
			args = args[:0]
			continue
		}
		op := Op{Name: string(kw), Args: append([]Object(nil), args...)}
		args = args[:0]
		if !fn(op) {
			return
		}
	}
}

var inlineKeys = map[Name]Name{
	"BPC": "BitsPerComponent", "CS": "ColorSpace", "D": "Decode", "DP": "DecodeParms",
	"F": "Filter", "H": "Height", "W": "Width", "IM": "ImageMask", "I": "Interpolate",
	"L": "Length",
}

var inlineNames = map[Name]Name{
	"G": "DeviceGray", "RGB": "DeviceRGB", "CMYK": "DeviceCMYK", "I": "Indexed",
	"AHx": "ASCIIHexDecode", "A85": "ASCII85Decode", "LZW": "LZWDecode",
	"Fl": "FlateDecode", "RL": "RunLengthDecode", "CCF": "CCITTFaxDecode", "DCT": "DCTDecode",
}

func expandInline(o Object) Object {
	switch v := o.(type) {
	case Name:
		if n, ok := inlineNames[v]; ok {
			return n
		}
	case Array:
		out := make(Array, len(v))
		for i, e := range v {
			out[i] = expandInline(e)
		}
		return out
	}
	return o
}

// inlineImage reads an inline image after BI, leaving the lexer after EI.
func inlineImage(l *lexer) *Stream {
	d := Dict{}
	for {
		o, err := l.object(0)
		if err != nil {
			return nil
		}
		if kw, ok := o.(keyword); ok {
			if kw == "ID" {
				break
			}
			continue
		}
		k, ok := o.(Name)
		if !ok {
			continue
		}
		v, err := l.object(0)
		if err != nil {
			return nil
		}
		if kw, ok := v.(keyword); ok && kw == "ID" {
			break
		}
		if full, ok := inlineKeys[k]; ok {
			k = full
		}
		if k == "Filter" || k == "ColorSpace" {
			v = expandInline(v)
		}
		if k == "DecodeParms" {
			if a, ok := v.(Array); ok {
				v = a
			}
		}
		d[k] = v
	}
	// One whitespace byte separates ID from the data.
	if c, ok := l.peek(); ok && isSpace(c) {
		l.pos++
	}
	data := l.buf[l.pos:]
	n := -1
	if _, filtered := d["Filter"]; !filtered {
		if size := inlineSize(d); size >= 0 && size <= len(data) {
			n = size
			// Accept the computed size only when EI follows.
			rest := bytes.TrimLeft(data[n:], " \t\r\n\f\x00")
			if !bytes.HasPrefix(rest, []byte("EI")) {
				n = -1
			}
		}
	}
	if n < 0 {
		n = findEI(data)
	}
	img := &Stream{Dict: d, data: append([]byte(nil), data[:n]...), length: int64(n)}
	l.pos += n
	// Skip to after EI.
	rest := l.buf[l.pos:]
	if i := bytes.Index(rest, []byte("EI")); i >= 0 && i < 16 {
		l.pos += i + 2
	}
	return img
}

func inlineSize(d Dict) int {
	w, _ := Int(d["Width"])
	h, _ := Int(d["Height"])
	bpc, ok := Int(d["BitsPerComponent"])
	if !ok {
		bpc = 1
	}
	comps := int64(1)
	if m, _ := d["ImageMask"].(bool); m {
		bpc = 1
	} else {
		switch cs := d["ColorSpace"].(type) {
		case Name:
			switch cs {
			case "DeviceRGB", "CalRGB", "Lab":
				comps = 3
			case "DeviceCMYK":
				comps = 4
			case "DeviceGray", "CalGray":
			default:
				return -1 // a named resource: size unknown here
			}
		case Array:
			if len(cs) > 0 && cs[0] != Name("Indexed") {
				return -1
			}
		}
	}
	if w <= 0 || h <= 0 || bpc <= 0 || w > 1<<16 || h > 1<<16 || bpc > 16 {
		return -1
	}
	return int((w*comps*bpc + 7) / 8 * h)
}

// findEI finds the end of inline image data: "EI" preceded by whitespace
// and followed by whitespace or the end, where the bytes after look like
// content-stream text rather than binary data.
func findEI(data []byte) int {
	for i := 0; i+1 < len(data); i++ {
		if data[i] != 'E' || data[i+1] != 'I' {
			continue
		}
		if i > 0 && !isSpace(data[i-1]) {
			continue
		}
		if i+2 < len(data) && !isSpace(data[i+2]) && !isDelim(data[i+2]) {
			continue
		}
		after := data[i+2:]
		after = after[:min(len(after), 32)]
		binary := false
		for _, c := range after {
			if c > 0x7e || (c < 0x20 && !isSpace(c)) {
				binary = true
				break
			}
		}
		if binary {
			continue
		}
		end := i
		if end > 0 && isSpace(data[end-1]) {
			end--
		}
		return end
	}
	return len(data)
}
