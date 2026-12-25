package widget

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// textCmdEditor is what the tests drive: a TextArea or a CodeEditor.
type textCmdEditor interface {
	Widget
	Text() string
	SetText(string)
	Selection() (int, int)
	Select(anchor, caret int)
	WrapSelection(before, after, placeholder string)
	ToggleLinePrefix(prefix string)
	IndentLines()
	OutdentLines()
	InsertLink(label, url string)
	Undo()
	SetReadOnly(bool)
}

// textCmdEditors returns a TextArea and a CodeEditor in roots, each
// holding src with [s, e) selected. "|" in src marks the selection
// ends (one for a caret).
func textCmdEditors(t *testing.T, src string) []textCmdEditor {
	t.Helper()
	ta := NewTextArea()
	ta.SetIndent("  ")
	ce := NewCodeEditor()
	ce.TabWidth = 2
	var out []textCmdEditor
	for _, ed := range []textCmdEditor{ta, ce} {
		r, _ := newTestRoot(t, 500, 300, ed)
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
		textCmdSet(ed, src)
		out = append(out, ed)
	}
	return out
}

func textCmdSet(ed textCmdEditor, src string) {
	s := strings.Index(src, "|")
	text := strings.Replace(src, "|", "", 1)
	e := strings.Index(text, "|")
	if e < 0 {
		e = s
	}
	text = strings.Replace(text, "|", "", 1)
	ed.SetText(text)
	ed.Select(s, e)
}

// textCmdShow returns ed's text with the selection marked by "|".
func textCmdShow(ed textCmdEditor) string {
	t := ed.Text()
	s, e := ed.Selection()
	if s == e {
		return t[:s] + "|" + t[s:]
	}
	return t[:s] + "|" + t[s:e] + "|" + t[e:]
}

func TestTextCmdWrapSelection(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"Hello |world|", "Hello **|world|**"},
		{"Hello **|world|**", "Hello |world|"},
		{"Hello |**world**|", "Hello |world|"},
		{"Hello |", "Hello **|bold|**"},
		{"a **|** b", "a ****|bold|**** b"}, // a caret between equal markers is not a selection to unwrap
	} {
		for _, ed := range textCmdEditors(t, tc.in) {
			ed.WrapSelection("**", "**", "bold")
			if got := textCmdShow(ed); got != tc.want {
				t.Errorf("%T %q: got %q, want %q", ed, tc.in, got, tc.want)
			}
			ed.Undo()
			if got := ed.Text(); got != strings.ReplaceAll(tc.in, "|", "") {
				t.Errorf("%T %q: undo gave %q: not one step", ed, tc.in, got)
			}
		}
	}
}

func TestTextCmdLinePrefix(t *testing.T) {
	for _, tc := range []struct{ in, prefix, want string }{
		{"one|\ntwo", "# ", "# one|\ntwo"},
		{"# one|\ntwo", "# ", "one|\ntwo"},
		{"|one\n\ntwo|\nthree", "- ", "- one\n\n- two|\nthree"},
		{"|- one\n\n- two|", "- ", "one\n\ntwo|"},
		{"|one\n|two", "> ", "> one|\ntwo"}, // ending at a line start leaves that line out
		{"|", "# ", "# |"},
	} {
		for _, ed := range textCmdEditors(t, tc.in) {
			ed.ToggleLinePrefix(tc.prefix)
			if got := textCmdShow(ed); got != tc.want {
				t.Errorf("%T %q %q: got %q, want %q", ed, tc.in, tc.prefix, got, tc.want)
			}
		}
	}
}

func TestTextCmdIndent(t *testing.T) {
	for _, ed := range textCmdEditors(t, "a\nb|c\n\nd|\ne") {
		ed.IndentLines()
		if got := textCmdShow(ed); got != "a\n|  bc\n\n  d|\ne" {
			t.Errorf("%T indent: %q", ed, got)
		}
		ed.OutdentLines()
		ed.OutdentLines() // nothing left to take off: no change
		if got := ed.Text(); got != "a\nbc\n\nd\ne" {
			t.Errorf("%T outdent: %q", ed, got)
		}
	}
	for _, ed := range textCmdEditors(t, "\tx|\n y") {
		ed.OutdentLines()
		if got := ed.Text(); got != "x\n y" {
			t.Errorf("%T outdent tab: %q", ed, got)
		}
	}
}

func TestTextCmdInsertLink(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"see |docs| now", "see [docs](|https://|) now"},
		{"see |", "see [text](|https://|)"},
	} {
		for _, ed := range textCmdEditors(t, tc.in) {
			ed.InsertLink("text", "https://")
			if got := textCmdShow(ed); got != tc.want {
				t.Errorf("%T %q: got %q, want %q", ed, tc.in, got, tc.want)
			}
		}
	}
}

func TestTextCmdReadOnly(t *testing.T) {
	for _, ed := range textCmdEditors(t, "a |b|") {
		ed.SetReadOnly(true)
		ed.WrapSelection("*", "*", "")
		ed.ToggleLinePrefix("# ")
		ed.IndentLines()
		ed.InsertLink("x", "y")
		if ed.Text() != "a b" {
			t.Errorf("%T read-only changed to %q", ed, ed.Text())
		}
	}
}

