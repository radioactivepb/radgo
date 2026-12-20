package docx

import (
	"bytes"
	"testing"
)

// Issue #462: a page break inside a paragraph must not join the words
// around it in Text and Markdown.
func TestIssue462PageBreakJoinsWords(t *testing.T) {
	d := &Document{}
	d.Add(Para(Text("last word of page one"), Run{PageBreak: true}, Text("First word of page two")))
	var buf bytes.Buffer
	if err := d.Write(&buf); err != nil {
		t.Fatal(err)
	}
	back, err := Read(bytes.NewReader(buf.Bytes()), int64(buf.Len()), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := back.Text(), "last word of page one\nFirst word of page two\n"; got != want {
		t.Errorf("Text() = %q, want %q", got, want)
	}
	if got, want := back.Markdown(nil), "last word of page one\\\nFirst word of page two\n"; got != want {
		t.Errorf("Markdown() = %q, want %q", got, want)
	}

	pb := Run{PageBreak: true}
	for _, c := range []struct {
		runs []Run
		want string
	}{
		{[]Run{pb, Text("a")}, "a"},
		{[]Run{Text("a"), pb}, "a"},
		{[]Run{Text("a"), pb, pb, Text("b")}, "a\nb"},
		{[]Run{Text("a\n"), pb, Text("b")}, "a\nb"},
		{[]Run{Text("a"), pb, Text("\nb")}, "a\nb"},
		{[]Run{Text("a"), pb, {Text: ""}, Text("b")}, "a\nb"},
	} {
		if got := Para(c.runs...).PlainText(); got != c.want {
			t.Errorf("PlainText(%+v) = %q, want %q", c.runs, got, c.want)
		}
	}
}
