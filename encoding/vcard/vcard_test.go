package vcard

import (
	"bytes"
	"errors"
	"io"
	"math"
	"os"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func mustParseFile(t *testing.T, name string) []*Card {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	cards, err := Parse(b, nil)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return cards
}

func TestPBAP21(t *testing.T) {
	cards := mustParseFile(t, "pbap21.vcf")
	if len(cards) != 2 {
		t.Fatalf("got %d cards", len(cards))
	}
	c := cards[0]
	if got := c.FormattedName(); got != "Jürgen Müller" {
		t.Errorf("FormattedName = %q", got)
	}
	if n := c.Name(); n.Family != "Müller" || n.Given != "Jürgen" {
		t.Errorf("Name = %+v", n)
	}
	tels := c.All("tel")
	if len(tels) != 2 || tels[0].Text() != "+49 30 1234567" || !tels[0].HasType("cell") {
		t.Fatalf("tels[0] = %+v", tels[0])
	}
	if got := tels[1].Types(); !reflect.DeepEqual(got, []string{"home", "voice"}) {
		t.Errorf("tels[1].Types = %q", got)
	}
	if got := c.Text("NOTE"); got != "first line\r\nsecond line" {
		t.Errorf("NOTE = %q", got)
	}
	if p := c.Get("N"); p.Params != nil {
		t.Errorf("N params left after decoding: %v", p.Params)
	}
	h := cards[1]
	if h.FormattedName() != "" {
		t.Errorf("empty name = %q", h.FormattedName())
	}
	dt := h.Get("X-IRMC-CALL-DATETIME")
	if dt == nil || dt.Text() != "20261126T183015" || !dt.HasType("MISSED") {
		t.Errorf("call datetime = %+v", dt)
	}
}

func TestApple30(t *testing.T) {
	c := mustParseFile(t, "apple30.vcf")[0]
	if c.Version() != "3.0" || c.FormattedName() != "Ada Lovelace" {
		t.Fatalf("version %q name %q", c.Version(), c.FormattedName())
	}
	tel := c.Get("TEL")
	if tel.Group != "item1" || !tel.HasType("PREF") {
		t.Errorf("tel = %+v", tel)
	}
	var label string
	for _, p := range c.Properties {
		if p.Group == tel.Group && p.Name == "X-ABLABEL" {
			label = p.Text()
		}
	}
	if label != "_$!<Mobile>!$_" {
		t.Errorf("label = %q", label)
	}
	if got := c.Get("ORG").Components(); !reflect.DeepEqual(got, []string{"Analytical Engines, Ltd.", "Research", ""}) {
		t.Errorf("ORG = %q", got)
	}
	if got := c.Get("EMAIL").Types(); !reflect.DeepEqual(got, []string{"internet", "home", "pref"}) {
		t.Errorf("EMAIL types = %q", got)
	}
	if got := c.Text("NOTE"); got != "Line one\nLine two, with comma" {
		t.Errorf("NOTE = %q", got)
	}
	img, err := c.Get("PHOTO").Data()
	if err != nil || !bytes.HasPrefix(img, []byte("\x89PNG")) {
		t.Errorf("PHOTO: %v %q", err, img)
	}
	if _, err := c.Get("FN").Data(); !errors.Is(err, ErrNotBase64) {
		t.Errorf("FN.Data err = %v", err)
	}
}

func TestRFC6350(t *testing.T) {
	c := mustParseFile(t, "rfc6350.vcf")[0]
	if got := c.Get("ADR").Components(); !reflect.DeepEqual(got, []string{"", "Suite D2-630", "2875 Laurier", "Quebec", "QC", "G1V 2M2", "Canada"}) {
		t.Errorf("ADR = %q", got)
	}
	tel := c.All("TEL")
	if len(tel) != 2 || tel[0].Text() != "tel:+1-418-656-9254;ext=102" || tel[0].Params.Get("pref") != "1" {
		t.Fatalf("TEL = %+v", tel[0])
	}
	if got := tel[1].Types(); !reflect.DeepEqual(got, []string{"work", "cell", "voice", "video", "text"}) {
		t.Errorf("TEL types = %q", got)
	}
	if got := c.Text("KEY"); got != "http://www.viagenie.ca/simon.perreault/simon.asc" {
		t.Errorf("KEY = %q", got)
	}
	if got := c.Name().Suffix; got != "ing. jr,M.Sc." {
		t.Errorf("suffix = %q", got)
	}
}

func TestRoundTrip(t *testing.T) {
	for _, name := range []string{"pbap21.vcf", "apple30.vcf", "rfc6350.vcf"} {
		for i, c := range mustParseFile(t, name) {
			b, err := c.Bytes()
			if err != nil {
				t.Fatalf("%s[%d]: %v", name, i, err)
			}
			for _, l := range strings.Split(string(b), "\r\n") {
				if c.Version() != "2.1" && len(l) > maxLineOctets {
					t.Errorf("%s[%d]: line of %d octets", name, i, len(l))
				}
			}
			again, err := Parse(b, nil)
			if err != nil || len(again) != 1 {
				t.Fatalf("%s[%d]: reparse: %v\n%s", name, i, err, b)
			}
			if !reflect.DeepEqual(again[0], c) {
				t.Errorf("%s[%d]: round trip differs\n%s", name, i, b)
			}
		}
	}
}

func TestWrite(t *testing.T) {
	c := New("4.0")
	c.AddText("FN", "Zoë; \"Z\"\nSecond")
	c.Add(&Property{Name: "n", Value: JoinComponents("Doe", "Zoë", "", "", "")})
	c.Add(&Property{Name: "TEL", Params: Params{"TYPE": {"work,voice"}, "X-NOTE": {"a \"b\"\nc"}}, Value: "+1 555"})
	c.AddText("NOTE", strings.Repeat("é", 60))
	b, err := c.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	want := "BEGIN:VCARD\r\nVERSION:4.0\r\nFN:Zoë\\; \"Z\"\\nSecond\r\nN:Doe;Zoë;;;\r\n" +
		"TEL;TYPE=\"work,voice\";X-NOTE=a ^'b^'^nc:+1 555\r\n"
	if !strings.HasPrefix(string(b), want) {
		t.Fatalf("got\n%q\nwant prefix\n%q", b, want)
	}
	cs, err := Parse(b, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(cs[0], c) {
		t.Errorf("round trip differs: %+v", cs[0].Properties)
	}
	if got := cs[0].Text("NOTE"); got != strings.Repeat("é", 60) {
		t.Errorf("folded UTF-8 NOTE = %q", got)
	}

	old := New("3.0")
	old.Add(&Property{Name: "X-A", Params: Params{"X-P": {`"`}}, Value: "v"})
	if _, err := old.Bytes(); err == nil {
		t.Error("quote in 3.0 parameter accepted")
	}
	bad := &Card{Properties: []*Property{{Name: "BAD NAME", Value: "x"}}}
	if _, err := bad.Bytes(); err == nil {
		t.Error("bad name accepted")
	}
}

func TestWrite21(t *testing.T) {
	c := New("2.1")
	c.AddText("N", "")
	c.Add(&Property{Name: "TEL", Params: Params{"TYPE": {"CELL"}}, Value: "+1 555"})
	c.Add(&Property{Name: "NOTE", Value: "Grüße\r\nline 2"})
	b, err := c.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	want := "BEGIN:VCARD\r\nVERSION:2.1\r\nN:\r\nTEL;CELL:+1 555\r\n" +
		"NOTE;CHARSET=UTF-8;ENCODING=QUOTED-PRINTABLE:Gr=C3=BC=C3=9Fe=0D=0Aline 2\r\nEND:VCARD\r\n"
	if string(b) != want {
		t.Fatalf("got\n%q\nwant\n%q", b, want)
	}
	cs, err := Parse(b, nil)
	if err != nil || !reflect.DeepEqual(cs[0], c) {
		t.Fatalf("round trip: %v %+v", err, cs)
	}
}

// TestWriteBinaryLineBreaks is issue #179 W7: vCard 2.1 binary values
// were written as they stood, so a CR or LF in one ended the line and
// the rest was read back as a property of its own.
func TestWriteBinaryLineBreaks(t *testing.T) {
	for _, tc := range []struct{ version, enc, val string }{
		{"2.1", "BASE64", "AAAA\rX-EVIL:1"},
		{"2.1", "BASE64", "AAAA\nX-EVIL:1"},
		{"2.1", "b", "AAAA\r\nX-EVIL:1"},
		{"3.0", "b", "AAAA\r\nX-EVIL:1"},
		{"4.0", "B", "AAAA\nX-EVIL:1"},
	} {
		c := New(tc.version)
		c.Add(&Property{Name: "PHOTO", Params: Params{"ENCODING": {tc.enc}}, Value: tc.val})
		b, err := c.Bytes()
		if err != nil {
			t.Fatalf("%s %q: %v", tc.version, tc.val, err)
		}
		if bytes.Contains(b, []byte("\r\nX-EVIL")) || bytes.Count(b, []byte("\r")) != bytes.Count(b, []byte("\r\n")) || bytes.Count(b, []byte("\n")) != bytes.Count(b, []byte("\r\n")) {
			t.Errorf("%s %q: written as %q", tc.version, tc.val, b)
		}
		cs, err := Parse(b, nil)
		if err != nil || len(cs) != 1 {
			t.Fatalf("%s %q: re-read: %v", tc.version, tc.val, err)
		}
		if cs[0].Get("X-EVIL") != nil {
			t.Errorf("%s %q: X-EVIL injected: %q", tc.version, tc.val, b)
		}
		if got := cs[0].Get("PHOTO"); got == nil || strings.ContainsAny(got.Value, "\r\n\\") {
			t.Errorf("%s %q: PHOTO read back as %+v", tc.version, tc.val, got)
		}
	}
}

func TestDecoderRecovers(t *testing.T) {
	in := "junk before\nBEGIN:VCARD\nVERSION:3.0\nFN:One\nEND:VCARD\n" +
		"BEGIN:VCARD\nVERSION:3.0\nthis line has no colon\nFN:Bad\nEND:VCARD\n" +
		"BEGIN:VCARD\nVERSION:2.1\nAGENT:\nBEGIN:VCARD\nFN:Nested\nEND:VCARD\nFN:Three\nEND:VCARD\n" +
		"BEGIN:VCARD\nFN:Unterminated\n"
	d := NewDecoder(strings.NewReader(in), nil)
	var names []string
	var errs []error
	for {
		c, err := d.Decode()
		if err == io.EOF {
			break
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		names = append(names, c.FormattedName())
	}
	if !reflect.DeepEqual(names, []string{"One", "Three"}) {
		t.Errorf("names = %q", names)
	}
	var se *SyntaxError
	if len(errs) != 2 || !errors.As(errs[0], &se) || se.Line != 8 || !errors.As(errs[1], &se) {
		t.Errorf("errs = %v", errs)
	}
	if _, err := Parse([]byte(in), nil); err == nil {
		t.Error("Parse accepted a bad card")
	}
}

func TestLimits(t *testing.T) {
	card := func(body string) []byte { return []byte("BEGIN:VCARD\r\nVERSION:3.0\r\n" + body + "END:VCARD\r\n") }
	cases := []struct {
		name string
		in   []byte
		opt  *Options
	}{
		{"line", card("NOTE:" + strings.Repeat("a", 100) + "\r\n"), &Options{MaxLineLength: 64}},
		{"folded line", card("NOTE:" + strings.Repeat("a\r\n ", 100) + "\r\n"), &Options{MaxLineLength: 64}},
		{"properties", card(strings.Repeat("X-A:b\r\n", 11)), &Options{MaxProperties: 10}},
		{"card size", card(strings.Repeat("X-A:bbbbbbbbbb\r\n", 20)), &Options{MaxCardSize: 100}},
		{"cards", bytes.Repeat(card(""), 4), &Options{MaxCards: 3}},
		{"depth", card(strings.Repeat("BEGIN:VCARD\r\n", 5) + strings.Repeat("END:VCARD\r\n", 5)), &Options{MaxDepth: 4}},
		{"params", card("TEL;HOME;WORK;CELL:1\r\nEMAIL;TYPE=x;PREF=1:a\r\n"), &Options{MaxParams: 4}},
	}
	for _, tc := range cases {
		if _, err := Parse(tc.in, tc.opt); !errors.Is(err, ErrTooLarge) {
			t.Errorf("%s: err = %v, want ErrTooLarge", tc.name, err)
		}
		if _, err := Parse(tc.in, nil); err != nil {
			t.Errorf("%s: default limits: %v", tc.name, err)
		}
		// A negative value means no limit (DECISIONS.md 2026-12-09
		// ~10:40 AM CT, issue #179 W2).
		neg := *tc.opt
		for _, f := range []*int{&neg.MaxLineLength, &neg.MaxCardSize, &neg.MaxProperties, &neg.MaxParams, &neg.MaxCards, &neg.MaxDepth} {
			if *f > 0 {
				*f = -1
			}
		}
		if _, err := Parse(tc.in, &neg); err != nil {
			t.Errorf("%s: negative limit: %v", tc.name, err)
		}
	}
	if _, err := Parse(card("TEL;HOME;WORK;CELL:1\r\nEMAIL;TYPE=x:a\r\n"), &Options{MaxParams: 4}); err != nil {
		t.Errorf("params at the limit: %v", err)
	}
	// MaxLineLength+2 used to wrap at MaxInt, refusing every line.
	if _, err := Parse(card("NOTE:a\r\n"), &Options{MaxLineLength: math.MaxInt}); err != nil {
		t.Errorf("MaxLineLength MaxInt: %v", err)
	}
}

// TestManyParamsAllocs is issue #179 W3: a card of lines like
// "A;x;x;...;x:" allocated about 23 times its size (a string header per
// field, then a Params entry per field), with no limit on parameters.
func TestManyParamsAllocs(t *testing.T) {
	if testing.Short() {
		t.Skip("16 MiB input")
	}
	line := "A" + strings.Repeat(";x", 1<<15) + ":\r\n"
	var in bytes.Buffer
	in.WriteString("BEGIN:VCARD\r\nVERSION:3.0\r\n")
	for in.Len()+len(line) < DefaultMaxCardSize-64 {
		in.WriteString(line)
	}
	in.WriteString("END:VCARD\r\n")
	data := in.Bytes()

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	_, err := Parse(data, nil)
	runtime.ReadMemStats(&after)
	if !errors.Is(err, ErrTooLarge) {
		t.Errorf("err = %v, want ErrTooLarge", err)
	}
	// The first line is over the limit; reading it costs a few copies
	// of it, never a multiple of the input.
	if got := after.TotalAlloc - before.TotalAlloc; got > uint64(len(data)) {
		t.Errorf("Parse of %d bytes allocated %d bytes", len(data), got)
	}

	// Empty fields count for nothing but must not be split into a
	// slice either: one 8 MiB line of ";" in the head costs no more
	// than a line of the same length that is all value.
	allocs := func(body string) uint64 {
		in := []byte("BEGIN:VCARD\r\nVERSION:3.0\r\n" + body + "\r\nEND:VCARD\r\n")
		runtime.GC()
		runtime.ReadMemStats(&before)
		_, err := Parse(in, nil)
		runtime.ReadMemStats(&after)
		if err != nil {
			t.Errorf("%.10q...: %v", body, err)
		}
		return after.TotalAlloc - before.TotalAlloc
	}
	n := DefaultMaxLineLength - 8
	value := allocs("A:" + strings.Repeat("x", n))
	empty := allocs("A" + strings.Repeat(";", n) + ":")
	if empty > value+uint64(n)/4 {
		t.Errorf("a line of %d empty fields allocated %d bytes, a value of the same size %d", n, empty, value)
	}
}

func TestQPSoftBreaks(t *testing.T) {
	// A dangling "=" must not swallow END:VCARD and the cards after it.
	in := "BEGIN:VCARD\r\nVERSION:2.1\r\nNOTE;QUOTED-PRINTABLE:abc=\r\nEND:VCARD\r\n" +
		"BEGIN:VCARD\r\nVERSION:2.1\r\nFN:next\r\nEND:VCARD\r\n"
	cs, err := Parse([]byte(in), nil)
	if err != nil || len(cs) != 2 {
		t.Fatalf("got %d cards, %v", len(cs), err)
	}
	if got := cs[0].Text("NOTE"); got != "abc=" {
		t.Errorf("NOTE = %q", got)
	}
	if got := cs[1].FormattedName(); got != "next" {
		t.Errorf("second card = %q", got)
	}
	// A soft break keeps the next line's leading whitespace.
	in = "BEGIN:VCARD\r\nVERSION:2.1\r\nNOTE;QUOTED-PRINTABLE:one=\r\n two\r\nEND:VCARD\r\n"
	cs, err = Parse([]byte(in), nil)
	if err != nil || cs[0].Text("NOTE") != "one two" {
		t.Errorf("NOTE = %q, %v", cs[0].Text("NOTE"), err)
	}
}

func TestMaxDepth(t *testing.T) {
	nest := func(n int) []byte {
		return []byte(strings.Repeat("BEGIN:VCARD\r\n", n) + "FN:x\r\n" + strings.Repeat("END:VCARD\r\n", n))
	}
	if _, err := Parse(nest(3), &Options{MaxDepth: 3}); err != nil {
		t.Errorf("3 open cards with MaxDepth 3: %v", err)
	}
	if _, err := Parse(nest(4), &Options{MaxDepth: 3}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("4 open cards with MaxDepth 3: %v", err)
	}
}

func TestCharsets(t *testing.T) {
	in := "BEGIN:VCARD\nVERSION:2.1\nFN;CHARSET=ISO-8859-1:M\xfcller\nNOTE:caf\xe9\nX-A;CHARSET=no-such:ok\xff\nEND:VCARD\n"
	cs, err := Parse([]byte(in), nil)
	if err != nil {
		t.Fatal(err)
	}
	c := cs[0]
	if c.Text("FN") != "Müller" || c.Text("NOTE") != "café" || c.Text("X-A") != "ok\uFFFD" {
		t.Errorf("got %q %q %q", c.Text("FN"), c.Text("NOTE"), c.Text("X-A"))
	}
	if c.Get("X-A").Params.Get("charset") != "no-such" {
		t.Error("unknown CHARSET dropped")
	}
}

func TestCardEdit(t *testing.T) {
	c := New("4.0")
	c.AddText("TEL", "1")
	c.AddText("tel", "2")
	if n := c.Remove("Tel"); n != 2 || len(c.Properties) != 1 {
		t.Errorf("Remove = %d, left %d", n, len(c.Properties))
	}
	if c.Get("TEL") != nil || c.Text("TEL") != "" {
		t.Error("TEL still there")
	}
	org := &Card{}
	org.AddText("ORG", "Acme")
	if org.FormattedName() != "Acme" {
		t.Errorf("ORG fallback = %q", org.FormattedName())
	}
}