func TestTextCmdListMarker(t *testing.T) {
	for _, tc := range []struct {
		line, lead, next string
		ok               bool
	}{
		{"- item", "- ", "- ", true},
		{"  * item", "  * ", "  * ", true},
		{"9. item", "9. ", "10. ", true},
		{"3) item", "3) ", "4) ", true},
		{"- [x] done", "- [x] ", "- [ ] ", true},
		{"1. [ ] todo", "1. [ ] ", "2. [ ] ", true},
		{"> quote", "> ", "> ", true},
		{">> nested", ">> ", ">> ", true},
		{"> > nested", "> > ", "> > ", true},
		{"* * *", "", "", false},
		{"- - -", "", "", false},
		{"* *", "* ", "* ", true},
		{"-item", "", "", false},
		{"1.5 apples", "", "", false},
		{"1234567890. x", "", "", false},
		{"text", "", "", false},
	} {
		lead, next, ok := listMarker(tc.line)
		if lead != tc.lead || next != tc.next || ok != tc.ok {
			t.Errorf("%q: got %q %q %v, want %q %q %v", tc.line, lead, next, ok, tc.lead, tc.next, tc.ok)
		}
	}
}

func TestTextCmdContinueLists(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"- one|", "- one\n- |"},
		{"1. one|\nx", "1. one\n2. |\nx"},
		{"- [x] done|", "- [x] done\n- [ ] |"},
		{"> said|", "> said\n> |"},
		{"a\n- |", "a\n|"},         // an empty item ends the list
		{"- o|ne|", "- o\n- |"},    // a selection is replaced
		{"-| one", "-\n| one"},     // inside the marker: a plain break
		{"plain|", "plain\n|"},     // not a list
		{"  - x|", "  - x\n  - |"}, // nested
	} {
		for _, ed := range textCmdEditors(t, tc.in) {
			switch e := ed.(type) {
			case *TextArea:
				e.ContinueLists = true
			case *CodeEditor:
				e.ContinueLists = true
				e.NoAutoIndent = true
			}
			ed.Event(&KeyEvent{Key: window.KeyEnter, Pressed: true})
			want := tc.want
			if _, ok := ed.(*CodeEditor); ok && tc.in == "-| one" {
				want = "-\n| one" // NoAutoIndent: the same
			}
			if got := textCmdShow(ed); got != want {
				t.Errorf("%T %q: got %q, want %q", ed, tc.in, got, want)
			}
		}
	}
	// Off by default.
	for _, ed := range textCmdEditors(t, "- one|") {
		ed.Event(&KeyEvent{Key: window.KeyEnter, Pressed: true})
		if _, ok := ed.(*TextArea); ok && ed.Text() != "- one\n" {
			t.Errorf("%T continued with ContinueLists off: %q", ed, ed.Text())
		}
	}
}

func TestTextCmdCRLF(t *testing.T) {
	c := NewCodeEditor()
	c.ContinueLists = true
	r, _ := newTestRoot(t, 500, 300, c)
	_ = r.Frame()
	c.SetText("- a\r\n- b")
	c.Select(0, len(c.Text()))
	c.ToggleLinePrefix("- ")
	if got := c.Text(); got != "a\r\nb" {
		t.Fatalf("CRLF prefix: %q", got)
	}
	c.SetText("- a\r\nx")
	c.Select(3, 3)
	c.Event(&KeyEvent{Key: window.KeyEnter, Pressed: true})
	if got := c.Text(); got != "- a\r\n- \r\nx" {
		t.Fatalf("CRLF continue: %q", got)
	}
}

// scrollSyncLong builds a long Markdown note of sections.
func scrollSyncLong() string {
	var sb strings.Builder
	for i := 1; i <= 40; i++ {
		fmt.Fprintf(&sb, "## Section %d\n\nSome text for section %d that runs on for a while.\n\n", i, i)
	}
	return sb.String()
}

