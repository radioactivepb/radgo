package widget

import (
	"math/rand"
	"regexp"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/window"
)

func newFindCode(t *testing.T, src string) (*FindBar, *CodeEditor, *Root) {
	t.Helper()
	c := NewCodeEditor()
	c.SetText(src)
	f := NewFindBar(c, nil)
	r, _ := newTestRoot(t, 700, 400, f)
	c.Focus()
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	return f, c, r
}

func wantSel(t *testing.T, got1, got2, a, b int) {
	t.Helper()
	if got1 != a || got2 != b {
		t.Fatalf("selection = [%d, %d), want [%d, %d)", got1, got2, a, b)
	}
}

// TestFindBarCodeEditor drives the bar with the keyboard over a
// CodeEditor: open seeded from the selection, step, wrap, count,
// highlight, close (radui-go issue #230).
func TestFindBarCodeEditor(t *testing.T) {
	src := "foo bar\nFoo foo\nfood\n"
	f, c, r := newFindCode(t, src)
	c.Select(4, 7) // "bar"
	press(r, window.KeyF, window.ModPrimary)
	if !f.IsOpen() || f.Query() != "bar" {
		t.Fatalf("open: %v %q", f.IsOpen(), f.Query())
	}
	if r.Focus() != f.query {
		t.Fatalf("focus %T, want the query field", r.Focus())
	}
	if cur, n := f.Matches(); cur != 1 || n != 1 || f.count.Text() != "1 of 1" {
		t.Fatalf("matches %d of %d, %q", cur, n, f.count.Text())
	}
	if c.findMarks == nil {
		t.Fatal("matches not highlighted")
	}
	// Type a new query: the field's text is selected, so it replaces it.
	typeText(r, "foo")
	if f.Query() != "foo" {
		t.Fatalf("query %q", f.Query())
	}
	// Case-insensitive by default: foo, Foo, foo, foo(d). From the old
	// selection start (4) the first is Foo at 8.
	a, b := c.Selection()
	wantSel(t, a, b, 8, 11)
	if f.count.Text() != "2 of 4" {
		t.Fatalf("count %q", f.count.Text())
	}
	press(r, window.KeyEnter, 0)
	a, b = c.Selection()
	wantSel(t, a, b, 12, 15)
	press(r, window.KeyF3, 0)
	press(r, window.KeyF3, 0) // wraps
	a, b = c.Selection()
	wantSel(t, a, b, 0, 3)
	press(r, window.KeyEnter, window.ModShift) // back, wrapping
	a, b = c.Selection()
	wantSel(t, a, b, 16, 19)
	if f.count.Text() != "4 of 4" {
		t.Fatalf("count %q", f.count.Text())
	}
	// Match case with Alt+C (Primary+Alt+C on macOS).
	alt := window.ModAlt
	if macKeys {
		alt |= window.ModPrimary
	}
	press(r, window.KeyC, alt)
	if !f.Options().MatchCase {
		t.Fatal("Alt+C did not toggle match case")
	}
	if _, n := f.Matches(); n != 3 {
		t.Fatalf("match case: %d matches", n)
	}
	press(r, window.KeyW, alt)
	if _, n := f.Matches(); n != 2 {
		t.Fatalf("whole word: %d matches", n)
	}
	// Escape closes, clears the marks and returns focus to the editor.
	press(r, window.KeyEscape, 0)
	if f.IsOpen() || c.findMarks != nil || r.Focus() != c || !f.bar.Hidden() {
		t.Fatalf("after Escape: open %v marks %v focus %T", f.IsOpen(), c.findMarks != nil, r.Focus())
	}
	// F3 still steps while closed.
	c.Select(0, 0)
	press(r, window.KeyF3, 0)
	a, b = c.Selection()
	wantSel(t, a, b, 0, 3)
	if f.IsOpen() {
		t.Fatal("F3 opened the bar")
	}
}

