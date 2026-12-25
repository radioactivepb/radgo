package vcard

import (
	"strings"
	"testing"
)

// Issue #429: a 4.0 parameter value kept a lone CR (only CRLF and LF
// became ^n), so a reader that ends lines at CR saw injected lines. Every
// kind of line break is now written as ^n, as encoding/ics does.
func TestIssue429ParamBareCR(t *testing.T) {
	c := New("4.0")
	c.Add(&Property{Name: "TEL", Params: Params{"LABEL": {"x\rEND:VCARD\rBEGIN:VCARD\rFN:evil"}}, Value: "1"})
	b, err := c.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.ReplaceAll(string(b), "\r\n", ""), "\r") {
		t.Fatalf("bare CR written inside a 4.0 parameter value: %q", b)
	}
	want := "BEGIN:VCARD\r\nVERSION:4.0\r\nTEL;LABEL=\"x^nEND:VCARD^nBEGIN:VCARD^nFN:evil\":1\r\nEND:VCARD\r\n"
	if string(b) != want {
		t.Fatalf("got  %q\nwant %q", b, want)
	}
	cards, err := Parse(b, nil)
	if err != nil || len(cards) != 1 {
		t.Fatalf("read back %d cards, %v", len(cards), err)
	}
	if got := cards[0].Get("TEL").Params.Get("LABEL"); got != "x\nEND:VCARD\nBEGIN:VCARD\nFN:evil" {
		t.Fatalf("label read back as %q", got)
	}
}

// The three spellings of a line break give the same output, and other
// versions still refuse them.
func TestIssue429ParamLineBreaks(t *testing.T) {
	for _, in := range []string{"a\rb", "a\nb", "a\r\nb"} {
		got, err := paramValue(in, true, false)
		if err != nil || got != "a^nb" {
			t.Errorf("4.0 %q: got %q, %v", in, got, err)
		}
		if _, err := paramValue(in, false, false); err == nil {
			t.Errorf("3.0 %q: no error", in)
		}
	}
	if got, _ := paramValue("a\r\rb", true, false); got != "a^n^nb" {
		t.Errorf("two CRs: %q", got)
	}
}
