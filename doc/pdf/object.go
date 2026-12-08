package pdf

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// Object is a PDF object: nil (null), bool, int64, float64, Name, String,
// Array, Dict, *Stream or Ref.
type Object any

// Name is a PDF name object, without the leading slash and with #xx
// escapes decoded.
type Name string

// String is a PDF string object: raw bytes, already decrypted. Use
// TextString to decode a text string (PDFDocEncoding or UTF-16).
type String string

// Array is a PDF array.
type Array []Object

// Dict is a PDF dictionary.
type Dict map[Name]Object

// Ref is an indirect reference.
type Ref struct {
	Num uint32
	Gen uint16
}

// String returns the Ref as readable text.
func (r Ref) String() string { return fmt.Sprintf("%d %d R", r.Num, r.Gen) }

// Stream is a stream object. Its data is read from the file on demand by
// Reader.ReadStream (decoded) or Reader.RawStream (as stored).
type Stream struct {
	Dict Dict
	Ref  Ref // the object the stream belongs to; zero for inline images

	off    int64  // offset of the data in the file
	length int64  // stored length
	data   []byte // data held in memory (inline images, built streams)
}

// Type returns the dictionary's /Type entry, or "".
func (d Dict) Type() Name {
	n, _ := d["Type"].(Name)
	return n
}

// Num converts an int64 or float64 to float64.
func Num(o Object) (float64, bool) {
	switch v := o.(type) {
	case int64:
		return float64(v), true
	case float64:
		return v, true
	}
	return 0, false
}

// Int converts an int64, or a float64 holding an integer, to int64.
func Int(o Object) (int64, bool) {
	switch v := o.(type) {
	case int64:
		return v, true
	case float64:
		if v == float64(int64(v)) {
			return int64(v), true
		}
	}
	return 0, false
}

// Format writes o in PDF syntax. Streams are written as their dictionary
// followed by "stream...endstream" with the stored data only when it is in
// memory; otherwise only the dictionary is written.
func Format(o Object) string {
	var b strings.Builder
	format(&b, o, 0)
	return b.String()
}

func format(b *strings.Builder, o Object, depth int) {
	if depth > maxDepth {
		b.WriteString("null")
		return
	}
	switch v := o.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		b.WriteString(strconv.FormatBool(v))
	case int64:
		b.WriteString(strconv.FormatInt(v, 10))
	case int:
		b.WriteString(strconv.Itoa(v))
	case float64:
		b.WriteString(formatReal(v))
	case Name:
		b.WriteByte('/')
		for i := 0; i < len(v); i++ {
			c := v[i]
			if c < '!' || c > '~' || c == '#' || isDelim(c) {
				fmt.Fprintf(b, "#%02X", c)
			} else {
				b.WriteByte(c)
			}
		}
	case String:
		formatString(b, string(v))
	case Array:
		b.WriteByte('[')
		for i, e := range v {
			if i > 0 {
				b.WriteByte(' ')
			}
			format(b, e, depth+1)
		}
		b.WriteByte(']')
	case Dict:
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, string(k))
		}
		sort.Strings(keys)
		b.WriteString("<<")
		for _, k := range keys {
			format(b, Name(k), depth+1)
			b.WriteByte(' ')
			format(b, v[Name(k)], depth+1)
		}
		b.WriteString(">>")
	case *Stream:
		format(b, v.Dict, depth+1)
	case Ref:
		b.WriteString(v.String())
	default:
		b.WriteString("null")
	}
}

func formatReal(v float64) string {
	if v != v || v > 1e15 || v < -1e15 {
		return "0"
	}
	s := strconv.FormatFloat(v, 'f', -1, 64)
	if strings.Contains(s, ".") && len(s) > 12 {
		s = strconv.FormatFloat(v, 'f', 6, 64)
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	if s == "-0" {
		s = "0"
	}
	return s
}

func formatString(b *strings.Builder, s string) {
	printable := 0
	for i := 0; i < len(s); i++ {
		if s[i] >= ' ' && s[i] <= '~' {
			printable++
		}
	}
	if len(s) > 0 && printable*4 < len(s)*3 {
		b.WriteByte('<')
		for i := 0; i < len(s); i++ {
			fmt.Fprintf(b, "%02X", s[i])
		}
		b.WriteByte('>')
		return
	}
	b.WriteByte('(')
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '(', ')', '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		case '\r':
			b.WriteString(`\r`)
		case '\n':
			b.WriteString(`\n`)
		default:
			if c < ' ' || c > '~' {
				fmt.Fprintf(b, "\\%03o", c)
			} else {
				b.WriteByte(c)
			}
		}
	}
	b.WriteByte(')')
}