// TestFindBarReplace checks Replace and Replace All in a CodeEditor
// and a TextArea, each one undo step.
func TestFindBarReplace(t *testing.T) {
	const src = "a1 b22 a3\nx a44\n"
	type ed interface {
		Widget
		Text() string
		Undo()
		Select(a, b int)
		Selection() (int, int)
	}
	for _, mk := range []func() ed{
		func() ed { c := NewCodeEditor(); c.SetText(src); return c },
		func() ed { a := NewTextArea(); a.SetText(src); return a },
	} {
		e := mk()
		f := NewFindBar(e, nil)
		r, _ := newTestRoot(t, 700, 400, f)
		e.WidgetBase().Focus()
		r.Frame()
		name := typeName(e)
		f.OpenReplace()
		if f.replRow.Hidden() {
			t.Fatalf("%s: replace row hidden", name)
		}
		f.SetOptions(FindOptions{Regexp: true})
		f.SetQuery(`a(\d+)`)
		f.repl.SetText("<$1>")
		a, b := e.Selection()
		wantSel(t, a, b, 0, 2)
		// Enter in the replacement field replaces and moves on.
		f.repl.Focus()
		press(r, window.KeyEnter, 0)
		if got := e.Text(); got != "<1> b22 a3\nx a44\n" {
			t.Fatalf("%s: after Replace: %q", name, got)
		}
		a, b = e.Selection()
		wantSel(t, a, b, 8, 10)
		if n := f.ReplaceAll(); n != 2 {
			t.Fatalf("%s: ReplaceAll = %d", name, n)
		}
		if got := e.Text(); got != "<1> b22 <3>\nx <44>\n" {
			t.Fatalf("%s: after ReplaceAll: %q", name, got)
		}
		if f.count.Text() != "2 replaced" {
			t.Fatalf("%s: count %q", name, f.count.Text())
		}
		e.Undo()
		if got := e.Text(); got != "<1> b22 a3\nx a44\n" {
			t.Fatalf("%s: undo of ReplaceAll: %q", name, got)
		}
		e.Undo()
		if got := e.Text(); got != src {
			t.Fatalf("%s: undo of Replace: %q", name, got)
		}
		// Plain text: "$" in the replacement is literal.
		f.SetOptions(FindOptions{})
		f.SetQuery("b22")
		f.repl.SetText("$1")
		f.ReplaceAll()
		if got := e.Text(); got != "a1 $1 a3\nx a44\n" {
			t.Fatalf("%s: literal replace: %q", name, got)
		}
	}
}

func typeName(w Widget) string {
	switch w.(type) {
	case *CodeEditor:
		return "CodeEditor"
	case *TextArea:
		return "TextArea"
	}
	return "?"
}

// TestFindBarLiveCount checks that the count follows edits to the
// target a moment later, and that an invalid pattern says so.
func TestFindBarLiveCount(t *testing.T) {
	a := NewTextArea()
	a.SetText("one two one")
	f := NewFindBar(a, nil)
	r, _ := newTestRoot(t, 700, 400, f)
	now := time.Now()
	r.clock = func() time.Time { return now }
	a.Focus()
	f.Open()
	typeText(r, "one")
	if _, n := f.Matches(); n != 2 {
		t.Fatalf("%d matches", n)
	}
	if a.ed.findMarks == nil {
		t.Fatal("TextArea not highlighted")
	}
	a.Replace(0, 0, "one ")
	if _, n := f.Matches(); n != 2 {
		t.Fatal("recounted at once; want after a delay")
	}
	now = now.Add(time.Second)
	r.Frame()
	if _, n := f.Matches(); n != 3 {
		t.Fatalf("after edit: %d matches", n)
	}
	f.SetOptions(FindOptions{Regexp: true})
	f.SetQuery("(")
	if f.Pattern() != nil || f.count.Text() != "Invalid pattern" || a.ed.findMarks != nil {
		t.Fatalf("invalid: %v %q", f.Pattern(), f.count.Text())
	}
	f.Next() // nothing to do, no panic
	f.Close()
	if a.ed.findHook != nil {
		t.Fatal("hook left on the TextArea")
	}
}

// TestFindBarDocView searches the paragraphs of a DocView, which has no
// replacement field.
func TestFindBarDocView(t *testing.T) {
	d := NewDocView(
		Block{Kind: BlockHeading, Level: 1, Spans: []Span{Plain("Alpha title")}},
		Block{Kind: BlockParagraph, Spans: []Span{Plain("beta "), B("alpha"), Plain(" gamma")}},
		Block{Kind: BlockCode, Code: "x := alpha\ny := 2\n"},
	)
	sv := NewScrollView(d)
	f := NewFindBar(d, sv)
	r, _ := newTestRoot(t, 700, 400, f)
	r.Frame()
	f.OpenReplace()
	if !f.replRow.Hidden() || !f.expand.Hidden() {
		t.Fatal("a DocView got a replacement field")
	}
	f.SetQuery("alpha")
	if cur, n := f.Matches(); cur != 1 || n != 3 {
		t.Fatalf("matches %d of %d", cur, n)
	}
	ps, _ := (&docFind{d: d}).paras()
	if len(ps) != 3 {
		t.Fatalf("%d paragraphs", len(ps))
	}
	for i, p := range ps {
		if len(p.marks) != 1 {
			t.Fatalf("paragraph %d: %d marks", i, len(p.marks))
		}
	}
	f.Next()
	if a, b := ps[1].Selection(); a != 5 || b != 10 {
		t.Fatalf("second match selected at [%d, %d)", a, b)
	}
	if a, b := ps[0].Selection(); a != b {
		t.Fatal("first paragraph still selected")
	}
	f.Next()
	if a, b := ps[2].Selection(); a != 5 || b != 10 {
		t.Fatalf("third match selected at [%d, %d)", a, b)
	}
	f.Previous()
	if cur, _ := f.Matches(); cur != 2 {
		t.Fatalf("current %d", cur)
	}
	if n := f.ReplaceAll(); n != 0 {
		t.Fatal("replaced in a DocView")
	}
	f.Close()
	for i, p := range ps {
		if len(p.marks) != 0 {
			t.Fatalf("paragraph %d: marks left", i)
		}
	}
	if r.Focus() != nil && r.Focus() != Widget(d) {
		t.Fatalf("focus %T", r.Focus())
	}
}

