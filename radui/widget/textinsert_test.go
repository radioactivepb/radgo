package widget

import (
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radui/window"
)

const (
	family = "\U0001F468\u200D\U0001F469\u200D\U0001F467\u200D\U0001F466" // 7 code points
	flagUS = "\U0001F1FA\U0001F1F8"                                       // 2 code points
	thumbs = "\U0001F44D\U0001F3FD"                                       // 2 code points
)

func TestInsertTextField(t *testing.T) {
	f := NewTextField("")
	f.SetText("hello world")
	changes := 0
	f.OnChange = func(string) { changes++ }
	f.Select(5, 5)
	if !InsertText(f, thumbs) {
		t.Fatal("InsertText refused")
	}
	if got, want := f.Text(), "hello"+thumbs+" world"; got != want {
		t.Fatalf("text %q, want %q", got, want)
	}
	if a, b := f.Selection(); a != 5+len(thumbs) || b != a {
		t.Fatalf("caret %d,%d, want after the insert", a, b)
	}
	if changes != 1 {
		t.Fatalf("OnChange called %d times", changes)
	}
	// Over a selection.
	f.Select(0, 5)
	f.InsertText("bye")
	if got := f.Text(); got != "bye"+thumbs+" world" {
		t.Fatalf("over a selection: %q", got)
	}
	// Line breaks become spaces in a single-line field.
	f.SetText("")
	f.InsertText("a\nb\r\nc")
	if got := f.Text(); got != "a b c" {
		t.Fatalf("single line: %q", got)
	}
}

func TestInsertTextUndoStep(t *testing.T) {
	a := NewTextArea()
	r, _ := newTestRoot(t, 300, 200, a)
	r.SetFocus(a)
	r.Handle(window.TextEvent{Text: "a"})
	r.Handle(window.TextEvent{Text: "b"})
	if !InsertText(a, family) {
		t.Fatal("refused")
	}
	r.Handle(window.TextEvent{Text: "c"})
	if got := a.Text(); got != "ab"+family+"c" {
		t.Fatalf("text %q", got)
	}
	a.Undo()
	if got := a.Text(); got != "ab"+family {
		t.Fatalf("undo typing after the insert: %q", got)
	}
	a.Undo()
	if got := a.Text(); got != "ab" {
		t.Fatalf("the insert is its own undo step: %q", got)
	}
	a.Redo()
	if got := a.Text(); got != "ab"+family {
		t.Fatalf("redo: %q", got)
	}
}

func TestInsertTextRefused(t *testing.T) {
	t.Run("read-only", func(t *testing.T) {
		f := NewTextField("")
		f.SetText("x")
		f.SetReadOnly(true)
		if InsertText(f, "y") || f.Text() != "x" {
			t.Fatalf("read-only took it: %q", f.Text())
		}
		f.InsertText("y")
		if f.Text() != "x" {
			t.Fatalf("method on read-only: %q", f.Text())
		}
	})
	t.Run("filter", func(t *testing.T) {
		f := NewTextField("")
		f.Filter = unicode.IsDigit
		if InsertText(f, "12a3") || f.Text() != "" {
			t.Fatalf("filter: part went in: %q", f.Text())
		}
		if !InsertText(f, "123") || f.Text() != "123" {
			t.Fatalf("filter allows all: %q", f.Text())
		}
		a := NewTextArea()
		a.Filter = func(r rune) bool { return r != '\n' }
		if InsertText(a, "x\ny") || a.Text() != "" {
			t.Fatalf("area filter on a line break: %q", a.Text())
		}
	})
	t.Run("max length", func(t *testing.T) {
		f := NewTextField("")
		f.SetText("abc")
		f.SetMaxLength(8)
		if InsertText(f, family) || f.Text() != "abc" {
			t.Fatalf("over the limit: %q", f.Text())
		}
		if !InsertText(f, flagUS) || f.Text() != "abc"+flagUS {
			t.Fatalf("within the limit: %q", f.Text())
		}
		// Over a selection the selected text does not count.
		f.Select(0, len(f.Text()))
		if !InsertText(f, family) || f.Text() != family {
			t.Fatalf("replacing a selection: %q", f.Text())
		}
		// A text already over the limit takes nothing more.
		f.SetText("123456789")
		if InsertText(f, "x") {
			t.Fatal("took text past an over-long text")
		}
	})
	t.Run("empty and nil", func(t *testing.T) {
		if InsertText(nil, "x") {
			t.Fatal("nil widget")
		}
		f := NewTextField("")
		if InsertText(f, "") {
			t.Fatal("empty text")
		}
	})
}

