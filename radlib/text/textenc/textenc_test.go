package textenc

import (
	"bytes"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestLookup(t *testing.T) {
	for label, want := range map[string]string{
		"utf8": "UTF-8", " Latin1\n": "windows-1252", "ascii": "windows-1252", "sjis": "Shift_JIS",
		"gb2312": "GBK", "ISO-2022-KR": "replacement", "utf-16": "UTF-16LE", "x-user-defined": "x-user-defined",
		"iso-8859-8-i": "ISO-8859-8-I", "big5-hkscs": "Big5",
	} {
		e := Lookup(label)
		if e == nil || e.Name() != want {
			t.Errorf("Lookup(%q) = %v, want %s", label, e, want)
		}
	}
	if Lookup("bogus") != nil || Lookup("utf-7") != nil {
		t.Error("Lookup accepted an unknown label")
	}
	if len(All()) != 40 {
		t.Errorf("All() has %d encodings", len(All()))
	}
}

// Labels are matched ASCII case-insensitively: letters that Unicode folds
// onto ASCII (the Kelvin sign, the dotted capital I) must not match.
func TestLookupASCIIOnly(t *testing.T) {
	for _, label := range []string{"\u212Aoi8-r", "\u212Aoi8-u", "\u0130so-8859-2", "latin\u0130", "utf\u212A", "UTF-8\u212A"} {
		if e := Lookup(label); e != nil {
			t.Errorf("Lookup(%q) = %v, want nil", label, e)
		}
	}
	for label, want := range map[string]string{"KOI8-R": "KOI8-R", "ISO-8859-2": "ISO-8859-2", "\tUTF-8\f": "UTF-8", "Windows-1252": "windows-1252"} {
		if e := Lookup(label); e == nil || e.Name() != want {
			t.Errorf("Lookup(%q) = %v, want %s", label, e, want)
		}
	}
	// Whitespace trimming is ASCII only too.
	if Lookup("\u00a0utf-8") != nil || Lookup("utf-8\u2003") != nil {
		t.Error("Lookup trimmed non-ASCII whitespace")
	}
}

func TestVectors(t *testing.T) {
	cases := []struct {
		enc, in, want string
	}{
		{"windows-1252", "\x80\x81a", "€\u0081a"},
		{"Shift_JIS", "\x82\xa0\xb1\x5c", "あｱ\\"},
		{"Shift_JIS", "\xf0\x40", ""},
		{"EUC-KR", "\xb0\xa1", "가"},
		{"Big5", "\xa4\x40\x88\x62", "一Ê̄"},
		{"gb18030", "\x81\x30\x81\x30\x84\x31\xa4\x39\x80", "\u0080￿€"},
		{"gb18030", "\x90\x30\x81\x30", "\U00010000"},
		{"EUC-JP", "\xb0\xa1\x8e\xb1\x8f\xb0\xa1", "亜ｱ丂"},
		{"ISO-2022-JP", "a\x1b$B\x30\x21\x1b(Bb\x1b(J\x5c", "a亜b¥"},
		{"UTF-16LE", "a\x00\x3d\xd8\x00\xde", "a😀"},
		{"UTF-16BE", "\x00a\xd8\x3d\xde\x00\xd8\x00", "a😀�"},
		{"UTF-8", "\xe2\x82A\xf0\x80\x80\xed\xa0\x80", "�A������"},
		{"replacement", "abc", "�"},
		{"x-user-defined", "a\x80\xff", "a"},
		{"Shift_JIS", "\x82", "�"},
		{"EUC-KR", "\xb0 ", "\ufffd "},
	}
	for _, c := range cases {
		if got := Lookup(c.enc).DecodeString([]byte(c.in)); got != c.want {
			t.Errorf("%s decode %q = %+q, want %+q", c.enc, c.in, got, c.want)
		}
	}
}

func TestEncodeVectors(t *testing.T) {
	cases := []struct {
		enc, in, want string
	}{
		{"Shift_JIS", "あ¥−", "\x82\xa0\x5c\x81\x7c"},
		{"ISO-2022-JP", "a亜b¥ｱ", "a\x1b$B\x30\x21\x1b(Bb\x1b(J\x5c\x1b$B\x25\x22\x1b(B"},
		{"gb18030", "\u0080€\U00010000", "\x81\x30\x81\x30\xa2\xe3\x90\x30\x81\x30"},
		{"GBK", "€", "\x80"},
		{"Big5", "一═", "\xa4\x40\xf9\xf9"},
		{"EUC-JP", "亜ｱ", "\xb0\xa1\x8e\xb1"},
		{"windows-1252", "é€", "\xe9\x80"},
		{"UTF-16BE", "a", "a"}, // output encoding is UTF-8
	}
	for _, c := range cases {
		got, err := Lookup(c.enc).EncodeString(c.in, Fatal)
		if err != nil || string(got) != c.want {
			t.Errorf("%s encode %q = %q, %v; want %q", c.enc, c.in, got, err, c.want)
		}
	}
	got, err := Windows1252.EncodeString("a😀b", HTML)
	if err != nil || string(got) != "a&#128512;b" {
		t.Errorf("HTML mode = %q, %v", got, err)
	}
	if _, err := Windows1252.EncodeString("a😀", Fatal); err == nil {
		t.Error("Fatal mode did not fail")
	}
	got, _ = Lookup("ISO-2022-JP").EncodeString("亜😀", HTML)
	if string(got) != "\x1b$B\x30\x21\x1b(B&#128512;" {
		t.Errorf("ISO-2022-JP HTML mode = %q", got)
	}
}

// Every code point an index maps must survive encode then decode.
func TestRoundTrip(t *testing.T) {
	for _, e := range All() {
		if e.newEnc == nil || e.OutputEncoding() != e {
			continue
		}
		// Collect candidate code points: all of the BMP plus some astral.
		n := 0
		for cp := rune(0); cp < 0x30000; cp++ {
			if cp >= 0xD800 && cp <= 0xDFFF || cp >= 0x10000 && cp < 0x20000 && e.name != "gb18030" {
				continue
			}
			b, err := e.EncodeString(string(cp), Fatal)
			if err != nil {
				continue
			}
			n++
			back, err := e.DecodeFatal(b)
			want := string(cp)
			// Encoders fold some code points onto others.
			if err != nil || back != want && !folded(e.name, cp, back) {
				t.Errorf("%s: U+%04X -> %x -> %+q, %v", e.name, cp, b, back, err)
				break
			}
		}
		if n < 128 {
			t.Errorf("%s encoded only %d code points", e.name, n)
		}
	}
}

func folded(enc string, cp rune, back string) bool {
	switch {
	case cp == 0x2212:
		return back == "－"
	case enc == "ISO-2022-JP" && cp >= 0xFF61 && cp <= 0xFF9F:
		return true
	case (enc == "EUC-JP" || enc == "Shift_JIS" || enc == "ISO-2022-JP") && (cp == 0xA5 || cp == 0x203E):
		return back == "\\" || back == "~" || back == string(cp)
	case enc == "GBK" && cp == 0x80:
		return true
	}
	return false
}

func TestStreaming(t *testing.T) {
	in := []byte("\x82\xa0\x82\xa2\xe0\x40")
	for split := 0; split <= len(in); split++ {
		d := Lookup("Shift_JIS").NewDecoder()
		out := d.Decode(nil, in[:split], false)
		out = d.Decode(out, in[split:], true)
		if string(out) != "あい漾" {
			t.Errorf("split %d: %+q", split, out)
		}
	}
	s, e := Decode([]byte("\xff\xfea\x00"), Windows1252)
	if s != "a" || e != UTF16LE {
		t.Errorf("Decode with BOM = %q, %v", s, e)
	}
}

func FuzzDecode(f *testing.F) {
	f.Add([]byte("\x1b$B\x30\x21\x1b(B\x82\xa0\x81\x30\x81\x30\xd8\x3d"), uint8(0))
	f.Fuzz(func(t *testing.T, b []byte, which uint8) {
		all := All()
		e := all[int(which)%len(all)]
		s := e.DecodeString(b)
		if !utf8.ValidString(s) {
			t.Fatalf("%s produced invalid UTF-8 from %x", e.name, b)
		}
		// Byte-at-a-time streaming must match.
		d := e.NewDecoder()
		var out []byte
		for i := range b {
			out = d.Decode(out, b[i:i+1], false)
		}
		out = d.Decode(out, nil, true)
		if string(out) != s {
			t.Fatalf("%s streaming %q != %q for %x", e.name, out, s, b)
		}
		// Any split gives the same text.
		for _, cut := range []int{len(b) / 3, len(b) / 2, len(b) - 1} {
			if cut < 0 {
				continue
			}
			d := e.NewDecoder()
			out := d.Decode(nil, b[:cut], false)
			out = d.Decode(out, b[cut:], true)
			if string(out) != s {
				t.Fatalf("%s split at %d: %q != %q for %x", e.name, cut, out, s, b)
			}
		}
		// Fatal mode fails exactly when replacement mode wrote a U+FFFD
		// that was not in the input.
		if fs, err := e.DecodeFatal(b); err == nil {
			if fs != s {
				t.Fatalf("%s fatal %q != %q for %x", e.name, fs, s, b)
			}
		} else if !strings.Contains(s, "\uFFFD") {
			t.Fatalf("%s fatal failed but replacement mode found no error for %x", e.name, b)
		}
		if e.newEnc != nil {
			enc, err := e.EncodeString(s, HTML)
			if err != nil {
				t.Fatalf("%s HTML encode failed: %v", e.name, err)
			}
			_ = bytes.Clone(enc)
		}
	})
}

func FuzzEncode(f *testing.F) {
	f.Add("a亜b¥ｱ😀\u2212\x1b", uint8(0))
	f.Fuzz(func(t *testing.T, s string, which uint8) {
		all := All()
		e := all[int(which)%len(all)]
		out, err := e.EncodeString(s, HTML)
		if err != nil {
			t.Fatalf("%s HTML mode failed: %v", e.name, err)
		}
		// What an encoder writes, its decoder reads without error.
		oe := e.OutputEncoding()
		if _, err := oe.DecodeFatal(out); err != nil {
			t.Fatalf("%s wrote %x for %q, which does not decode: %v", e.name, out, s, err)
		}
		if got, err := e.EncodeString(s, Fatal); err == nil && string(got) != string(out) {
			t.Fatalf("%s: Fatal %x != HTML %x for %q", e.name, got, out, s)
		}
	})
}

func FuzzLookup(f *testing.F) {
	f.Add("UTF-8")
	f.Add("\u212Aoi8-r")
	f.Fuzz(func(t *testing.T, label string) {
		e := Lookup(label)
		// The standard: trim ASCII whitespace, lowercase ASCII only.
		trimmed := strings.Trim(label, "\t\n\f\r ")
		var lower []byte
		for i := 0; i < len(trimmed); i++ {
			c := trimmed[i]
			if c >= 'A' && c <= 'Z' {
				c += 32
			}
			lower = append(lower, c)
		}
		want, ok := labels[string(lower)]
		if (e != nil) != ok || ok && e.name != want {
			t.Fatalf("Lookup(%q) = %v, labels say %q %v", label, e, want, ok)
		}
	})
}

func TestEncodeFile(t *testing.T) {
	for _, c := range []struct {
		e    *Encoding
		s    string
		want string
	}{
		{UTF16LE, "a\U0001F600", "a\x00\x3d\xd8\x00\xde"},
		{UTF16BE, "a", "\x00a"},
		{UTF8, "é", "\xc3\xa9"},
		{Windows1252, "é", "\xe9"},
	} {
		got, err := c.e.EncodeFile(nil, c.s, Fatal)
		if err != nil || string(got) != c.want {
			t.Errorf("%v %q: % x %v", c.e, c.s, got, err)
		}
		back := c.e.DecodeString(got)
		if back != c.s {
			t.Errorf("%v: decodes back to %q", c.e, back)
		}
	}
	if _, err := Replacement.EncodeFile(nil, "x", Fatal); err != ErrNoEncoder {
		t.Errorf("replacement: %v", err)
	}
	if _, err := Windows1252.EncodeFile(nil, "中", Fatal); err == nil {
		t.Error("unencodable character accepted")
	}
}
