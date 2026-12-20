package plist

import (
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const xmlHeader = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
`

func encodeXML(v any) ([]byte, error) {
	var b bytes.Buffer
	b.WriteString(xmlHeader)
	if err := writeXML(&b, v, 0); err != nil {
		return nil, err
	}
	b.WriteString("</plist>\n")
	return b.Bytes(), nil
}

// escape escapes s for XML text. A string holding a character XML 1.0
// cannot carry (a control character other than tab, LF and CR, U+FFFE,
// U+FFFF) or invalid UTF-8 is an error: xml.EscapeText would silently
// write U+FFFD in its place (#311).
func escape(s string) (string, error) {
	for i, r := range s {
		if r == utf8.RuneError {
			if _, n := utf8.DecodeRuneInString(s[i:]); n == 1 {
				return "", fmt.Errorf("plist: string %q is not valid UTF-8, which XML cannot hold", s)
			}
		}
		if !isXMLChar(r) {
			return "", fmt.Errorf("plist: string %q holds %U, which XML cannot hold", s, r)
		}
	}
	var b strings.Builder
	xml.EscapeText(&b, []byte(s))
	return b.String(), nil
}

// isXMLChar reports whether r matches XML 1.0's Char production.
func isXMLChar(r rune) bool {
	return r == 0x09 || r == 0x0A || r == 0x0D ||
		r >= 0x20 && r <= 0xD7FF ||
		r >= 0xE000 && r <= 0xFFFD ||
		r >= 0x10000 && r <= 0x10FFFF
}

func writeXML(b *bytes.Buffer, v any, depth int) error {
	indent := strings.Repeat("\t", depth)
	switch x := v.(type) {
	case string:
		e, err := escape(x)
		if err != nil {
			return err
		}
		fmt.Fprintf(b, "%s<string>%s</string>\n", indent, e)
	case int64:
		fmt.Fprintf(b, "%s<integer>%d</integer>\n", indent, x)
	case uint64:
		fmt.Fprintf(b, "%s<integer>%d</integer>\n", indent, x)
	case UID:
		// XML has no UID type; CoreFoundation writes a dictionary.
		fmt.Fprintf(b, "%s<dict>\n%s\t<key>CF$UID</key>\n%s\t<integer>%d</integer>\n%s</dict>\n", indent, indent, indent, x, indent)
	case float64:
		s := strconv.FormatFloat(x, 'g', -1, 64)
		switch {
		case math.IsInf(x, 1):
			s = "inf"
		case math.IsInf(x, -1):
			s = "-inf"
		case math.IsNaN(x):
			s = "nan"
		}
		fmt.Fprintf(b, "%s<real>%s</real>\n", indent, s)
	case bool:
		if x {
			fmt.Fprintf(b, "%s<true/>\n", indent)
		} else {
			fmt.Fprintf(b, "%s<false/>\n", indent)
		}
	case time.Time:
		// ISO 8601 as the format writes it has four year digits; the
		// binary format holds dates far outside that.
		if y := x.UTC().Year(); y < 0 || y > 9999 {
			return fmt.Errorf("plist: date %v is outside the years 0000 to 9999 an XML property list can hold", x)
		}
		fmt.Fprintf(b, "%s<date>%s</date>\n", indent, x.UTC().Format("2006-01-02T15:04:05Z"))
	case []byte:
		fmt.Fprintf(b, "%s<data>%s</data>\n", indent, base64.StdEncoding.EncodeToString(x))
	case []any:
		if len(x) == 0 {
			fmt.Fprintf(b, "%s<array/>\n", indent)
			return nil
		}
		fmt.Fprintf(b, "%s<array>\n", indent)
		for _, e := range x {
			if err := writeXML(b, e, depth+1); err != nil {
				return err
			}
		}
		fmt.Fprintf(b, "%s</array>\n", indent)
	case map[string]any:
		if len(x) == 0 {
			fmt.Fprintf(b, "%s<dict/>\n", indent)
			return nil
		}
		fmt.Fprintf(b, "%s<dict>\n", indent)
		for _, k := range sortedKeys(x) {
			ek, err := escape(k)
			if err != nil {
				return err
			}
			fmt.Fprintf(b, "%s\t<key>%s</key>\n", indent, ek)
			if err := writeXML(b, x[k], depth+1); err != nil {
				return err
			}
		}
		fmt.Fprintf(b, "%s</dict>\n", indent)
	default:
		return fmt.Errorf("plist: cannot encode %T", v)
	}
	return nil
}

// maxDepth bounds nesting when decoding.
const maxDepth = 512

func decodeXML(data []byte) (any, error) {
	d := xml.NewDecoder(bytes.NewReader(data))
	d.Strict = true
	d.Entity = xml.HTMLEntity
	// Find <plist> (or, leniently, a bare value).
	for {
		tok, err := d.Token()
		if err != nil {
			if err == io.EOF {
				return nil, errors.New("plist: no property list found")
			}
			return nil, err
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if se.Name.Local == "plist" {
			v, err := nextValue(d, 0)
			if err != nil {
				return nil, err
			}
			if v == nil {
				return nil, errors.New("plist: empty property list")
			}
			return v, nil
		}
		return readValue(d, se, 0)
	}
}

// nextValue reads the next value element, or returns nil at an end tag.
func nextValue(d *xml.Decoder, depth int) (any, error) {
	for {
		tok, err := d.Token()
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			return readValue(d, t, depth)
		case xml.EndElement:
			return nil, nil
		case xml.CharData:
			if len(bytes.TrimSpace(t)) != 0 {
				return nil, errors.New("plist: unexpected text")
			}
		}
	}
}

func text(d *xml.Decoder, name string) (string, error) {
	var b strings.Builder
	for {
		tok, err := d.Token()
		if err != nil {
			return "", err
		}
		switch t := tok.(type) {
		case xml.CharData:
			b.Write(t)
		case xml.EndElement:
			return b.String(), nil
		case xml.StartElement:
			return "", fmt.Errorf("plist: unexpected <%s> in <%s>", t.Name.Local, name)
		}
	}
}

func readValue(d *xml.Decoder, se xml.StartElement, depth int) (any, error) {
	if depth > maxDepth {
		return nil, errors.New("plist: nested too deep")
	}
	name := se.Name.Local
	switch name {
	case "string":
		return text(d, name)
	case "integer":
		s, err := text(d, name)
		if err != nil {
			return nil, err
		}
		s = strings.TrimSpace(s)
		// Decimal, or hexadecimal with 0x like CoreFoundation. Not base
		// 0: that reads "010" as 8 and accepts "1_000" and "0b11".
		base := 10
		sign := ""
		if s != "" && (s[0] == '+' || s[0] == '-') {
			// CFPropertyList allows white space after the sign.
			sign, s = s[:1], strings.TrimLeft(s[1:], " \t\r\n")
		}
		if len(s) > 2 && s[0] == '0' && (s[1] == 'x' || s[1] == 'X') {
			base, s = 16, s[2:]
		}
		if s != "" && (s[0] == '+' || s[0] == '-') {
			return nil, fmt.Errorf("plist: bad integer %q", s)
		}
		if n, err := strconv.ParseInt(sign+s, base, 64); err == nil {
			return n, nil
		}
		if sign != "-" { // ParseUint takes no sign, and "+" is allowed here
			if n, err := strconv.ParseUint(s, base, 64); err == nil {
				return n, nil
			}
		}
		return nil, fmt.Errorf("plist: bad integer %q", s)
	case "real":
		s, err := text(d, name)
		if err != nil {
			return nil, err
		}
		s = strings.TrimSpace(s)
		switch strings.ToLower(s) {
		case "inf", "+inf", "infinity":
			return math.Inf(1), nil
		case "-inf", "-infinity":
			return math.Inf(-1), nil
		case "nan":
			return math.NaN(), nil
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return nil, fmt.Errorf("plist: bad real %q", s)
		}
		return f, nil
	case "true", "false":
		if err := d.Skip(); err != nil {
			return nil, err
		}
		return name == "true", nil
	case "date":
		s, err := text(d, name)
		if err != nil {
			return nil, err
		}
		t, err := time.Parse(time.RFC3339, strings.TrimSpace(s))
		if err != nil {
			return nil, fmt.Errorf("plist: bad date %q", s)
		}
		return t, nil
	case "data":
		s, err := text(d, name)
		if err != nil {
			return nil, err
		}
		s = strings.Map(func(r rune) rune {
			if r == ' ' || r == '\t' || r == '\n' || r == '\r' {
				return -1
			}
			return r
		}, s)
		b, err := base64.StdEncoding.DecodeString(s)
		if err != nil {
			return nil, fmt.Errorf("plist: bad data: %v", err)
		}
		return b, nil
	case "array":
		out := []any{}
		for {
			v, err := nextValue(d, depth+1)
			if err != nil {
				return nil, err
			}
			if v == nil {
				return out, nil
			}
			out = append(out, v)
		}
	case "dict":
		out := map[string]any{}
		for {
			tok, err := d.Token()
			if err != nil {
				return nil, err
			}
			switch t := tok.(type) {
			case xml.EndElement:
				if uid, ok := out["CF$UID"].(int64); ok && len(out) == 1 && uid >= 0 {
					return UID(uid), nil
				}
				return out, nil
			case xml.CharData:
				if len(bytes.TrimSpace(t)) != 0 {
					return nil, errors.New("plist: unexpected text in <dict>")
				}
			case xml.StartElement:
				if t.Name.Local != "key" {
					return nil, fmt.Errorf("plist: <%s> where a <key> belongs", t.Name.Local)
				}
				k, err := text(d, "key")
				if err != nil {
					return nil, err
				}
				v, err := nextValue(d, depth+1)
				if err != nil {
					return nil, err
				}
				if v == nil {
					return nil, fmt.Errorf("plist: key %q has no value", k)
				}
				out[k] = v
			}
		}
	}
	return nil, fmt.Errorf("plist: unknown element <%s>", name)
}
