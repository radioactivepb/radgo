package widget

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/text/buffer"
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/window"
)

// markedCode makes an editor from src, in which "|" is a caret, "[" and "]"
// are the ends of a selection whose caret is at its end, and "{" and "}"
// those of one whose caret is at its start. The last cursor is the main one.
func markedCode(t testing.TB, src string) (*CodeEditor, *Root, *testHost) {
	t.Helper()
	var b strings.Builder
	var sels []CodeSelection
	for _, r := range src {
		p := b.Len()
		switch r {
		case '|':
			sels = append(sels, CodeSelection{p, p})
		case '[', '{':
			sels = append(sels, CodeSelection{p, p})
		case ']':
			sels[len(sels)-1].Caret = p
		case '}':
			sels[len(sels)-1].Anchor = p
		default:
			b.WriteRune(r)
		}
	}
	c, r, h := newTestCode(t, b.String())
	c.SetSelections(sels)
	return c, r, h
}

// marked is the reverse of markedCode.
func marked(c *CodeEditor) string {
	s := c.Text()
	sels := c.Selections()
	slices.SortStableFunc(sels, func(a, b CodeSelection) int { return min(b.Anchor, b.Caret) - min(a.Anchor, a.Caret) })
	for _, k := range sels {
		switch a, b := k.Anchor, k.Caret; {
		case a == b:
			s = s[:a] + "|" + s[a:]
		case a < b:
			s = s[:a] + "[" + s[a:b] + "]" + s[b:]
		default:
			s = s[:b] + "{" + s[b:a] + "}" + s[a:]
		}
	}
	return s
}