// TestFindBarAccess checks the names and states the bar gives screen
// readers.
func TestFindBarAccess(t *testing.T) {
	f, _, r := newFindCode(t, "abc")
	f.OpenReplace()
	f.SetOptions(FindOptions{WholeWord: true})
	r.Frame()
	tr := r.AccessTree("t")
	if find(tr, a11y.RoleToolBar, "Find and replace") == nil {
		t.Error("no toolbar named Find and replace")
	}
	for _, name := range []string{"Find", "Replace with"} {
		if find(tr, a11y.RoleTextField, name) == nil {
			t.Errorf("no text field %q", name)
		}
	}
	for _, name := range []string{"Match case", "Regular expression"} {
		if n := find(tr, a11y.RoleToggleButton, name); n == nil || n.States&a11y.Pressed != 0 {
			t.Errorf("toggle %q missing or pressed", name)
		}
	}
	if n := find(tr, a11y.RoleToggleButton, "Whole word"); n == nil || n.States&a11y.Pressed == 0 {
		t.Error("Whole word not pressed")
	}
	for _, name := range []string{"Previous match", "Next match", "Close", "Replace", "Replace All", "Hide replace"} {
		if find(tr, a11y.RoleButton, name) == nil {
			t.Errorf("no button %q", name)
		}
	}
}

func TestNewFindBarPanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("no panic for a Label target")
		}
	}()
	NewFindBar(NewLabel("x"), nil)
}

func TestFindBarSnapshot(t *testing.T) {
	f, _, r := newFindCode(t, "package main\n\nfunc main() {\n\tprintln(\"hello\")\n\tprintln(\"hello again\")\n}\n")
	f.OpenReplace()
	f.SetQuery("println")
	f.SetOptions(FindOptions{MatchCase: true})
	r.Frame()
	snapshot(t, r, "findbar")
}

// TestFindBarAreaFind checks the TextArea target's find, from every
// offset both ways, and its ReplaceAll against matching each line.
func TestFindBarAreaFind(t *testing.T) {
	pats := []string{`foo`, `o+`, `\bfo\b`, `^ *x`, `r?$`, `o*`, `日本|é`, `(f)(o+)`}
	for seed := int64(0); seed < 4; seed++ {
		r := rand.New(rand.NewSource(seed))
		text := randFindText(r, 2000)
		a := NewTextArea()
		a.SetText(text)
		tg := &areaFind{a: a}
		for _, pat := range pats {
			re := regexp.MustCompile(pat)
			ms := refMatches(re, text)
			step := 1 + len(text)/60
			if smallRuns() {
				step = 1 + len(text)/15
			}
			for from := 0; from <= len(text); from += step {
				var want [2]int
				ok := false
				for _, m := range ms {
					if m[0] >= from {
						want, ok = m, true
						break
					}
				}
				s, e, got := tg.find(re, from, false)
				if got != ok || ok && (s != want[0] || e != want[1]) {
					t.Fatalf("%q forward from %d: %d %d %v, want %v %v", pat, from, s, e, got, want, ok)
				}
				ok = false
				for _, m := range ms {
					if m[0] < from {
						want, ok = m, true
					}
				}
				s, e, got = tg.find(re, from, true)
				if got != ok || ok && (s != want[0] || e != want[1]) {
					t.Fatalf("%q backward from %d: %d %d %v, want %v %v", pat, from, s, e, got, want, ok)
				}
			}
		}
		re := regexp.MustCompile(`(f)(o+)`)
		n := tg.replaceAll(re, "<$2$1>")
		var b strings.Builder
		last := 0
		ms := refMatches(re, text)
		for _, m := range ms {
			sub := re.FindStringSubmatch(text[m[0]:m[1]])
			b.WriteString(text[last:m[0]] + "<" + sub[2] + sub[1] + ">")
			last = m[1]
		}
		b.WriteString(text[last:])
		if n != len(ms) || a.Text() != b.String() {
			t.Fatalf("seed %d: ReplaceAll %d (want %d), text differs", seed, n, len(ms))
		}
		a.Undo()
		if a.Text() != text {
			t.Fatalf("seed %d: undo did not restore", seed)
		}
	}
}

