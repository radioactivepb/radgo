package widget

import (
	"strings"
	"testing"
)

// #327: a program's Replace (and every edit built on it) that would pass
// SetMaxLength is refused whole; it never cuts the end of the rewritten
// span, which is the user's own text.

func TestMaxLength327FindReplaceAll(t *testing.T) {
	a := NewTextArea()
	src := "a hello world a" // 15 runes
	a.SetText(src)
	a.SetMaxLength(16)
	f := NewFindBar(a, nil)
	r, _ := newTestRoot(t, 700, 400, f)
	_ = r.Frame()
	f.SetQuery("a")
	f.SetReplacement("bbbbbbbbbb")
	if n := f.ReplaceAll(); n != 0 || a.Text() != src {
		t.Fatalf("ReplaceAll past MaxLength: n=%d text %q, want 0 and %q unchanged", n, a.Text(), src)
	}
	if a.CanUndo() {
		t.Fatal("refused ReplaceAll left an undo step")
	}
	// One that fits still goes in.
	f.SetReplacement("b")
	if n := f.ReplaceAll(); n != 2 || a.Text() != "b hello world b" {
		t.Fatalf("ReplaceAll that fits: n=%d text %q", n, a.Text())
	}
}

func TestMaxLength327FindReplaceOne(t *testing.T) {
	a := NewTextArea()
	a.SetText("a x a")
	a.SetMaxLength(6)
	f := NewFindBar(a, nil)
	r, _ := newTestRoot(t, 700, 400, f)
	_ = r.Frame()
	f.SetQuery("a")
	f.SetReplacement("ccc")
	a.Select(0, 1)
	f.Replace()
	if s, e := a.Selection(); a.Text() != "a x a" || s != 0 || e != 1 {
		t.Fatalf("Replace past MaxLength: text %q sel %d,%d; want unchanged, match still selected", a.Text(), s, e)
	}
}

func TestMaxLength327ReplaceRefusedCaret(t *testing.T) {
	a := NewTextArea()
	a.SetText("abcdef")
	a.SetMaxLength(8)
	a.Select(5, 5) // between e and f
	a.Replace(0, 0, "XYZW")
	if s, e := a.Selection(); a.Text() != "abcdef" || s != 5 || e != 5 || a.CanUndo() {
		t.Fatalf("refused Replace: text %q sel %d,%d undo %v", a.Text(), s, e, a.CanUndo())
	}
	a.Replace(0, 0, "XY") // fits exactly
	if s, e := a.Selection(); a.Text() != "XYabcdef" || s != 7 || e != 7 {
		t.Fatalf("Replace that fits: text %q sel %d,%d, want caret 7", a.Text(), s, e)
	}
	a.Undo()
	if s, _ := a.Selection(); a.Text() != "abcdef" || s != 5 {
		t.Fatalf("undo: text %q caret %d", a.Text(), s)
	}
	a.Redo()
	if s, _ := a.Selection(); s != 7 {
		t.Fatalf("redo: caret %d, want 7", s)
	}
}

// A text over the limit (SetText is not limited) can still be edited
// by Replace when the edit does not lengthen it.
func TestMaxLength327OverLongText(t *testing.T) {
	a := NewTextArea()
	a.SetText("0123456789")
	a.SetMaxLength(4)
	a.Replace(0, 3, "ab")
	if a.Text() != "ab3456789" {
		t.Fatalf("shrinking Replace on an over-long text: %q", a.Text())
	}
	a.Replace(0, 2, "xyz")
	if a.Text() != "ab3456789" {
		t.Fatalf("lengthening Replace on an over-long text went in: %q", a.Text())
	}
}

func TestMaxLength327TextField(t *testing.T) {
	f := NewTextField("")
	f.SetText("hello")
	f.SetMaxLength(6)
	f.Replace(0, 5, "goodbye")
	if f.Text() != "hello" {
		t.Fatalf("TextField Replace past MaxLength: %q", f.Text())
	}
	f.Replace(0, 5, "byebye")
	if f.Text() != "byebye" {
		t.Fatalf("TextField Replace that fits: %q", f.Text())
	}
}

func TestMaxLength327TextCommands(t *testing.T) {
	a := NewTextArea()
	a.SetText("one\ntwo\nthree")
	a.SetMaxLength(15)
	a.Select(0, len(a.Text()))
	a.IndentLines()
	if s, e := a.Selection(); a.Text() != "one\ntwo\nthree" || s != 0 || e != 13 {
		t.Fatalf("IndentLines past MaxLength: %q sel %d,%d", a.Text(), s, e)
	}
	a.ToggleLinePrefix("# ")
	if a.Text() != "one\ntwo\nthree" {
		t.Fatalf("ToggleLinePrefix past MaxLength: %q", a.Text())
	}
	a.Select(4, 7)
	a.WrapSelection("**", "**", "")
	if s, e := a.Selection(); a.Text() != "one\ntwo\nthree" || s != 4 || e != 7 {
		t.Fatalf("WrapSelection past MaxLength: %q sel %d,%d", a.Text(), s, e)
	}
	a.InsertLink("x", "https://example.com")
	if a.Text() != "one\ntwo\nthree" {
		t.Fatalf("InsertLink past MaxLength: %q", a.Text())
	}
	a.SetMaxLength(16)
	a.Select(0, 3)
	a.IndentLines() // one tab fits
	if a.Text() != "\tone\ntwo\nthree" {
		t.Fatalf("IndentLines that fits: %q", a.Text())
	}
	a.OutdentLines()
	if a.Text() != "one\ntwo\nthree" {
		t.Fatalf("OutdentLines: %q", a.Text())
	}
	if !strings.Contains(a.Text(), "three") {
		t.Fatal("user text lost")
	}
}

// The user's paste keeps being cut to fit, as before.
func TestMaxLength327PasteStillCut(t *testing.T) {
	a := NewTextArea()
	r, _ := newTestRoot(t, 400, 300, a)
	a.SetMaxLength(5)
	r.SetFocus(a)
	r.SetClipboard("abcdefgh")
	a.Paste()
	if s, _ := a.Selection(); a.Text() != "abcde" || s != 5 {
		t.Fatalf("paste: %q caret %d", a.Text(), s)
	}
}