func wantMarked(t *testing.T, c *CodeEditor, want string) {
	t.Helper()
	if got := marked(c); got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

// TestCodeCursorsEdit checks the editing and moving keys at several
// cursors, and that one undo takes each edit back at all of them, with the
// cursors, and one redo makes it again.
func TestCodeCursorsEdit(t *testing.T) {
	key := func(k window.Key, m window.Mods) func(c *CodeEditor, r *Root) {
		return func(_ *CodeEditor, r *Root) { press(r, k, m) }
	}
	shift := window.ModShift
	for _, tc := range []struct {
		name, src, want string
		do              func(c *CodeEditor, r *Root)
	}{
		{"type", "a|b\nc|d\n|", "ax|b\ncx|d\nx|", func(_ *CodeEditor, r *Root) { typeText(r, "x") }},
		{"type over", "[ab]\n{cd}", "x|\nx|", func(_ *CodeEditor, r *Root) { typeText(r, "x") }},
		{"backspace", "|ab|\nc|d", "|a|\n|d", key(window.KeyBackspace, 0)},
		{"backspace, one selected", "[ab]c\nc|d", "|c\n|d", key(window.KeyBackspace, 0)},
		{"backspace a break", "a\n|b\n|c", "a|b|c", key(window.KeyBackspace, 0)},
		{"backspace an indent", "    |a\n      |b", "|a\n    |b", key(window.KeyBackspace, 0)},
		{"backspace a word, shared", "one tw|o th|ree", "one |o |ree", key(window.KeyBackspace, ModWord)},
		{"backspace in one word", "ab|cd|ef", "|ef", key(window.KeyBackspace, ModWord)},
		{"delete", "|ab\n|cd|", "|b\n|d|", key(window.KeyDelete, 0)},
		{"delete a break", "a|\r\nb|\r\nc", "a|b|c", key(window.KeyDelete, 0)},
		{"delete in one word", "ab|cd|ef", "ab|", key(window.KeyDelete, ModWord)},
		{"enter", "\ta|b\n f(|)", "\ta\n\t|b\n f(\n     |\n )", key(window.KeyEnter, 0)},
		{"enter in lists", "- a|\n2. b|", "- a\n- |\n2. b\n3. |", func(c *CodeEditor, r *Root) {
			c.ContinueLists = true
			press(r, window.KeyEnter, 0)
		}},
		{"tab", "a|b\nabc|", "a   |b\nabc |", key(window.KeyTab, 0)},
		{"tab on lines", "x\n[a\nb]\nc|d", "x\n[    a\n    b]\n    c|d", key(window.KeyTab, 0)},
		{"shift tab", "    a|b\n  |  c\n{    d\n}e", "a|b\n|c\n{d\n}e", key(window.KeyTab, shift)},
		{"wrap", "[a] |\n{b}", "**[a]** **|**\n**[b]**", func(c *CodeEditor, _ *Root) { c.WrapSelection("**", "**", "") }},
		{"link", "[a] |", "[a](" + "[u]" + ") [l](" + "[u]" + ")", func(c *CodeEditor, _ *Root) { c.InsertLink("l", "u") }},
		{"prefix", "a|b|\nc|", "- ab|\n- c|", func(c *CodeEditor, _ *Root) { c.ToggleLinePrefix("- ") }},
		{"IndentLines", "a|b|\nc|", "    a|b|\n    c|", func(c *CodeEditor, _ *Root) { c.IndentLines() }},
		{"OutdentLines", "    a|b|\n  c|", "a|b|\nc|", func(c *CodeEditor, _ *Root) { c.OutdentLines() }},
		{"input method", "a|b\nc|d", "aかな|b\ncかな|d", func(c *CodeEditor, _ *Root) {
			c.IME(window.IMEEvent{Preedit: "かな", CursorBegin: -1, CursorEnd: -1})
			if c.Text() != "ab\ncd" {
				t.Errorf("composing changed the text: %q", c.Text())
			}
			c.IME(window.IMEEvent{Commit: "かな", CursorBegin: -1, CursorEnd: -1})
		}},
		{"input method takes back", "하|\n하|\nx|", "한|\n한|\nx한|", func(c *CodeEditor, _ *Root) {
			c.Select(c.buf.LineEnd(1), c.buf.LineEnd(1))
			c.SetSelections([]CodeSelection{{3, 3}, {c.buf.Len(), c.buf.Len()}, {7, 7}})
			c.IME(window.IMEEvent{DeleteBefore: 3, Commit: "한", CursorBegin: -1, CursorEnd: -1})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var c *CodeEditor
			var r *Root
			if tc.name == "link" {
				c, r, _ = newTestCode(t, "a ")
				c.SetSelections([]CodeSelection{{0, 1}, {2, 2}})
				tc.src = marked(c)
			} else {
				c, r, _ = markedCode(t, tc.src)
			}
			changes := 0
			c.OnChange = func() { changes++ }
			tc.do(c, r)
			wantMarked(t, c, tc.want)
			if changes != 1 {
				t.Errorf("OnChange called %d times", changes)
			}
			c.Undo()
			wantMarked(t, c, tc.src)
			if c.CanUndo() {
				t.Error("more than one undo step")
			}
			c.Redo()
			wantMarked(t, c, tc.want)
		})
	}
}

func TestCodeCursorsMove(t *testing.T) {
	shift := window.ModShift
	for _, tc := range []struct {
		name, src, want string
		key             window.Key
		mods            window.Mods
	}{
		{"left", "a|b\n|c", "|ab|\nc", window.KeyLeft, 0},
		{"left from selections", "[ab]\n{cd}", "|ab\n|cd", window.KeyLeft, 0},
		{"right, joined at the end", "ab|c|", "abc|", window.KeyRight, 0},
		{"down keeps each column", "ab|cd\nabcd|\nx\nabcd", "abcd\nab|cd\nx|\nabcd", window.KeyDown, 0},
		{"home", "  a|b\n  |cd", "  |ab\n|  cd", window.KeyHome, 0},
		{"end", "|ab\nc|d", "ab|\ncd|", window.KeyEnd, 0},
		{"select", "a|b\nc|d", "a[b]\nc[d]", window.KeyRight, shift},
		{"selections that meet stay apart", "|a|b", "[a][b]", window.KeyRight, shift},
		{"selections that overlap join", "a[b]c[d]e|", "a[bcde]", window.KeyHome, shift},
		{"escape", "a|b\n[cd]", "ab\n[cd]", window.KeyEscape, 0},
		{"select all", "a|b\n|cd", "[ab\ncd]", window.KeyA, window.ModPrimary},
		{"page", "a|b\nc|d\nx", "ab\ncd\nx|", window.KeyPageDown, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, r, _ := markedCode(t, tc.src)
			press(r, tc.key, tc.mods)
			if tc.name == "selections that overlap join" {
				tc.want = "{abcde}"
			}
			wantMarked(t, c, tc.want)
		})
	}
	// Two moves down go back to the column each started from.
	c, r, _ := markedCode(t, "ab|cd\nx\nabcd\nabcd|\n\nabcd")
	press(r, window.KeyDown, 0)
	press(r, window.KeyDown, 0)
	wantMarked(t, c, "abcd\nx\nab|cd\nabcd\n\nabcd|")
}

