package widget

import (
	"regexp"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// codeCompItems returns items labelled by labels.
func codeCompItems(labels ...string) []CompletionItem {
	out := make([]CompletionItem, len(labels))
	for i, l := range labels {
		out[i] = CompletionItem{Label: l, Detail: "func()"}
	}
	return out
}

// codeCompShown returns the labels the list shows, or nil when closed.
func codeCompShown(c *CodeEditor) []string {
	if c.comp == nil {
		return nil
	}
	var out []string
	for _, i := range c.comp.hits {
		out = append(out, c.comp.items[i].Label)
	}
	return out
}

func TestCodeEditorCompletionTrigger(t *testing.T) {
	c, r, h := newTestCode(t, "")
	var asked []int
	c.OnComplete = func(off int) []CompletionItem {
		asked = append(asked, off)
		return codeCompItems("Println", "Printf", "Sprint", "Errorf")
	}
	c.CompleteOn = "."
	var done []CompletionItem
	c.OnCompleted = func(it CompletionItem) { done = append(done, it) }
	typeText(r, "fmt")
	if c.comp != nil || len(asked) != 0 || c.CompletionsShown() {
		t.Fatal("asked without AutoComplete")
	}
	typeText(r, ".")
	if len(asked) != 1 || asked[0] != 4 || len(codeCompShown(c)) != 4 {
		t.Fatalf("asked %v, shown %v", asked, codeCompShown(c))
	}
	r.Frame()
	r.Paint(h.Framebuffer())
	if c.comp.layer == nil || !r.hasLayer(c.comp.layer) || !c.CompletionsShown() {
		t.Fatal("list not pushed")
	}
	if r.Focus() != Widget(c) {
		t.Fatalf("focus moved to %T", r.Focus())
	}
	typeText(r, "Prf")
	if got := codeCompShown(c); len(got) != 1 || got[0] != "Printf" {
		t.Fatalf("narrowed to %v", got)
	}
	press(r, window.KeyBackspace, 0)
	if got := codeCompShown(c); len(got) < 2 {
		t.Fatalf("widened to %v", got)
	}
	press(r, window.KeyDown, 0)
	press(r, window.KeyEnter, 0)
	if c.Text() != "fmt."+codeCompShownWant(t, done) || c.comp != nil {
		t.Fatalf("text %q, list %v", c.Text(), codeCompShown(c))
	}
	if s, _ := c.Selection(); s != len(c.Text()) {
		t.Errorf("caret at %d", s)
	}
	// One undo step takes the completion back.
	c.Undo()
	if c.Text() != "fmt.Pr" {
		t.Errorf("undo left %q", c.Text())
	}
	// Ctrl+Space asks; Escape closes and the key goes no further.
	press(r, window.KeySpace, window.ModCtrl)
	if c.comp == nil || len(asked) != 2 {
		t.Fatal("Ctrl+Space did not open the list")
	}
	press(r, window.KeyEscape, 0)
	if c.comp != nil {
		t.Fatal("Escape left it open")
	}
	// Leaving the word closes it.
	press(r, window.KeySpace, window.ModCtrl)
	press(r, window.KeyLeft, 0)
	press(r, window.KeyLeft, 0)
	press(r, window.KeyLeft, 0)
	if c.comp != nil {
		t.Fatal("caret left the word, list open")
	}
	// A character that is not part of a word closes it too.
	c.Select(c.Buffer().Len(), c.Buffer().Len())
	press(r, window.KeySpace, window.ModCtrl)
	typeText(r, "(")
	if c.comp != nil {
		t.Fatal("( left it open")
	}
	// No match closes it.
	typeText(r, ".")
	typeText(r, "zzz")
	if c.comp != nil {
		t.Fatal("open with nothing matching")
	}
}

// codeCompShownWant returns the label of the one completed item.
func codeCompShownWant(t *testing.T, done []CompletionItem) string {
	t.Helper()
	if len(done) != 1 {
		t.Fatalf("OnCompleted called %d times", len(done))
	}
	return done[0].Label
}

func TestCodeEditorCompletionAsync(t *testing.T) {
	c, r, _ := newTestCode(t, "x := foo")
	c.OnComplete = func(int) []CompletionItem { return nil } // answered later
	c.AutoComplete = true
	c.Select(8, 8)
	typeText(r, " b")
	at := c.caret.Offset() - 1
	if c.comp != nil {
		t.Fatal("nil answer opened a list")
	}
	typeText(r, "a")
	c.ShowCompletions(at, codeCompItems("bar", "baz", "other"))
	if got := codeCompShown(c); len(got) != 2 {
		t.Fatalf("shown %v, want bar and baz", got)
	}
	// A stale answer (the caret went before its offset) is dropped and
	// leaves the list showing alone.
	c.ShowCompletions(c.caret.Offset()+1, codeCompItems("nope"))
	if got := codeCompShown(c); len(got) != 2 {
		t.Fatalf("stale answer shown: %v", got)
	}
	// A replacement list (an incomplete answer refined) replaces it.
	c.ShowCompletions(at, codeCompItems("bat"))
	if got := codeCompShown(c); len(got) != 1 || got[0] != "bat" {
		t.Fatalf("replacement: %v", got)
	}
	c.ShowCompletions(at, nil)
	if c.comp != nil {
		t.Fatal("empty answer left the list")
	}
	// Losing the keyboard closes it.
	c.ShowCompletions(at, codeCompItems("bat"))
	r.SetFocus(nil)
	if c.comp != nil {
		t.Fatal("focus loss left the list")
	}
}

func TestCodeEditorCompletionRange(t *testing.T) {
	c, r, _ := newTestCode(t, "obj.met")
	c.OnComplete = func(off int) []CompletionItem {
		return []CompletionItem{
			// A textEdit-like range taking the dot too, and Text.
			{Label: "method", Text: "?.method()", HasRange: true, Start: 3, End: off, Data: 7},
			// A range that does not hold the offset: the word is used.
			{Label: "metal", HasRange: true, Start: 0, End: 1},
		}
	}
	var got CompletionItem
	c.OnCompleted = func(it CompletionItem) { got = it }
	c.Select(7, 7)
	press(r, window.KeySpace, window.ModCtrl)
	typeText(r, "h")
	if len(codeCompShown(c)) != 1 {
		t.Fatalf("shown %v", codeCompShown(c))
	}
	press(r, window.KeyTab, 0)
	if c.Text() != "obj?.method()" || got.Data != 7 {
		t.Fatalf("text %q, item %+v", c.Text(), got)
	}
	c.SetText("obj.met")
	c.Select(7, 7)
	c.Complete()
	for _, l := range codeCompShown(c) {
		if l == "metal" {
			break
		}
		press(r, window.KeyDown, 0)
	}
	press(r, window.KeyEnter, 0)
	if c.Text() != "obj.metal" {
		t.Fatalf("word replaced into %q", c.Text())
	}
	// A click on a row inserts it.
	c.SetText("me")
	c.Select(2, 2)
	c.Complete()
	r.Frame()
	lr := c.comp.list.WindowRect()
	row := 0
	for i, l := range codeCompShown(c) {
		if l == "metal" {
			row = i
		}
	}
	click(r, lr.X+10, lr.Y+c.comp.list.RowHeight*(float64(row)+0.5))
	if c.Text() != "metal" {
		t.Fatalf("click inserted into %q", c.Text())
	}
	if r.Focus() != Widget(c) {
		t.Errorf("focus %T after the click", r.Focus())
	}
}

func TestCodeEditorCompletionLimits(t *testing.T) {
	c, r, h := newTestCode(t, "")
	big := make([]CompletionItem, codeCompLimit+100)
	for i := range big {
		big[i] = CompletionItem{Label: "item" + strings.Repeat("x", i%400), Detail: strings.Repeat("d", 10000)}
	}
	c.OnComplete = func(int) []CompletionItem { return big }
	c.Complete()
	if len(c.comp.items) != codeCompLimit {
		t.Fatalf("kept %d items", len(c.comp.items))
	}
	r.Frame()
	r.Paint(h.Framebuffer())
	if w := c.comp.list.MinW; w > 560 {
		t.Errorf("list %v wide", w)
	}
	c.CloseCompletions()
	c.SetReadOnly(true)
	c.Complete()
	if c.comp != nil {
		t.Error("read-only editor completed")
	}
}

// An item range reaching past the asked offset moves with what was typed
// between the ask and an asynchronous answer (#316), and only with that.
func TestCodeEditorCompletionAsyncRangeEnd(t *testing.T) {
	c, r, _ := newTestCode(t, "")
	c.OnComplete = func(int) []CompletionItem { return nil } // answers later
	typeText(r, "foo")
	c.caret.Set(2)
	c.anchor.Set(2)
	c.Complete()
	// asked at offset 2 of "foo"; the server's range is the whole word [0,3)
	items := []CompletionItem{{Label: "foxtrot", HasRange: true, Start: 0, End: 3}}
	typeText(r, "x") // typed before the answer: "foxo"
	c.ShowCompletions(2, items)
	if c.comp == nil {
		t.Fatal("list not shown")
	}
	press(r, window.KeyEnter, 0)
	if c.Text() != "foxtrot" {
		t.Errorf("got %q, want foxtrot", c.Text())
	}

	// The caret moved by Right, not by typing: End stays at the word's end.
	c.SetText("foo bar")
	c.caret.Set(1)
	c.anchor.Set(1)
	c.Complete()
	press(r, window.KeyRight, 0)
	press(r, window.KeyRight, 0)
	c.ShowCompletions(1, items)
	if c.comp == nil {
		t.Fatal("list not shown after Right")
	}
	press(r, window.KeyEnter, 0)
	if c.Text() != "foxtrot bar" {
		t.Errorf("after Right: got %q, want %q", c.Text(), "foxtrot bar")
	}
}

// Text deleted between the ask and an asynchronous answer moves the item
// range back (#49): Forward Delete, and Backspace then Right.
func TestCodeEditorCompletionAsyncDelete(t *testing.T) {
	c, r, _ := newTestCode(t, "")
	c.OnComplete = func(int) []CompletionItem { return nil } // answers later
	items := []CompletionItem{{Label: "foxtrot", HasRange: true, Start: 0, End: 3}}
	for _, keys := range [][]window.Key{
		{window.KeyDelete},
		{window.KeyBackspace, window.KeyRight},
	} {
		c.SetText("foo bar")
		c.caret.Set(2)
		c.anchor.Set(2)
		c.Complete()
		for _, k := range keys {
			press(r, k, 0)
		}
		c.ShowCompletions(2, items)
		if c.comp == nil {
			t.Fatalf("%v: list not shown", keys)
		}
		press(r, window.KeyEnter, 0)
		if c.Text() != "foxtrot bar" {
			t.Errorf("%v: got %q, want %q", keys, c.Text(), "foxtrot bar")
		}
	}

	// More edits than are kept: the range is dropped and the item
	// replaces the word before the caret.
	c.SetText("foo bar")
	c.caret.Set(2)
	c.anchor.Set(2)
	c.Complete()
	for range codeAskChanges/2 + 1 {
		typeText(r, "o")
		press(r, window.KeyBackspace, 0)
	}
	c.ShowCompletions(2, items)
	if c.comp == nil {
		t.Fatal("list not shown after many edits")
	}
	if s := c.comp.starts[0]; s >= 0 {
		t.Errorf("range kept after %d edits: start %d", codeAskChanges+2, s)
	}
	press(r, window.KeyEnter, 0)
	if c.Text() != "foxtroto bar" {
		t.Errorf("after many edits: got %q, want %q", c.Text(), "foxtroto bar")
	}
}

// Backspace alone moves the ask's offset back with the caret, and the
// answer still shows and fits (#49 review).
func TestCodeEditorCompletionAsyncBackspace(t *testing.T) {
	c, r, _ := newTestCode(t, "foo bar")
	c.OnComplete = func(int) []CompletionItem { return nil }
	items := []CompletionItem{{Label: "foxtrot", HasRange: true, Start: 0, End: 3}}
	c.caret.Set(2)
	c.anchor.Set(2)
	c.Complete()
	press(r, window.KeyBackspace, 0)
	c.ShowCompletions(2, items)
	if c.comp == nil {
		t.Fatal("list not shown after Backspace")
	}
	press(r, window.KeyEnter, 0)
	if c.Text() != "foxtrot bar" {
		t.Errorf("got %q, want %q", c.Text(), "foxtrot bar")
	}
}

// An edit that replaces text around the ask (SetText) drops the answer;
// one that replaces text across an item's end drops that item's range.
func TestCodeEditorCompletionAsyncReplaced(t *testing.T) {
	c, r, _ := newTestCode(t, "foo bar")
	c.OnComplete = func(int) []CompletionItem { return nil }
	items := []CompletionItem{{Label: "foxtrot", HasRange: true, Start: 0, End: 3}}
	c.caret.Set(2)
	c.anchor.Set(2)
	c.Complete()
	c.SetText("hello world")
	c.caret.Set(2)
	c.anchor.Set(2)
	c.ShowCompletions(2, items)
	if c.comp != nil {
		t.Fatal("answer shown after SetText")
	}

	c.SetText("foo bar")
	c.caret.Set(1)
	c.anchor.Set(1)
	c.Complete()
	c.Replace(2, 5, "XY") // "foXYar": replaces across End (3)
	c.ShowCompletions(1, items)
	if c.comp == nil {
		t.Fatal("list not shown")
	}
	if s := c.comp.starts[0]; s >= 0 {
		t.Errorf("range kept across a replace: start %d end %d", s, c.comp.ends[0])
	}
	press(r, window.KeyEscape, 0)

	// A paste over the word ending at the ask, and SetText with the ask
	// at the end of the text, drop the answer too.
	for _, edit := range []func(){
		func() { c.Replace(4, 7, "qux") },
		func() { c.SetText("hello world"); c.caret.Set(11); c.anchor.Set(11) },
	} {
		c.SetText("foo bar")
		c.caret.Set(7)
		c.anchor.Set(7)
		c.Complete()
		edit()
		c.ShowCompletions(7, []CompletionItem{{Label: "barn", HasRange: true, Start: 4, End: 7}})
		if c.comp != nil {
			t.Errorf("answer shown after the word was replaced: %q", c.Text())
			c.CloseCompletions()
		}
	}

	// SetText drops an answer asked at 0, and deleting the whole word
	// (Ctrl+Backspace) drops an item's range: it replaces the new word.
	c.SetText("")
	c.Complete()
	c.SetText("package main")
	c.ShowCompletions(0, []CompletionItem{{Label: "package"}})
	if c.comp != nil {
		t.Error("answer asked at 0 shown after SetText")
		c.CloseCompletions()
	}
	c.SetText("foo bar")
	c.caret.Set(7)
	c.anchor.Set(7)
	c.Complete()
	c.Replace(4, 7, "")
	typeText(r, "ba")
	c.ShowCompletions(7, []CompletionItem{{Label: "barn", HasRange: true, Start: 4, End: 7}})
	if c.comp == nil || c.comp.starts[0] >= 0 {
		t.Fatalf("range kept after its word was deleted: %v", c.comp)
	}
	press(r, window.KeyEnter, 0)
	if c.Text() != "foo barn" {
		t.Errorf("after deleting the word: got %q, want %q", c.Text(), "foo barn")
	}

	// Replacing the start of the range keeps the range's start.
	c.SetText("foo bar")
	c.caret.Set(3)
	c.anchor.Set(3)
	c.Complete()
	c.Replace(0, 2, "fa") // "fao bar"
	c.ShowCompletions(3, []CompletionItem{{Label: "fao", HasRange: true, Start: 0, End: 3}})
	if c.comp == nil || c.comp.starts[0] != 0 || c.comp.ends[0] != 3 {
		t.Fatalf("range after replacing its start: %v", c.comp)
	}
	press(r, window.KeyEscape, 0)
}

// A list asked again (an incomplete list) through Complete is in the
// text of the new ask and is not moved through the edits before it.
func TestCodeEditorCompletionAsyncRequery(t *testing.T) {
	c, r, _ := newTestCode(t, "foo bar")
	c.OnComplete = func(int) []CompletionItem { return nil }
	c.caret.Set(3)
	c.anchor.Set(3)
	c.Complete()
	c.Replace(0, 0, "x ") // "x foo bar", caret 5
	c.ShowCompletions(3, []CompletionItem{{Label: "foobar", HasRange: true, Start: 0, End: 3}})
	if c.comp == nil || c.comp.starts[0] != 2 || c.comp.ends[0] != 5 {
		t.Fatalf("first answer: comp %v", c.comp)
	}
	c.Complete() // an incomplete list asked again, at the caret
	c.ShowCompletions(5, []CompletionItem{{Label: "foobar", HasRange: true, Start: 2, End: 5}})
	if c.comp == nil || c.comp.starts[0] != 2 || c.comp.ends[0] != 5 {
		t.Fatalf("second answer moved: %v %v", c.comp.starts, c.comp.ends)
	}
	press(r, window.KeyEnter, 0)
	if c.Text() != "x foobar bar" {
		t.Errorf("got %q, want %q", c.Text(), "x foobar bar")
	}
}

// codeCompOpen returns an editor holding "x := 1\nfoo\nkeep me\n" with
// the list open on "foo", offering fooBar.
func codeCompOpen(t *testing.T) (*CodeEditor, *Root) {
	t.Helper()
	c, r, _ := newTestCode(t, "x := 1\nfoo\nkeep me\n")
	c.Select(10, 10)
	c.ShowCompletions(10, codeCompItems("fooBar"))
	if c.comp == nil {
		t.Fatal("no list")
	}
	r.Frame()
	return c, r
}

// However the program moves the caret, selects or edits while the list
// is open, the item is not inserted afterwards: not by a key, which goes
// to the editor, nor by a click (#469).
func TestCodeEditorCompletionProgramMoved(t *testing.T) {
	const src = "x := 1\nfoo\nkeep me\n"
	moves := []struct {
		name string
		do   func(c *CodeEditor)
		want string // after Enter
	}{
		{"Select before", func(c *CodeEditor) { c.Select(0, 0) }, "\n" + src},
		{"Select after", func(c *CodeEditor) { c.Select(len(src), len(src)) }, src + "\n"},
		{"Select a range", func(c *CodeEditor) { c.Select(11, 15) }, "x := 1\nfoo\n\n me\n"},
		{"SelectAll", func(c *CodeEditor) { c.SelectAll() }, "\n"},
		{"GoToLine", func(c *CodeEditor) { c.GoToLine(0) }, "\n" + src},
		{"SetSelection (screen reader)", func(c *CodeEditor) {
			c.AccessRequest(-1, a11y.Request{Kind: a11y.SetSelection})
		}, "\n" + src},
		{"SetText", func(c *CodeEditor) { c.SetText("other") }, "\nother"},
		{"Buffer SetText", func(c *CodeEditor) { c.Buffer().SetText([]byte("fooish")) }, "fooish\n"},
		{"Replace the word", func(c *CodeEditor) { c.Replace(7, 10, "food") }, "x := 1\nfood\n\nkeep me\n"},
		{"Replace across the word", func(c *CodeEditor) { c.Replace(0, 9, "") }, "o\n\nkeep me\n"},
		{"Replace at the caret", func(c *CodeEditor) { c.Replace(10, 10, "Ba") }, "x := 1\nfooBa\n\nkeep me\n"},
		{"Buffer Insert at the caret", func(c *CodeEditor) { c.Buffer().Insert(10, []byte("Ba")) }, "x := 1\nfooBa\n\nkeep me\n"},
		{"ReplaceAll", func(c *CodeEditor) { c.ReplaceAll(regexp.MustCompile("foo"), "fooB") }, "x := 1\nfooB\n\nkeep me\n"},
		{"InsertText (screen reader)", func(c *CodeEditor) {
			c.AccessRequest(-1, a11y.Request{Kind: a11y.InsertText, Start: 10, Str: "B"})
		}, "x := 1\nfooB\n\nkeep me\n"},
	}
	for _, m := range moves {
		t.Run(m.name, func(t *testing.T) {
			// The key at once, with no frame or event in between.
			c, r := codeCompOpen(t)
			m.do(c)
			press(r, window.KeyEnter, 0)
			if got := c.Text(); got != m.want {
				t.Errorf("Enter: got %q, want %q", got, m.want)
			}
			if c.comp != nil {
				t.Error("the list stayed open")
			}

			// A click on the row that still shows.
			c, r = codeCompOpen(t)
			cp := c.comp
			m.do(c)
			before := c.Text()
			cp.list.OnSelect()
			if got := c.Text(); got != before {
				t.Errorf("click: got %q, want %q", got, before)
			}

			// The list goes away by itself.
			c, r = codeCompOpen(t)
			m.do(c)
			r.Frame()
			if c.comp != nil {
				t.Error("the list still shows after a frame")
			}
		})
	}

	// Undo, of the typing the list is for.
	c, r, _ := newTestCode(t, "keep ")
	c.OnComplete = func(int) []CompletionItem { return codeCompItems("fooBar") }
	c.Select(5, 5)
	typeText(r, "foo")
	c.Complete()
	c.Undo()
	press(r, window.KeyEnter, 0)
	if c.Text() != "keep \n" || c.comp != nil {
		t.Errorf("Undo: %q", c.Text())
	}
}

// A program's edit away from what the list is for, or one that leaves the
// caret where it was, keeps the list, and its item goes where it should.
func TestCodeEditorCompletionProgramKept(t *testing.T) {
	for _, m := range []struct {
		name string
		do   func(c *CodeEditor)
		want string // after Enter
	}{
		{"insert before", func(c *CodeEditor) { c.Replace(0, 0, "// x\n") }, "// x\nx := 1\nfooBar\nkeep me\n"},
		{"replace after", func(c *CodeEditor) { c.Replace(11, 15, "drop") }, "x := 1\nfooBar\ndrop me\n"},
		{"a closing bracket", func(c *CodeEditor) {
			c.Replace(10, 10, ")")
			c.Select(10, 10)
		}, "x := 1\nfooBar)\nkeep me\n"},
		{"Select in the word", func(c *CodeEditor) { c.Select(9, 9) }, "x := 1\nfooBaro\nkeep me\n"},
	} {
		c, r := codeCompOpen(t)
		m.do(c)
		r.Frame()
		if c.comp == nil {
			t.Errorf("%s: the list closed", m.name)
			continue
		}
		press(r, window.KeyEnter, 0)
		if got := c.Text(); got != m.want {
			t.Errorf("%s: got %q, want %q", m.name, got, m.want)
		}
	}

	// Typing on at the caret a closing bracket was put behind.
	c, r := codeCompOpen(t)
	c.Replace(10, 10, ")")
	c.Select(10, 10)
	typeText(r, "B")
	press(r, window.KeyTab, 0)
	if want := "x := 1\nfooBar)\nkeep me\n"; c.Text() != want {
		t.Errorf("typed after the bracket: got %q, want %q", c.Text(), want)
	}
}

// An item's range that the program has edited inside is not inserted
// over the edit.
func TestCodeEditorCompletionProgramRange(t *testing.T) {
	c, r, _ := newTestCode(t, "a.b.met")
	c.Select(7, 7)
	c.ShowCompletions(7, []CompletionItem{{Label: "method", HasRange: true, Start: 0, End: 7}})
	c.Replace(0, 1, "important")
	before := c.Text()
	press(r, window.KeyEnter, 0)
	if c.comp != nil || !strings.HasPrefix(c.Text(), before) {
		t.Errorf("got %q", c.Text())
	}

	// An answer still to come: what the program put at the caret is not
	// part of the word.
	c, r, _ = newTestCode(t, "x ")
	c.OnComplete = func(int) []CompletionItem { return nil }
	c.Select(2, 2)
	c.Complete()
	c.Replace(2, 2, "foo")
	c.ShowCompletions(2, codeCompItems("fooBar"))
	if c.comp != nil {
		t.Errorf("answer shown over inserted text: %q", c.Text())
	}
}

// Text dropped on the editor is not the word being completed.
func TestCodeEditorCompletionDrop(t *testing.T) {
	c, _ := codeCompOpen(t)
	c.Drop("text/plain", []byte("Ba"), gfx.Point{X: 500, Y: 300})
	if c.comp != nil {
		t.Error("the list stayed open")
	}
}

// A range that reaches past the caret does not grow over what a program
// inserts at its end while the answer is on its way.
func TestCodeEditorCompletionProgramRangeEnd(t *testing.T) {
	c, r, _ := newTestCode(t, "foobar")
	c.OnComplete = func(int) []CompletionItem { return nil }
	c.Select(3, 3)
	c.Complete()
	c.Replace(6, 6, "()")
	c.ShowCompletions(3, []CompletionItem{{Label: "food", HasRange: true, Start: 0, End: 6}})
	press(r, window.KeyEnter, 0)
	if c.Text() != "food()" {
		t.Errorf("got %q, want %q", c.Text(), "food()")
	}
}

// An editor that leaves the tree with its list open, as when Go to
// Definition shows another file, takes the list with it: neither the next
// frame nor moving its caret panics.
func TestCodeEditorCompletionDetached(t *testing.T) {
	c, r := codeCompOpen(t)
	r.SetContent(NewCodeEditor())
	if c.comp != nil || len(r.layers) != 0 {
		t.Errorf("list open %v, %d layers left", c.comp != nil, len(r.layers))
	}
	c.Select(9, 9)
	c.SelectAll()
	c.GoToLine(1)
	r.Frame()
	r.SetContent(c)
	r.Frame()
	if c.comp != nil {
		t.Error("the list came back")
	}
}

// A range that reaches past the caret does not take in a line break, or a
// program's text, put inside it while the answer is on its way.
func TestCodeEditorCompletionRangeBroken(t *testing.T) {
	for _, m := range []struct {
		name string
		do   func(c *CodeEditor, r *Root)
		want string
	}{
		{"Enter and back", func(c *CodeEditor, r *Root) {
			press(r, window.KeyEnter, 0)
			press(r, window.KeyLeft, 0)
		}, "food\nbar"},
		{"program", func(c *CodeEditor, r *Root) { c.Replace(4, 4, "XY") }, "foodbXYar"},
		{"program at the caret", func(c *CodeEditor, r *Root) {
			c.Replace(3, 3, "()")
			c.Select(3, 3)
		}, "food()bar"},
	} {
		c, r, _ := newTestCode(t, "foobar")
		c.OnComplete = func(int) []CompletionItem { return nil }
		c.Select(3, 3)
		c.Complete()
		m.do(c, r)
		c.ShowCompletions(3, []CompletionItem{{Label: "food", HasRange: true, Start: 0, End: 6}})
		if c.comp == nil {
			t.Errorf("%s: no list", m.name)
		}
		press(r, window.KeyEnter, 0)
		if c.Text() != m.want {
			t.Errorf("%s: got %q, want %q", m.name, c.Text(), m.want)
		}
	}
}
