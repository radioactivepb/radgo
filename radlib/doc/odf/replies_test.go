package odf

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/doc/docx"
	"git.radon.win/radon/radgo/radlib/doc/internal/soffice"
)

// thread is a comment as a test sees it: its text, the text of the
// comment it answers, and whether it is resolved.
func threadList(d *docx.Document) []string {
	text := func(c *docx.Comment) string {
		var s strings.Builder
		for _, b := range c.Blocks {
			if p, ok := b.(*docx.Paragraph); ok {
				for _, r := range p.Runs {
					s.WriteString(r.Text)
				}
			}
		}
		return s.String()
	}
	var out []string
	for _, c := range d.Comments {
		parent := ""
		if p := d.Comments[c.Parent]; p != nil {
			parent = text(p)
		}
		out = append(out, fmt.Sprintf("%s>%s:%v", text(c), parent, c.Done))
	}
	slices.Sort(out)
	return out
}

func commentPara(s string) []docx.Block {
	return []docx.Block{&docx.Paragraph{Runs: []docx.Run{{Text: s}}}}
}

// threadDoc has a resolved thread over a range and a thread on a point,
// with replies that no run marks, one of them to a reply.
func threadDoc() *docx.Document {
	return &docx.Document{
		Blocks: []docx.Block{&docx.Paragraph{Runs: []docx.Run{
			{CommentStart: 1, Text: "hello", CommentEnd: 1},
			{CommentStart: 4, CommentEnd: 4, Text: " world"},
		}}},
		Comments: map[int]*docx.Comment{
			1: {Author: "A", Done: true, Blocks: commentPara("question")},
			2: {Author: "B", Parent: 1, Done: true, Blocks: commentPara("answer")},
			3: {Author: "A", Parent: 2, Blocks: commentPara("thanks")},
			4: {Author: "A", Blocks: commentPara("point")},
			5: {Author: "B", Parent: 4, Blocks: commentPara("reply")},
		},
	}
}

var threadWant = []string{"answer>question:true", "point>:false", "question>:true", "reply>point:false", "thanks>question:false"}

func TestCommentReplies(t *testing.T) {
	var b, flat bytes.Buffer
	if err := WriteText(&b, threadDoc()); err != nil {
		t.Fatal(err)
	}
	if err := WriteFlatText(&flat, threadDoc()); err != nil {
		t.Fatal(err)
	}
	for _, data := range [][]byte{b.Bytes(), flat.Bytes()} {
		d := readODT(t, data)
		if got := threadList(d); !slices.Equal(got, threadWant) {
			t.Errorf("read %q, want %q", got, threadWant)
		}
		// Again, now that the replies have markers of their own.
		var again bytes.Buffer
		if err := WriteText(&again, d); err != nil {
			t.Fatal(err)
		}
		if got := threadList(readODT(t, again.Bytes())); !slices.Equal(got, threadWant) {
			t.Errorf("written again: %q, want %q", got, threadWant)
		}
	}
}

// Parents that go round in a circle, or name nothing, are left out, on
// writing and on reading.
func TestCommentReplyCircle(t *testing.T) {
	d := &docx.Document{
		Blocks: []docx.Block{&docx.Paragraph{Runs: []docx.Run{
			{CommentStart: 1, CommentEnd: 1, Text: "a"}, {CommentStart: 2, CommentEnd: 2, Text: "b"},
			{CommentStart: 3, CommentEnd: 3, Text: "c"},
		}}},
		Comments: map[int]*docx.Comment{
			1: {Parent: 2, Blocks: commentPara("one")},
			2: {Parent: 1, Blocks: commentPara("two")},
			3: {Parent: 9, Blocks: commentPara("three")},
		},
	}
	var b bytes.Buffer
	if err := WriteFlatText(&b, d); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), "loext:parent-name") {
		t.Error("a parent was written")
	}
	src := `<?xml version="1.0"?><office:document ` + xmlns + ` office:version="1.3" office:mimetype="application/vnd.oasis.opendocument.text">` +
		`<office:body><office:text><text:p>` +
		`<office:annotation office:name="a" loext:parent-name="b"><text:p>one</text:p></office:annotation>` +
		`<office:annotation office:name="b" loext:parent-name="a"><text:p>two</text:p></office:annotation>` +
		`<office:annotation office:name="c" loext:parent-name="c"><text:p>three</text:p></office:annotation>` +
		`<office:annotation office:name="d" loext:parent-name="a"><text:p>four</text:p></office:annotation>` +
		`x</text:p></office:text></office:body></office:document>`
	got := readODT(t, []byte(src))
	for id := range got.Comments {
		steps := 0
		for c := got.Comments[id]; c.Parent != 0; c = got.Comments[c.Parent] {
			if steps++; steps > len(got.Comments) {
				t.Fatalf("comment %d: its parents go round", id)
			}
		}
	}
}

// LibreOffice reads the threads of our .odt as its own, and keeps them
// from a .docx. (Its own .docx export of an .odt loses who answers whom,
// in 24.2, so that way is not checked.)
func TestCommentRepliesLibreOffice(t *testing.T) {
	soffice.Path(t)
	var o, w bytes.Buffer
	if err := WriteText(&o, threadDoc()); err != nil {
		t.Fatal(err)
	}
	if err := threadDoc().Write(&w); err != nil {
		t.Fatal(err)
	}
	if got := threadList(readODT(t, soffice.Convert(t, "from.docx", w.Bytes(), "odt"))); !slices.Equal(got, threadWant) {
		t.Errorf("LibreOffice's .odt of our .docx: %q", got)
	}
	if got := threadList(readODT(t, soffice.Convert(t, "from.odt", o.Bytes(), "odt"))); !slices.Equal(got, threadWant) {
		t.Errorf("our .odt through LibreOffice: %q", got)
	}
}