// TestCodeCursorsTypingUndo checks that a run of typing, or of Backspace,
// at several cursors is one undo step as it is with one cursor, and keeps
// one change for each cursor.
func TestCodeCursorsTypingUndo(t *testing.T) {
	c, r, _ := markedCode(t, "a|\nb|\nc")
	for _, s := range []string{"x", "é", "z"} {
		typeText(r, s)
	}
	wantMarked(t, c, "axéz|\nbxéz|\nc")
	press(r, window.KeyBackspace, 0)
	press(r, window.KeyBackspace, 0)
	wantMarked(t, c, "ax|\nbx|\nc")
	c.Undo()
	wantMarked(t, c, "axéz|\nbxéz|\nc")
	n := 0
	stop := c.buf.Watch(func(buffer.Change) { n++ })
	c.Undo()
	stop()
	if n != 2 {
		t.Errorf("undoing three characters at two cursors made %d changes, want 2", n)
	}
	wantMarked(t, c, "a|\nb|\nc")
	c.Redo()
	wantMarked(t, c, "axéz|\nbxéz|\nc")
	c.Redo()
	wantMarked(t, c, "ax|\nbx|\nc")
	c.Undo()
	c.Undo()
	// Moving ends the run.
	typeText(r, "1")
	press(r, window.KeyLeft, 0)
	press(r, window.KeyRight, 0)
	typeText(r, "2")
	c.Undo()
	wantMarked(t, c, "a1|\nb1|\nc")
}