func TestInsertTextNoUndoWhenRefused(t *testing.T) {
	a := NewTextArea()
	a.SetText("abc")
	a.SetMaxLength(4)
	if InsertText(a, flagUS) {
		t.Fatal("took it")
	}
	if a.CanUndo() {
		t.Fatal("a refused insert left an undo step")
	}
}

func TestInsertTextArea(t *testing.T) {
	a := NewTextArea()
	a.SetText("one\ntwo")
	a.Select(3, 3)
	if !InsertText(a, "\r\nx\ry") {
		t.Fatal("refused")
	}
	if got := a.Text(); got != "one\nx\ny\ntwo" {
		t.Fatalf("text %q", got)
	}
	if !InsertText(a, "\xff") || !utf8.ValidString(a.Text()) {
		t.Fatalf("invalid UTF-8 went in as is: %q", a.Text())
	}
}

func TestInsertTextCodeEditor(t *testing.T) {
	c := NewCodeEditor()
	c.SetText("ab")
	c.Select(1, 1)
	changes := 0
	c.OnChange = func() { changes++ }
	if !InsertText(c, family) || c.Text() != "a"+family+"b" || changes == 0 {
		t.Fatalf("text %q, changes %d", c.Text(), changes)
	}
	if a, b := c.Selection(); a != 1+len(family) || b != a {
		t.Fatalf("caret %d,%d", a, b)
	}
	c.Undo()
	if c.Text() != "ab" {
		t.Fatalf("undo: %q", c.Text())
	}
	c.SetReadOnly(true)
	if InsertText(c, "x") || c.Text() != "ab" {
		t.Fatalf("read-only: %q", c.Text())
	}
}

func TestInsertTextRichEditor(t *testing.T) {
	e := NewRichEditor(nil)
	if err := e.SetMarkdown("ab"); err != nil {
		t.Fatal(err)
	}
	e.Select(1, 1)
	if !InsertText(e, thumbs) || e.Text() != "a"+thumbs+"b" {
		t.Fatalf("text %q", e.Text())
	}
	e.SetMaxLength(5)
	if InsertText(e, family) || e.Text() != "a"+thumbs+"b" {
		t.Fatalf("over the limit: %q", e.Text())
	}
	e.SetMaxLength(0)
	e.SetReadOnly(true)
	if InsertText(e, "x") || e.Text() != "a"+thumbs+"b" {
		t.Fatalf("read-only: %q", e.Text())
	}
	var ti TextInserter = e
	_ = ti
}

// otherInserter is a TextInserter from outside the package.
type otherInserter struct {
	Label
	got string
	ro  bool
}

func (o *otherInserter) InsertText(s string) { o.got += s }
func (o *otherInserter) ReadOnly() bool      { return o.ro }

// textSink takes typed text only.
type textSink struct {
	Label
	got string
}

func (s *textSink) Event(e Event) bool {
	if t, ok := e.(*TextEvent); ok {
		s.got += t.Text
		return true
	}
	return false
}

func TestInsertTextOtherWidgets(t *testing.T) {
	o := &otherInserter{}
	if !InsertText(o, "x") || o.got != "x" {
		t.Fatalf("TextInserter: %q", o.got)
	}
	o.ro = true
	if InsertText(o, "y") || o.got != "x" {
		t.Fatalf("read-only TextInserter: %q", o.got)
	}
	s := &textSink{}
	if !InsertText(s, "z") || s.got != "z" {
		t.Fatalf("TextEvent: %q", s.got)
	}
	if InsertText(NewLabel("x"), "z") {
		t.Fatal("a Label took text")
	}
}

// A paste cut at MaxLength never splits a grapheme cluster.
func TestMaxLengthCutsAtGrapheme(t *testing.T) {
	cases := []struct {
		name  string
		max   int
		paste string
		want  string
	}{
		{"family whole", 9, "ab" + family, "ab" + family},
		{"family cut", 8, "ab" + family, "ab"},
		{"flag pair", 3, flagUS + flagUS, flagUS},
		{"flag half", 4, "a" + flagUS + flagUS, "a" + flagUS},
		{"skin tone", 4, "ab" + thumbs, "ab" + thumbs},
		{"skin tone cut", 3, "ab" + thumbs, "ab"},
		{"combining mark", 2, "ae\u0301", "a"},
		{"plain", 3, "abcdef", "abc"},
		{"nothing fits", 1, family, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			for _, multi := range []bool{false, true} {
				var ed *editor
				var w Widget
				if multi {
					a := NewTextArea()
					ed, w = &a.ed, a
				} else {
					f := NewTextField("")
					ed, w = &f.ed, f
				}
				ed.maxLen = c.max
				ed.paste(c.paste)
				if ed.text != c.want {
					t.Fatalf("%T: paste %q with max %d: %q, want %q", w, c.paste, c.max, ed.text, c.want)
				}
				// Typing goes through the same cut.
				ed.setText("")
				ed.typed(c.paste)
				if ed.text != c.want {
					t.Fatalf("%T: typed %q with max %d: %q, want %q", w, c.paste, c.max, ed.text, c.want)
				}
			}
		})
	}
}