// TestFindBarShortcuts checks the open shortcuts and that Escape in
// the content closes the bar and leaves the keyboard there.
func TestFindBarShortcuts(t *testing.T) {
	f, c, r := newFindCode(t, "abc abc")
	if !macKeys {
		press(r, window.KeyH, window.ModPrimary)
		if !f.IsOpen() || f.replRow.Hidden() {
			t.Fatal("Primary+H did not open with replace")
		}
		f.Close()
	}
	press(r, window.KeyF, window.ModPrimary|window.ModAlt)
	if !f.IsOpen() || f.replRow.Hidden() || r.Focus() != f.query {
		t.Fatal("Primary+Alt+F did not open with replace")
	}
	typeText(r, "abc")
	c.Focus()
	press(r, window.KeyEscape, 0)
	if f.IsOpen() || r.Focus() != c {
		t.Fatalf("Escape in the editor: open %v, focus %T", f.IsOpen(), r.Focus())
	}
	press(r, window.KeyEscape, 0) // closed: not the bar's
	// Read-only: no replacement row.
	c.SetReadOnly(true)
	f.OpenReplace()
	if !f.replRow.Hidden() || f.Query() != "abc" {
		t.Fatalf("read-only: replace row shown, query %q", f.Query())
	}
	if f.ReplaceAll() != 0 || c.Text() != "abc abc" {
		t.Fatal("replaced in a read-only editor")
	}
}

// TestFindBarLazyStyler checks that find marks still show on a line
// past what a LazyStyler has styled plus lazyLookahead, which is laid
// out plain until idle styling reaches it.
func TestFindBarLazyStyler(t *testing.T) {
	var sb strings.Builder
	for i := 0; i < lazyLookahead+200; i++ {
		sb.WriteString("plain line\n")
	}
	sb.WriteString("needle here\n")
	src := sb.String()
	line := lazyLookahead + 200 // the needle's line
	c := NewCodeEditor()
	st := &lazyStyler{}
	c.SetStyler(st)
	c.SetText(src)
	f := NewFindBar(c, nil)
	r, _ := newTestRoot(t, 700, 400, f)
	c.Focus()
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	f.Open()
	f.SetQuery("needle")
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	if _, n := f.Matches(); n != 1 {
		t.Fatalf("%d matches, want 1", n)
	}
	if st.StyledLines()+lazyLookahead > line {
		t.Fatalf("styler reached line %d: the test line is not lazy", st.StyledLines())
	}
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	row := c.row(line)
	if !row.lazy {
		t.Fatal("the match line is not shown plain (lazy)")
	}
	if row.rich == nil {
		t.Fatal("the lazy row has no styled layout, so no match background")
	}
	styles, lazy := c.lineStyles(line, "needle here")
	if !lazy || len(styles) != 1 || styles[0].Start != 0 || styles[0].End != 6 || styles[0].Background.A == 0 {
		t.Fatalf("lazy line styles = %+v (lazy %v), want a background on [0, 6)", styles, lazy)
	}
}

// A match that ends inside a grapheme cluster selects the whole
// cluster: Next moved the end back to the cluster's start instead,
// which left an empty selection and held it on that match.
func TestFindBarCodeEditorMatchInCluster(t *testing.T) {
	for _, tc := range []struct{ name, src, query string }{
		{"NFD accent", "cafe\u0301 one\nbe two\n", "e"},
		{"skin tone", "a 👍🏽 b 👍 c\n", "👍"},
		{"devanagari", "कि x क y\n", "क"},
		{"family", "👨‍👩‍👧 then 👨 end\n", "👨"},
		{"inside", "cafe\u0301 and e\u0301\n", "\u0301"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, c, r := newFindCode(t, tc.src)
			f.Open()
			f.SetQuery(tc.query)
			_, total := f.Matches()
			for _, key := range []window.Mods{0, window.ModShift} {
				seen := map[int]bool{}
				for range total {
					press(r, window.KeyF3, key)
					if a, b := c.Selection(); a == b {
						t.Fatalf("mods %v: empty selection at %d", key, a)
					}
					cur, _ := f.Matches()
					seen[cur] = true
				}
				if len(seen) != total || seen[0] {
					t.Errorf("mods %v: went through matches %v of %d", key, seen, total)
				}
			}
		})
	}
}

// Replace replaces a match that ends inside a grapheme cluster, and
// only the match.
func TestFindBarCodeEditorReplaceInCluster(t *testing.T) {
	f, c, _ := newFindCode(t, "cafe\u0301 be\n")
	f.OpenReplace()
	f.SetQuery("e")
	f.SetReplacement("E")
	for range 2 {
		f.Replace()
	}
	if got := c.Text(); got != "cafE\u0301 bE\n" {
		t.Errorf("after 2 Replace: %q", got)
	}
}