// TestCodeCursorsModel makes random edits and moves and checks them
// against the same done by hand, cursor by cursor, on a string.
func TestCodeCursorsModel(t *testing.T) {
	for seed := range uint64(300) {
		rng := rand.New(rand.NewPCG(seed, 35))
		words := []string{"a", "é", "世", "\n", " ", "xy"}
		var b strings.Builder
		for range 30 {
			b.WriteString(words[rng.IntN(len(words))])
		}
		c, r, _ := newTestCode(t, b.String())
		first := c.Text()
		for step := range 25 {
			if rng.IntN(3) == 0 {
				var sels []CodeSelection
				for range 1 + rng.IntN(5) {
					p := rng.IntN(c.buf.Len() + 1)
					q := p
					if rng.IntN(2) == 0 {
						q = rng.IntN(c.buf.Len() + 1)
					}
					sels = append(sels, CodeSelection{p, q})
				}
				c.SetSelections(sels)
			}
			sels := c.Selections()
			slices.SortFunc(sels, func(a, b CodeSelection) int { return min(a.Anchor, a.Caret) - min(b.Anchor, b.Caret) })
			text := c.Text()
			switch op := rng.IntN(6); op {
			case 0, 1, 2:
				ins := words[rng.IntN(len(words))]
				if ins == "\n" {
					ins = "q" // Enter also indents
				}
				var want strings.Builder
				at := 0
				for _, k := range sels {
					a, b := min(k.Anchor, k.Caret), max(k.Anchor, k.Caret)
					want.WriteString(text[at:a] + ins)
					at = b
				}
				want.WriteString(text[at:])
				typeText(r, ins)
				if c.Text() != want.String() {
					t.Fatalf("seed %d step %d: typing %q at %v in %q gave %q, want %q", seed, step, ins, sels, text, c.Text(), want.String())
				}
			case 3:
				press(r, []window.Key{window.KeyBackspace, window.KeyDelete, window.KeyEnter, window.KeyTab}[rng.IntN(4)], 0)
			case 4:
				press(r, []window.Key{window.KeyLeft, window.KeyRight, window.KeyUp, window.KeyDown}[rng.IntN(4)], window.ModShift)
				if c.Text() != text {
					t.Fatal("moving edited")
				}
			case 5:
				p := rng.IntN(c.buf.Len() + 1)
				c.Replace(p, min(c.buf.Len(), p+rng.IntN(6)), "P\n")
			}
			// The cursors are in order, apart, and between characters.
			got := c.Selections()
			slices.SortFunc(got, func(a, b CodeSelection) int { return min(a.Anchor, a.Caret) - min(b.Anchor, b.Caret) })
			end := -1
			for _, k := range got {
				lo, hi := min(k.Anchor, k.Caret), max(k.Anchor, k.Caret)
				if lo < end || lo == end && lo == hi || hi > c.buf.Len() {
					t.Fatalf("seed %d step %d: cursors %v in %d bytes", seed, step, got, c.buf.Len())
				}
				for _, p := range []int{lo, hi} {
					if p < c.buf.Len() && !utf8.RuneStart(c.buf.ByteAt(p)) {
						t.Fatalf("seed %d step %d: a cursor inside a character: %v", seed, step, got)
					}
				}
				end = hi
			}
			if step%8 == 0 {
				r.Frame()
			}
		}
		last := c.Text()
		n := 0
		for ; c.CanUndo(); n++ {
			c.Undo()
		}
		if c.Text() != first {
			t.Fatalf("seed %d: undoing all gave %q, want %q", seed, c.Text(), first)
		}
		for range n {
			c.Redo()
		}
		if c.Text() != last {
			t.Fatalf("seed %d: redoing all gave %q, want %q", seed, c.Text(), last)
		}
	}
}

func TestCodeCursorsClipboard(t *testing.T) {
	c, r, _ := markedCode(t, "[ab]\n|\n[c\nd]\nx")
	c.Copy()
	if r.Clipboard() != "ab\nc\nd" {
		t.Fatalf("clipboard %q", r.Clipboard())
	}
	// As many cursors as were copied: each its own, also one with a break.
	c.SetSelections([]CodeSelection{{0, 2}, {c.buf.Len(), c.buf.Len()}})
	c.Paste()
	wantMarked(t, c, "ab|\n\nc\nd\nxc\nd|")
	c.Undo()
	// As many lines as cursors.
	r.SetClipboard("1\r\n2\r\n3\r\n")
	c.SetSelections([]CodeSelection{{0, 0}, {3, 3}, {c.buf.Len(), c.buf.Len()}})
	c.Paste()
	wantMarked(t, c, "1|ab\n2|\nc\nd\nx3|")
	c.Undo()
	// Else all of it at each.
	c.SetSelections([]CodeSelection{{0, 0}, {3, 3}})
	c.Paste()
	wantMarked(t, c, "1\n2\n3\n|ab\n1\n2\n3\n|\nc\nd\nx")
	c.Undo()

	c.SetSelections([]CodeSelection{{0, 2}, {3, 3}, {c.buf.Len() - 1, c.buf.Len()}})
	press(r, window.KeyX, window.ModPrimary)
	wantMarked(t, c, "|\n|\nc\nd\n|")
	if r.Clipboard() != "ab\nx" {
		t.Fatalf("cut %q", r.Clipboard())
	}
	c.Undo()
	wantMarked(t, c, "[ab]\n|\nc\nd\n[x]")
}