func TestCutGraphemes(t *testing.T) {
	s := "x" + family + flagUS + "e\u0301"
	for room := 0; room <= utf8.RuneCountInString(s)+1; room++ {
		got := cutGraphemes(s, room)
		if !strings.HasPrefix(s, got) || utf8.RuneCountInString(got) > room {
			t.Fatalf("room %d: %q", room, got)
		}
		switch got {
		case "", "x", "x" + family, "x" + family + flagUS, s:
		default:
			t.Fatalf("room %d: cut inside a cluster: %q", room, got)
		}
	}
}

// A deletion in a text already over MaxLength goes through (review of
// the grapheme cut: an empty s must not count as "nothing fits").
func TestMaxLengthDeleteOverLong(t *testing.T) {
	f := NewTextField("")
	f.SetText("abcdefgh")
	f.SetMaxLength(3)
	if !f.ed.replace(7, 8, "", kindDelete) || f.Text() != "abcdefg" {
		t.Fatalf("delete in an over-long field: %q", f.Text())
	}
	// Typing over a selection where nothing fits keeps the selection.
	f.ed.anchor, f.ed.caret = 0, 1
	f.ed.typed(family)
	if f.Text() != "abcdefg" {
		t.Fatalf("typed over a selection: %q", f.Text())
	}
}

// Tab over lines in an over-long area that the limit refuses leaves the
// caret inside the text.
func TestTabRefusedKeepsCaret(t *testing.T) {
	a := NewTextArea()
	a.SetText("abcde\nf\ng")
	a.SetMaxLength(5)
	a.Select(6, 9)
	a.ed.tabKey(false)
	if a.Text() != "abcde\nf\ng" {
		t.Fatalf("text %q", a.Text())
	}
	if s, e := a.Selection(); s > len(a.Text()) || e > len(a.Text()) {
		t.Fatalf("selection %d,%d past the text", s, e)
	}
}

// Tab over lines that only partly fit the limit is refused whole, not
// cut (a cut would drop the end of the lines).
func TestTabPartlyFitsRefused(t *testing.T) {
	a := NewTextArea()
	a.SetText("abcde\nf\ng")
	a.SetMaxLength(10)
	a.Select(6, 9)
	a.ed.tabKey(false)
	if a.Text() != "abcde\nf\ng" {
		t.Fatalf("text %q", a.Text())
	}
	if s, e := a.Selection(); s > len(a.Text()) || e > len(a.Text()) {
		t.Fatalf("selection %d,%d past the text", s, e)
	}
	// With room it indents both lines.
	a.SetMaxLength(11)
	a.ed.tabKey(false)
	if want := "abcde\n" + a.ed.indent + "f\n" + a.ed.indent + "g"; a.Text() != want {
		t.Fatalf("text %q, want %q", a.Text(), want)
	}
}

// InsertText drops a composition in progress in every text widget.
func TestInsertTextDropsPreedit(t *testing.T) {
	c := NewCodeEditor()
	c.preedit, c.held = "ka", "ka"
	if !InsertText(c, "x") || c.preedit != "" || c.held != "" {
		t.Fatalf("CodeEditor: preedit %q held %q", c.preedit, c.held)
	}
	e := NewRichEditor(nil)
	e.area.ed.preedit, e.area.ed.held = "ka", "ka"
	if !InsertText(e, "x") || e.area.ed.preedit != "" || e.area.ed.held != "" {
		t.Fatalf("RichEditor: preedit %q held %q", e.area.ed.preedit, e.area.ed.held)
	}
	f := NewTextField("")
	f.ed.preedit, f.ed.held = "ka", "ka"
	if !InsertText(f, "x") || f.ed.preedit != "" || f.ed.held != "" {
		t.Fatalf("TextField: preedit %q held %q", f.ed.preedit, f.ed.held)
	}
}
