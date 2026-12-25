package docx

import (
	"bytes"
	"testing"
)

func TestSectionBreakRoundTrip(t *testing.T) {
	for _, c := range []struct{ in, want SectionBreak }{
		{BreakNextPage, BreakNextPage},
		{BreakContinuous, BreakContinuous},
		{BreakEvenPage, BreakEvenPage},
		{BreakOddPage, BreakOddPage},
		{BreakNextColumn, BreakNextColumn},
		{"nextPage", BreakNextPage}, // Word's name of the default
		{"sideways", BreakNextPage},
	} {
		d := &Document{Section: &Section{Break: c.in}}
		d.Add(&Paragraph{SectionEnd: &Section{Break: c.in}, Runs: []Run{Text("one")}}, Para(Text("two")))
		var buf bytes.Buffer
		if err := d.Write(&buf); err != nil {
			t.Fatal(err)
		}
		back := readBytes(t, buf.Bytes())
		if got := back.Section.Break; got != c.want {
			t.Errorf("%q: last section reads %q, want %q", c.in, got, c.want)
		}
		if got := back.Blocks[0].(*Paragraph).SectionEnd.Break; got != c.want {
			t.Errorf("%q: first section reads %q, want %q", c.in, got, c.want)
		}
	}
}

func TestNilTextOptions(t *testing.T) {
	d := &Document{}
	d.Add(Para(Text("Anchor"), Run{TextBox: &TextBox{Blocks: []Block{Para(Text("boxed"))}}}))
	if got := d.TextWith(nil); got != "Anchor\n" || got != d.Text() {
		t.Errorf("TextWith(nil) = %q", got)
	}
	if got := d.MarkdownWith(nil, nil); got != "Anchor\n" || got != d.Markdown(nil) {
		t.Errorf("MarkdownWith(nil, nil) = %q", got)
	}
	opt := &TextOptions{TextBoxes: true}
	if got := d.TextWith(opt); got != "Anchor\nboxed\n" {
		t.Errorf("TextWith(TextBoxes) = %q", got)
	}
}