func TestCodeCursorsMatches(t *testing.T) {
	c, r, _ := newTestCode(t, "foo food\nfoo Foo\nfoo")
	c.Select(10, 10)
	next := func(want string) {
		t.Helper()
		press(r, window.KeyD, window.ModPrimary)
		wantMarked(t, c, want)
	}
	// From a bare caret: the word, then whole words only, round the end.
	next("foo food\n[foo] Foo\nfoo")
	next("foo food\n[foo] Foo\n[foo]")
	if a, _ := c.Selection(); a != 17 {
		t.Errorf("the main cursor is at %d, want the one just added", a)
	}
	next("[foo] food\n[foo] Foo\n[foo]")
	next("[foo] food\n[foo] Foo\n[foo]")
	if c.SelectNextMatch() {
		t.Error("SelectNextMatch added a cursor with every match selected")
	}
	typeText(r, "x")
	wantMarked(t, c, "x| food\nx| Foo\nx|")
	c.Undo()

	// From selected text: also inside words.
	c.Select(0, 3)
	next("[foo] [foo]d\nfoo Foo\nfoo")
	press(r, window.KeyL, window.ModPrimary|window.ModShift)
	wantMarked(t, c, "[foo] [foo]d\n[foo] Foo\n[foo]")
	if a, _ := c.Selection(); a != 4 {
		t.Errorf("the main cursor went to %d", a)
	}
	c.Select(1, 1)
	if n := c.SelectAllMatches(); n != 3 {
		t.Errorf("%d whole words, want 3", n)
	}
	wantMarked(t, c, "[foo] food\n[foo] Foo\n[foo]")

	c.SetText("aaaaa  ")
	c.Select(1, 3)
	if n := c.SelectAllMatches(); n != 2 {
		t.Errorf("%d matches, want 2", n)
	}
	wantMarked(t, c, "a[aa][aa]  ")
	c.Select(7, 7)
	if c.SelectNextMatch() || c.SelectAllMatches() != 0 {
		t.Error("selected something with no word at the caret")
	}
	c.SetText(strings.Repeat("a\n", MaxCodeCursors+5))
	if n := c.SelectAllMatches(); n != MaxCodeCursors || c.SelectNextMatch() {
		t.Errorf("%d cursors, want the limit", n)
	}
}

// Neither search selects half of a "\r\n".
func TestCodeCursorsMatchesCRLF(t *testing.T) {
	for _, text := range []string{"a\rb\r\nc\rd", "a\nb\r\nc\nd"} {
		want := []CodeSelection{{6, 7}, {1, 2}}
		c, _, _ := newTestCode(t, text)
		c.Select(1, 2)
		if n := c.SelectAllMatches(); n != 2 || !slices.Equal(c.Selections(), want) {
			t.Errorf("%q: all: %d %v", text, n, c.Selections())
		}
		c.Select(1, 2)
		want = []CodeSelection{{1, 2}, {6, 7}}
		if !c.SelectNextMatch() || c.SelectNextMatch() || !slices.Equal(c.Selections(), want) {
			t.Errorf("%q: next: %v", text, c.Selections())
		}
	}
}

