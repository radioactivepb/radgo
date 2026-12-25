package vcard

import (
	"reflect"
	"strings"
	"testing"
)

// The cases below are faults found by comparing with Evolution's
// libebook-contacts 3.52, Python vobject 0.9.13 and ical.js, on the
// sample exports of ez-vcard.

func decodeOne(t *testing.T, body string) *Card {
	t.Helper()
	cs, err := Parse([]byte("BEGIN:VCARD\r\n"+body+"END:VCARD\r\n"), nil)
	if err != nil || len(cs) != 1 {
		t.Fatalf("%q: %v", body, err)
	}
	return cs[0]
}

// An iPhone export that went through a text-mode conversion ends its
// lines in CR CR LF.
func TestDoubledCR(t *testing.T) {
	cs, err := Parse([]byte("BEGIN:VCARD\r\r\nVERSION:3.0\r\r\nFN:Ann\r\r\nNOTE:a\r\r\n b\r\r\nEND:VCARD\r\r\n"), nil)
	if err != nil || len(cs) != 1 {
		t.Fatal(err)
	}
	if fn, note := cs[0].Text("FN"), cs[0].Text("NOTE"); fn != "Ann" || note != "ab" {
		t.Errorf("FN %q, NOTE %q", fn, note)
	}
}

func TestUnknownEscapeStays(t *testing.T) {
	c := decodeOne(t, "VERSION:2.1\r\nNOTE:C:\\dir\\x a\\,b\\;c\\\\d\\:e\r\n")
	if got, want := c.Text("NOTE"), `C:\dir\x a,b;c\d:e`; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestQuotedValueList(t *testing.T) {
	c := decodeOne(t, "VERSION:4.0\r\nTEL;TYPE=\"voice\",\"home\",x;VALUE=uri:tel:+1\r\n"+
		"ADR;LABEL=\"a: b; c,d\";X-P=\"a\"b:;;s\r\n")
	if got, want := c.Get("TEL").Types(), []string{"voice", "home", "x"}; !reflect.DeepEqual(got, want) {
		t.Errorf("types %q, want %q", got, want)
	}
	adr := c.Get("ADR")
	if got := adr.Params["LABEL"]; !reflect.DeepEqual(got, []string{"a: b; c,d"}) {
		t.Errorf("LABEL %q", got)
	}
	if got := adr.Params["X-P"]; !reflect.DeepEqual(got, []string{`"a"b`}) {
		t.Errorf("malformed list %q", got)
	}

	// Every value of a list counts towards MaxParams.
	in := "BEGIN:VCARD\r\nVERSION:4.0\r\nTEL;TYPE=" + strings.Repeat(`"a",`, 100) + "\"a\":1\r\nEND:VCARD\r\n"
	if _, err := Parse([]byte(in), &Options{MaxParams: 100}); err == nil {
		t.Error("101 values passed MaxParams 100")
	}
	if _, err := Parse([]byte(in), &Options{MaxParams: 101}); err != nil {
		t.Errorf("101 values, MaxParams 101: %v", err)
	}
}

func TestListParamsWrittenUnquoted(t *testing.T) {
	for _, tc := range []struct{ version, want string }{
		{"2.1", "TEL;WORK;VOICE:1\r\n"},
		{"3.0", "TEL;TYPE=WORK,VOICE:1\r\n"},
		{"4.0", "TEL;TYPE=WORK,VOICE:1\r\n"},
	} {
		c := New(tc.version)
		c.Add(&Property{Name: "TEL", Params: Params{"TYPE": {"WORK,VOICE"}}, Value: "1"})
		b, err := c.Bytes()
		if err != nil || !strings.Contains(string(b), tc.want) {
			t.Errorf("%s: %q, %v", tc.version, b, err)
		}
	}
}

// vCard 2.1 has no \n escape: Outlook writes =0D=0A.
func TestLineBreak21(t *testing.T) {
	c := New("2.1")
	c.AddText("NOTE", "one\ntwo \\n is not a break")
	b, err := c.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	want := `NOTE;ENCODING=QUOTED-PRINTABLE:one=0D=0Atwo \\n is not a break` + "\r\n"
	if !strings.Contains(string(b), want) {
		t.Errorf("got %q, want %q", b, want)
	}
	cs, err := Parse(b, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := cs[0].Text("NOTE"); got != c.Text("NOTE") {
		t.Errorf("read back %q", got)
	}
}

// 2.1 ends a base64 value with a blank line.
func TestBinary21(t *testing.T) {
	c := New("2.1")
	c.Add(&Property{Name: "PHOTO", Params: Params{"ENCODING": {"BASE64"}}, Value: strings.Repeat("QUJD", 60)})
	c.AddText("FN", "Ann")
	b, err := c.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "\r\n\r\nFN:Ann") {
		t.Errorf("no blank line after the photo: %q", b)
	}
	for _, line := range strings.Split(string(b), "\r\n") {
		if len(line) > maxLineOctets {
			t.Errorf("line of %d octets", len(line))
		}
	}
	cs, err := Parse(b, nil)
	if err != nil || !reflect.DeepEqual(cs[0], c) {
		t.Errorf("round trip: %v", err)
	}
}

func TestDataURI(t *testing.T) {
	c := decodeOne(t, "VERSION:4.0\r\nPHOTO:data:image/jpeg;base64,QUJD\r\n"+
		"LOGO:DATA:image/png;BASE64\\,QUJD\r\nKEY:data:text/plain,abc\r\nURL:http://example.com/a.jpg\r\n")
	for _, name := range []string{"PHOTO", "LOGO"} {
		if b, err := c.Get(name).Data(); err != nil || string(b) != "ABC" {
			t.Errorf("%s: %q, %v", name, b, err)
		}
	}
	for _, name := range []string{"KEY", "URL"} {
		if _, err := c.Get(name).Data(); err != ErrNotBase64 {
			t.Errorf("%s: %v", name, err)
		}
	}
}