func TestScrollSync(t *testing.T) {
	src := scrollSyncLong()
	ed := NewTextArea()
	ed.SetText(src)
	md := NewMarkdownView(src)
	sv := NewScrollView(Padded(PadXY(24, 16), md))
	r, _ := newTestRoot(t, 900, 400, NewSplitView(Horizontal, ed, sv))
	var edCalls int
	ed.OnScroll = func(gfx.Point) { edCalls++ }
	sync := NewScrollSync(ed, md, sv)
	on := true
	sync.Enabled = func() bool { return on }
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}

	at := strings.Index(src, "## Section 20\n")
	ed.ScrollTo(gfx.Point{Y: ed.TextRect(at).Y + ed.Offset().Y})
	_ = r.Frame()
	if edCalls == 0 {
		t.Error("the editor's own OnScroll was not kept")
	}
	b, _, ok := md.BlockAt(gfx.Point{X: 50, Y: sv.Offset().Y - sync.previewTop() + 4})
	if !ok || !strings.HasPrefix(src[b.Source:], "## Section 20") {
		t.Fatalf("preview top is not section 20 (ok %v)", ok)
	}

	// The preview's Markdown changed just now: its scrolling holds.
	md.SetMarkdown(src + "\nmore\n")
	t0 := md.changedAt
	if t0.IsZero() {
		t.Fatal("SetMarkdown did not note the change")
	}
	sync.now = func() time.Time { return t0 }
	at30 := strings.Index(src, "## Section 30\n")
	_ = r.Frame()
	_, rect, ok := md.SourceBlock(at30)
	if !ok {
		t.Fatal("no block for section 30")
	}
	before := ed.Offset()
	sv.ScrollTo(gfx.Point{Y: sync.previewTop() + rect.Y})
	if ed.Offset() != before {
		t.Error("editor moved during the hold after a preview change")
	}
	sync.now = func() time.Time { return t0.Add(DefaultScrollSyncHold) }
	sv.ScrollTo(gfx.Point{Y: sync.previewTop() + rect.Y + 1})
	_ = r.Frame()
	if top := ed.TextAt(gfx.Point{X: 8, Y: 2}); top < at30-2 || top > at30+20 {
		t.Fatalf("editor top at %d (%q), want near %d", top, src[top:min(len(src), top+20)], at30)
	}

	// The hold starts when the Markdown changes, not at the next scroll
	// callback: a change long ago, with no scrolling since, holds nothing.
	ed.ScrollTo(gfx.Point{})
	_ = r.Frame()
	md.SetMarkdown(src)
	sync.now = func() time.Time { return md.changedAt.Add(10 * time.Second) }
	sv.ScrollTo(gfx.Point{Y: sync.previewTop() + rect.Y})
	_ = r.Frame()
	if top := ed.TextAt(gfx.Point{X: 8, Y: 2}); top < at30-2 || top > at30+20 {
		t.Fatalf("after an old change: editor top at %d, want near %d", top, at30)
	}
	// Setting the same Markdown again is no change.
	was := md.changedAt
	md.SetMarkdown(src)
	if md.changedAt != was {
		t.Error("SetMarkdown with the same source started a hold")
	}

	on = false
	ed.ScrollTo(gfx.Point{})
	if sv.Offset().Y == 0 {
		t.Error("preview followed with Enabled false")
	}
}

// A single * or _ is Italic: the two of a bold text are not taken for it.
func TestWrapSelectionItalicOnBold(t *testing.T) {
	for _, c := range []struct {
		text       string
		a, b       int
		mark, want string
	}{
		{"a **world**", 4, 9, "*", "a ***world***"},
		{"a **world**", 2, 11, "*", "a ***world***"},
		{"a __world__", 4, 9, "_", "a ___world___"},
		{"a ***world***", 5, 10, "*", "a **world**"},
		{"a ***world***", 2, 13, "*", "a **world**"},
		{"a *world*", 3, 8, "*", "a world"},
		{"a *world*", 2, 9, "*", "a world"},
		{"a *world*", 3, 8, "**", "a ***world***"},
		{"a ***world***", 5, 10, "**", "a *world*"},
	} {
		area := NewTextArea()
		area.SetText(c.text)
		area.Select(c.a, c.b)
		area.WrapSelection(c.mark, c.mark, "x")
		code := NewCodeEditor()
		code.SetText(c.text)
		code.Select(c.a, c.b)
		code.WrapSelection(c.mark, c.mark, "x")
		if area.Text() != c.want || code.Text() != c.want {
			t.Errorf("%q [%d:%d] %q: %q and %q, want %q", c.text, c.a, c.b, c.mark, area.Text(), code.Text(), c.want)
		}
	}
}

// A right-to-left line ends at its left edge: probed there, the newline
// skip took the next block.
func TestScrollSyncTopLineRightToLeft(t *testing.T) {
	const n = 10 // the heading put at the editor's top
	for _, block := range []string{"## word\n\n", "## מילה\n\n", "## مرحبا\n\n", "## word מילה\n\n", "## מילה word\n\n"} {
		src := strings.Repeat(block, 60)
		ed := NewTextArea()
		ed.SetText(src)
		pv := NewMarkdownView(src)
		sc := NewScrollView(pv)
		ed.Grow, sc.Grow = 1, 1
		s := NewScrollSync(ed, pv, sc)
		r, _ := newTestRoot(t, 600, 300, Row(ed, sc))
		at := n * len(block)
		ed.ScrollTo(gfx.Point{Y: ed.TextRect(at).Y + ed.Offset().Y})
		r.Layout()
		s.EditorScrolled()
		top := sc.Offset().Y - s.previewTop() + 2
		b, _, ok := pv.BlockAt(gfx.Point{X: pv.Bounds().W / 2, Y: top})
		if !ok || b.Source != at {
			t.Errorf("%q: the editor's top heading is at byte %d, the preview's at %d (%v)", block, at, b.Source, ok)
		}
	}
}