func TestCodeCursorsLines(t *testing.T) {
	c, r, _ := newTestCode(t, "abcd\nx\nabcd\nabcd")
	c.Select(3, 3)
	down := func() { press(r, window.KeyDown, window.ModPrimary|window.ModAlt) }
	down()
	wantMarked(t, c, "abc|d\nx|\nabcd\nabcd")
	down()
	wantMarked(t, c, "abc|d\nx|\nabc|d\nabcd")
	down()
	down()
	wantMarked(t, c, "abc|d\nx|\nabc|d\nabc|d")
	c.Select(7+3, 7+3)
	press(r, window.KeyUp, window.ModPrimary|window.ModAlt)
	wantMarked(t, c, "abcd\nx|\nabc|d\nabcd")
	// Shift+Alt does the same, for where Ctrl+Alt is taken.
	c.Select(7+3, 7+3)
	press(r, window.KeyDown, window.ModShift|window.ModAlt)
	wantMarked(t, c, "abcd\nx\nabc|d\nabc|d")
	c.Select(7+3, 7+3)
	press(r, window.KeyUp, window.ModShift|window.ModAlt)
	wantMarked(t, c, "abcd\nx|\nabc|d\nabcd")
}

func TestCodeCursorsColumns(t *testing.T) {
	c, _, _ := newTestCode(t, "abcdef\na\n\tbcd\n世界人\nabcdef")
	c.SelectColumns(0, 2, 3, 5)
	wantMarked(t, c, "ab[cde]f\na\n[\tb]cd\n世[界]人\nabcdef")
	c.SelectColumns(4, 4, 0, 2)
	wantMarked(t, c, "ab{cd}ef\na\n{\t}bcd\n世{界}人\nab{cd}ef")
	if _, b := c.Selection(); b != 4 {
		t.Errorf("the main cursor is not on toLine")
	}
	c.SelectColumns(1, 9, 1, 12)
	wantMarked(t, c, "abcdef\na|\n\tbcd\n世界人\nabcdef")
	c.SelectColumns(-3, -3, 99, 0)
	wantMarked(t, c, "|abcdef\n|a\n|\tbcd\n|世界人\n|abcdef")
}

func TestCodeCursorsPointer(t *testing.T) {
	c, r, _ := newTestCode(t, "abcdef\nabcdef\nabcdef")
	at := func(ln, col int) (float64, float64) {
		ox, oy := c.origin()
		w := c.WindowRect()
		return w.X + ox + float64(col)*c.cellW() + 1, w.Y + oy + c.lineTop(ln) + c.lineH()/2
	}
	button := func(ln, col int, down bool, m window.Mods) {
		x, y := at(ln, col)
		r.Handle(window.PointerEvent{Kind: window.PointerMove, X: x, Y: y, Mods: m})
		r.lastClick.count = 0 // no double clicks
		r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: down, X: x, Y: y, Mods: m})
	}
	tap := func(ln, col int, m window.Mods) { button(ln, col, true, m); button(ln, col, false, m) }
	alt := window.ModAlt
	tap(0, 1, 0)
	tap(1, 2, alt)
	tap(2, 3, alt)
	wantMarked(t, c, "a|bcdef\nab|cdef\nabc|def")
	tap(1, 2, alt) // takes it away
	wantMarked(t, c, "a|bcdef\nabcdef\nabc|def")
	button(1, 0, true, alt)
	button(1, 4, false, alt) // dragged
	wantMarked(t, c, "a|bcdef\n[abcd]ef\nabc|def")
	button(1, 5, true, alt)
	button(0, 0, false, alt) // over the others
	wantMarked(t, c, "{abcdef\nabcde}f\nabc|def")
	tap(0, 2, 0)
	wantMarked(t, c, "ab|cdef\nabcdef\nabcdef")
	button(2, 4, true, alt|window.ModShift)
	wantMarked(t, c, "ab[cd]ef\nab[cd]ef\nab[cd]ef")
	button(1, 1, false, alt|window.ModShift)
	wantMarked(t, c, "a{b}cdef\na{b}cdef\nabcdef")
	c.NoMultiCursor = true
	tap(2, 3, alt)
	wantMarked(t, c, "abcdef\nabcdef\nabc|def")
	press(r, window.KeyD, window.ModPrimary)
	wantMarked(t, c, "abcdef\nabcdef\nabc|def")
}

// TestCodeCursorsAppShortcut checks that a program's own shortcut on one of
// the keys that add cursors goes on working.
func TestCodeCursorsAppShortcut(t *testing.T) {
	c, r, _ := newTestCode(t, "foo foo")
	ran := 0
	a := NewAction("dup", "Duplicate", func() { ran++ })
	a.SetShortcuts("Primary+D")
	r.AddActions(a)
	press(r, window.KeyD, window.ModPrimary)
	if ran != 1 || c.hasSelection() {
		t.Errorf("the program's action ran %d times; selection %q", ran, c.SelectedText())
	}
	press(r, window.KeyL, window.ModPrimary|window.ModShift)
	wantMarked(t, c, "[foo] [foo]")
}

func TestCodeCursorsSelect(t *testing.T) {
	c, r, _ := newTestCode(t, "abc\ndef")
	calls := 0
	c.OnSelect = func(a, b int) { calls++ }
	c.SetSelections([]CodeSelection{{0, 2}, {5, 99}, {1, 3}, {7, 7}, {4, 4}})
	wantMarked(t, c, "[abc]\n|d[ef]")
	if got, want := fmt.Sprint(c.Selections()), "[{0 3} {5 7} {4 4}]"; got != want {
		t.Errorf("Selections %v, want %v", got, want)
	}
	if calls != 1 {
		t.Errorf("OnSelect called %d times, want once", calls)
	}
	c.SetSelections([]CodeSelection{{0, 1}, {4, 4}})
	if calls != 2 {
		t.Error("OnSelect not called for another cursor that moved")
	}
	c.SetSelections(nil)
	wantMarked(t, c, "[a]bc\n|def")
	// A program's edit moves them all.
	c.Replace(0, 0, "\n")
	wantMarked(t, c, "\n[a]bc\n|def")
	for name, f := range map[string]func(){
		"Select":        func() { c.Select(1, 1) },
		"GoToLine":      func() { c.GoToLine(1) },
		"SetText":       func() { c.SetText("abcdef") },
		"InsertSnippet": func() { c.InsertSnippet(0, 0, Snippet{Text: "x"}) },
		"AccessRequest": func() { c.AccessRequest(-1, a11y.Request{Kind: a11y.SetSelection, Start: 1, End: 1}) },
	} {
		c.SetSelections([]CodeSelection{{0, 1}, {3, 3}})
		if f(); len(c.Selections()) != 1 {
			t.Errorf("%s left %d cursors", name, len(c.Selections()))
		}
	}
	c.SetText("foo foo")
	c.SetReadOnly(true)
	c.SelectAllMatches()
	typeText(r, "x")
	press(r, window.KeyBackspace, 0)
	press(r, window.KeyTab, window.ModShift)
	c.IndentLines()
	c.WrapSelection("*", "*", "")
	if c.Text() != "foo foo" {
		t.Errorf("a read-only editor was edited: %q", c.Text())
	}
}

// TestCodeCursorsFolds checks that no cursor is left in a closed fold.
func TestCodeCursorsFolds(t *testing.T) {
	src := "a {\n b\n c\n}\nd {\n e\n}\nf"
	c, r, _ := newTestCode(t, src)
	c.SetFoldRanges([]FoldRange{{Start: 0, End: 2}, {Start: 4, End: 5}})
	c.SetSelections([]CodeSelection{{5, 5}, {len(src), len(src)}})
	c.Fold(0)
	wantMarked(t, c, "a {|\n b\n c\n}\nd {\n e\n}\nf|")
	c.SetSelections([]CodeSelection{{6, 6}, {len(src), len(src)}})
	if slices.Contains(c.Folded(), 0) {
		t.Error("a cursor put into a fold did not open it")
	}
	c.Fold(0)
	c.Fold(4)
	c.SetSelections([]CodeSelection{{3, 3}, {c.buf.LineEnd(4), c.buf.LineEnd(4)}})
	press(r, window.KeyDelete, 0)
	if slices.Contains(c.Folded(), 0) || c.Text() != "a { b\n c\n}\nd { e\n}\nf" {
		t.Errorf("deleting at closed folds: %q", c.Text())
	}
}

// TestCodeCursorsCompletion checks that no completion list opens or stays
// with several cursors.
func TestCodeCursorsCompletion(t *testing.T) {
	c, r, _ := newTestCode(t, "a\na\n")
	c.AutoComplete = true
	asked := 0
	c.OnComplete = func(int) []CompletionItem { asked++; return []CompletionItem{{Label: "foo"}} }
	c.Select(4, 4)
	typeText(r, "f")
	if asked != 1 || c.comp == nil {
		t.Fatal("no list with one cursor")
	}
	c.AddCursorAbove()
	if c.comp != nil {
		t.Error("the list stayed")
	}
	typeText(r, " ")
	typeText(r, "f")
	if asked != 1 || c.comp != nil {
		t.Error("asked for completions at several cursors")
	}
}

// TestCodeCursorsAnnounced checks what a screen reader gets: the main
// cursor, and how many there are when a key changes that.
func TestCodeCursorsAnnounced(t *testing.T) {
	_, r, _ := newTestCode(t, "foo foo")
	codeAccessNode(t, r)
	r.acc = &Access{}
	said := func() string {
		var s []string
		for _, a := range r.announced {
			s = append(s, a.text)
		}
		r.announced = nil
		return strings.Join(s, ",")
	}
	press(r, window.KeyD, window.ModPrimary)
	if s := said(); s != "" {
		t.Errorf("said %q for one cursor", s)
	}
	press(r, window.KeyD, window.ModPrimary)
	if s := said(); s != "2 cursors" {
		t.Errorf("said %q", s)
	}
	typeText(r, "x")
	if s := said(); s != "" {
		t.Errorf("said %q for typing", s)
	}
	press(r, window.KeyEscape, 0)
	if s := said(); s != "1 cursor" {
		t.Errorf("said %q", s)
	}
}

// TestCodeCursorsPaint checks that every cursor and selection is drawn.
func TestCodeCursorsPaint(t *testing.T) {
	c, r, h := newTestCode(t, "abcdef\nabcdef\nabcdef\n")
	c.HideCurrentLine = true
	paint := func() []byte { c.Invalidate(); r.Frame(); return slices.Clone(h.fb.Pix) }
	// diff reports the lines on which two frames differ.
	diff := func(a, b []byte) string {
		var out []string
		w := c.WindowRect()
		_, oy := c.origin()
		for ln := range 4 {
			y0 := int(w.Y + oy + c.lineTop(ln))
			y1 := y0 + int(c.lineH())
			if !slices.Equal(a[y0*h.fb.Stride:y1*h.fb.Stride], b[y0*h.fb.Stride:y1*h.fb.Stride]) {
				out = append(out, fmt.Sprint(ln))
			}
		}
		return strings.Join(out, " ")
	}
	c.Select(21, 21)
	base := paint()
	c.SetSelections([]CodeSelection{{1, 1}, {8, 10}, {21, 21}})
	if d := diff(base, paint()); d != "0 1" {
		t.Errorf("another caret and selection show on lines %q, want 0 and 1", d)
	}
	snapshot(t, r, "codecursors")
}

// BenchmarkCodeCursorsType types at a thousand cursors.
func BenchmarkCodeCursorsType(b *testing.B) {
	for _, n := range []int{1, 1000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			c, r, _ := newTestCode(b, strings.Repeat("foo bar\n", n))
			c.SelectAllMatches()
			for b.Loop() {
				typeText(r, "x")
				r.Frame()
			}
		})
	}
}
