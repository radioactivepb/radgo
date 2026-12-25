package widget

import (
	"math/rand"
	"strings"
	"testing"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/text/buffer"
	"git.radon.win/radon/radgo/radui/window"
)

// codeSnip makes a Snippet from s, in which «1:text» is a stop visited
// first (the same number again is a mirror) and «0:» the final one.
// Stops may nest.
func codeSnip(s string) Snippet {
	var text strings.Builder
	ranges := map[byte][]SnippetRange{}
	type open struct {
		n     byte
		start int
		at    int
	}
	var stack []open
	for i := 0; i < len(s); {
		switch {
		case strings.HasPrefix(s[i:], "«"):
			n := s[i+len("«")]
			stack = append(stack, open{n, text.Len(), len(ranges[n])})
			ranges[n] = append(ranges[n], SnippetRange{})
			i += len("«") + 2
		case strings.HasPrefix(s[i:], "»"):
			o := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			ranges[o.n][o.at] = SnippetRange{o.start, text.Len()}
			i += len("»")
		default:
			text.WriteByte(s[i])
			i++
		}
	}
	sn := Snippet{Text: text.String()}
	for _, n := range []byte("1234567890") {
		if r := ranges[n]; r != nil {
			sn.Stops = append(sn.Stops, SnippetStop{Ranges: r})
		}
	}
	return sn
}

// codeSel returns the text with the selection in brackets.
func codeSel(c *CodeEditor) string {
	a, b := c.Selection()
	s := c.Text()
	return s[:a] + "[" + s[a:b] + "]" + s[b:]
}

func wantSnip(t *testing.T, c *CodeEditor, want string) {
	t.Helper()
	if got := codeSel(c); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestCodeEditorSnippetStops(t *testing.T) {
	c, r, _ := newTestCode(t, "\tx\n")
	c.Select(2, 2)
	changes := 0
	c.OnChange = func() { changes++ }
	c.InsertSnippet(2, 2, codeSnip("for «1:i» := «2:0»; i < «3:n»; i++ {\n\t«0:»\n}"))
	// The later lines take the line's indentation, their tabs the unit.
	wantSnip(t, c, "\txfor [i] := 0; i < n; i++ {\n\t    \n\t}\n")
	if !c.SnippetActive() || changes != 1 {
		t.Fatalf("active %v, changes %d", c.SnippetActive(), changes)
	}
	typeText(r, "k")
	press(r, window.KeyTab, 0)
	wantSnip(t, c, "\txfor k := [0]; i < n; i++ {\n\t    \n\t}\n")
	press(r, window.KeyTab, 0)
	wantSnip(t, c, "\txfor k := 0; i < [n]; i++ {\n\t    \n\t}\n")
	press(r, window.KeyTab, window.ModShift)
	wantSnip(t, c, "\txfor k := [0]; i < n; i++ {\n\t    \n\t}\n")
	press(r, window.KeyTab, window.ModShift)
	press(r, window.KeyTab, window.ModShift) // the first: it stays
	wantSnip(t, c, "\txfor [k] := 0; i < n; i++ {\n\t    \n\t}\n")
	press(r, window.KeyTab, 0)
	press(r, window.KeyTab, 0)
	press(r, window.KeyTab, 0)
	wantSnip(t, c, "\txfor k := 0; i < n; i++ {\n\t    []\n\t}\n")
	if c.SnippetActive() {
		t.Fatal("active at the final stop")
	}
	press(r, window.KeyTab, 0) // indents again
	wantSnip(t, c, "\txfor k := 0; i < n; i++ {\n\t        []\n\t}\n")
	// The insertion was one undo step.
	c.SetText("ab")
	c.InsertSnippet(1, 1, codeSnip("(«1:x», «2:y»)"))
	c.Undo()
	if c.Text() != "ab" || c.SnippetActive() {
		t.Fatalf("after undo: %q, active %v", c.Text(), c.SnippetActive())
	}
	// Also when the first stop is all of it, over other text or none.
	for _, end := range []int{1, 2} {
		c.SetText("ab")
		c.InsertSnippet(1, end, codeSnip("«1:xyz»«0:»"))
		typeText(r, "q")
		c.Undo()
		if !c.SnippetActive() {
			t.Fatalf("undo of typing ended the mode: %q", codeSel(c))
		}
		c.Undo()
		if c.Text() != "ab" || c.SnippetActive() {
			t.Fatalf("after undo: %q, active %v", c.Text(), c.SnippetActive())
		}
	}
}

func TestCodeEditorSnippetMirrors(t *testing.T) {
	c, r, _ := newTestCode(t, "")
	c.InsertSnippet(0, 0, codeSnip("«1:v» := get(); use(«1:v», «2:x», «1:v»)«0:»"))
	typeText(r, "a")
	wantSnip(t, c, "a[] := get(); use(a, x, a)")
	typeText(r, "bé")
	wantSnip(t, c, "abé[] := get(); use(abé, x, abé)")
	press(r, window.KeyBackspace, 0)
	wantSnip(t, c, "ab[] := get(); use(ab, x, ab)")
	// One undo step takes the key back from the mirrors too, and the
	// mode stays.
	c.Undo()
	wantSnip(t, c, "abé[] := get(); use(abé, x, abé)")
	if !c.SnippetActive() {
		t.Fatal("undo in the stop ended the mode")
	}
	c.Redo() // the caret goes to the last place redone, a mirror
	wantSnip(t, c, "ab := get(); use(ab, x, ab[])")
	if !c.SnippetActive() {
		t.Fatal("redo in the stop ended the mode")
	}
	c.Select(2, 2)
	// The keys in the middle and at the start of the stop.
	press(r, window.KeyLeft, 0)
	press(r, window.KeyLeft, 0)
	typeText(r, "_")
	wantSnip(t, c, "_[]ab := get(); use(_ab, x, _ab)")
	// A mirror clicked into and typed in is mirrored too.
	i := strings.Index(c.Text(), "use(") + 4
	c.Select(i+3, i+3)
	typeText(r, "9")
	wantSnip(t, c, "_ab9 := get(); use(_ab9[], x, _ab9)")
	press(r, window.KeyTab, 0)
	wantSnip(t, c, "_ab9 := get(); use(_ab9, [x], _ab9)")
	typeText(r, "y")
	press(r, window.KeyTab, 0)
	wantSnip(t, c, "_ab9 := get(); use(_ab9, y, _ab9)[]")
	if c.SnippetActive() {
		t.Fatal("still active")
	}
}

// Enter in a later mirror leaves the caret there, after the earlier
// ones grew too.
func TestCodeEditorSnippetEnterInMirror(t *testing.T) {
	c, r, _ := newTestCode(t, "")
	c.InsertSnippet(0, 0, codeSnip("«1:a»;«1:a»;«0:»"))
	c.Select(3, 3)
	press(r, window.KeyEnter, 0)
	wantSnip(t, c, "a\n;a\n[];")
}

func TestCodeEditorSnippetAdjacentAndNested(t *testing.T) {
	c, r, _ := newTestCode(t, "")
	c.InsertSnippet(0, 0, codeSnip("<«1:»«2:»«0:»>"))
	typeText(r, "ab")
	press(r, window.KeyTab, 0)
	typeText(r, "cd")
	wantSnip(t, c, "<abcd[]>")
	press(r, window.KeyTab, window.ModShift)
	wantSnip(t, c, "<[ab]cd>")
	press(r, window.KeyTab, 0)
	wantSnip(t, c, "<ab[cd]>")
	press(r, window.KeyTab, 0)
	wantSnip(t, c, "<abcd[]>")

	// A placeholder inside a placeholder.
	nested := codeSnip("f(«1:a, «2:b»»)«0:»")
	c.SetText("")
	c.InsertSnippet(0, 0, nested)
	wantSnip(t, c, "f([a, b])")
	press(r, window.KeyTab, 0)
	wantSnip(t, c, "f(a, [b])")
	typeText(r, "long")
	press(r, window.KeyTab, window.ModShift)
	wantSnip(t, c, "f([a, long])")
	// Typing over the outer one takes the inner stop with it.
	typeText(r, "z")
	press(r, window.KeyTab, 0)
	wantSnip(t, c, "f(z)[]")
	if c.SnippetActive() {
		t.Fatal("still active")
	}
}

func TestCodeEditorSnippetEnds(t *testing.T) {
	c, r, _ := newTestCode(t, "")
	sn := codeSnip("f(«1:a», «2:b»)«0:»;")
	start := func() {
		t.Helper()
		c.SetText("before\n\nafter")
		c.InsertSnippet(7, 7, sn)
		if !c.SnippetActive() {
			t.Fatal("not active")
		}
	}
	ended := func(what string) {
		t.Helper()
		if c.SnippetActive() {
			t.Fatalf("%s kept the mode: %q", what, codeSel(c))
		}
	}
	start()
	press(r, window.KeyEscape, 0)
	ended("Escape")
	wantSnip(t, c, "before\nf([a], b);\nafter")

	start()
	press(r, window.KeyUp, 0)
	ended("Up")

	start()
	c.Select(0, 0)
	ended("Select outside")

	start()
	c.SelectAll()
	ended("SelectAll")

	start()
	c.Replace(7, 9, "g[") // the static text
	ended("an edit in the static text")

	start()
	c.Replace(12, 13, "bb") // another stop
	ended("an edit in another stop")

	start()
	press(r, window.KeyLeft, 0) // to the stop's start
	press(r, window.KeyBackspace, 0)
	ended("Backspace out of the stop")

	start()
	c.Replace(0, 0, "x") // outside, then an edit across the start
	if !c.SnippetActive() {
		t.Fatal("an edit outside ended the mode")
	}
	c.Replace(6, 9, "")
	ended("an edit across the start")

	// Undo of an earlier edit inside another stop ends it too.
	start()
	typeText(r, "q")
	press(r, window.KeyTab, 0)
	c.Undo()
	ended("undo in another stop")

	start()
	c.SetText("other")
	ended("SetText")

	start()
	c.SetReadOnly(true)
	press(r, window.KeyTab, 0)
	wantSnip(t, c, "before\nf([a], b);\nafter")
	c.InsertSnippet(0, 0, sn)
	wantSnip(t, c, "before\nf([a], b);\nafter")
	c.SetReadOnly(false)
}

func TestCodeEditorSnippetProgramEdits(t *testing.T) {
	c, r, _ := newTestCode(t, "")
	// Edits outside the snippet, at its very ends too, move it.
	c.SetText("")
	c.InsertSnippet(0, 0, codeSnip("«1:».«2:b»«0:»"))
	c.Replace(0, 0, "import\n")
	typeText(r, "a")
	if err := c.Buffer().Apply([]buffer.Edit{{Off: 0, Text: []byte("//\n")}, {Off: c.Buffer().Len(), Text: []byte(";")}}); err != nil {
		t.Fatal(err)
	}
	press(r, window.KeyTab, 0)
	wantSnip(t, c, "//\nimport\na.[b];")
	if !c.SnippetActive() {
		t.Fatal("ended")
	}
	press(r, window.KeyTab, 0)
	wantSnip(t, c, "//\nimport\na.b[];")
}

func TestCodeEditorSnippetCompletion(t *testing.T) {
	c, r, h := newTestCode(t, "package p\n\npri")
	sn := codeSnip("Println(«1:a»)«0:»")
	c.OnComplete = func(int) []CompletionItem {
		return []CompletionItem{{Label: "Println", Snippet: &sn}}
	}
	done := 0
	c.OnCompleted = func(CompletionItem) {
		done++
		c.Replace(9, 9, "\n\nimport \"fmt\"")
	}
	c.Select(c.Buffer().Len(), c.Buffer().Len())
	c.Complete()
	press(r, window.KeyTab, 0)
	wantSnip(t, c, "package p\n\nimport \"fmt\"\n\nPrintln([a])")
	if done != 1 || !c.SnippetActive() {
		t.Fatalf("done %d, active %v", done, c.SnippetActive())
	}
	// Completion while typing in the stop: Tab is the list's after
	// Ctrl+Space.
	c.AutoComplete = true
	c.OnComplete = func(int) []CompletionItem { return []CompletionItem{{Label: "value"}} }
	c.OnCompleted = nil
	typeText(r, "v")
	if !c.CompletionsShown() {
		t.Fatal("no list in a stop")
	}
	press(r, window.KeyEscape, 0)
	if c.CompletionsShown() || !c.SnippetActive() {
		t.Fatal("Escape did not close only the list")
	}
	press(r, window.KeySpace, window.ModCtrl)
	press(r, window.KeyTab, 0)
	wantSnip(t, c, "package p\n\nimport \"fmt\"\n\nPrintln(value[])")
	press(r, window.KeyTab, 0)
	wantSnip(t, c, "package p\n\nimport \"fmt\"\n\nPrintln(value)[]")

	// A word that starts before the stop is completed in the mode.
	c.SetText("")
	c.InsertSnippet(0, 0, codeSnip("get«1:»()«0:»"))
	c.OnComplete = func(int) []CompletionItem { return []CompletionItem{{Label: "getName"}} }
	typeText(r, "N")
	c.Complete()
	press(r, window.KeyEnter, 0)
	wantSnip(t, c, "getName[]()")
	if !c.SnippetActive() {
		t.Fatal("completing a word ended the mode")
	}

	// A click on a row of the list, with the keyboard kept.
	c.AutoComplete = false
	c.SetText("")
	c.OnComplete = func(int) []CompletionItem {
		s := codeSnip("«1:a»«0:»")
		s.Stops[0].Choices = []string{"a", "b"}
		return []CompletionItem{{Label: "pick", Snippet: &s}}
	}
	c.Complete()
	r.Frame()
	r.Paint(h.Framebuffer())
	lr := c.comp.list.WindowRect()
	click(r, lr.X+10, lr.Y+c.comp.list.RowHeight/2)
	r.Frame()
	wantSnip(t, c, "[a]")
	if r.Focus() != Widget(c) || !c.CompletionsShown() || !c.SnippetActive() {
		t.Fatalf("focus %T, list %v, active %v", r.Focus(), c.CompletionsShown(), c.SnippetActive())
	}
}

func TestCodeEditorSnippetChoices(t *testing.T) {
	c, r, h := newTestCode(t, "")
	sn := codeSnip("«1:int» x; «2:n»; «1:int» y«0:»")
	sn.Stops[0].Choices = []string{"uint", "int", "string"}
	c.InsertSnippet(0, 0, sn)
	if got := codeCompShown(c); strings.Join(got, ",") != "uint,int,string" || c.comp.list.SelectedIndex() != 1 {
		t.Fatalf("shown %v", got)
	}
	r.Frame()
	r.Paint(h.Framebuffer())
	press(r, window.KeyDown, 0)
	press(r, window.KeyTab, 0)
	wantSnip(t, c, "string[] x; n; string y")
	if c.CompletionsShown() || !c.SnippetActive() {
		t.Fatal("after the choice")
	}
	c.Undo()
	wantSnip(t, c, "int[] x; n; int y")
	press(r, window.KeyTab, 0)
	wantSnip(t, c, "int x; [n]; int y")
	press(r, window.KeyTab, window.ModShift)
	if !c.CompletionsShown() {
		t.Fatal("no choices on the way back")
	}
	// Typing over the choice closes the list and is mirrored.
	typeText(r, "f")
	if c.CompletionsShown() {
		t.Fatal("list open after typing")
	}
	wantSnip(t, c, "f[] x; n; f y")
	press(r, window.KeyTab, window.ModShift)
	press(r, window.KeyEscape, 0)
	c.SetText("")
	c.InsertSnippet(0, 0, sn)
	press(r, window.KeyEscape, 0) // the list
	if c.CompletionsShown() || !c.SnippetActive() {
		t.Fatal("first Escape")
	}
	press(r, window.KeyEscape, 0) // the mode
	if c.SnippetActive() {
		t.Fatal("second Escape")
	}
}

func TestCodeEditorSnippetInside(t *testing.T) {
	c, r, _ := newTestCode(t, "")
	c.InsertSnippet(0, 0, codeSnip("f(«1:a», «2:b»)«0:»"))
	// A snippet with no more than one stop is text in the current one.
	a, b := c.Selection()
	c.InsertSnippet(a, b, codeSnip("g()«0:»"))
	wantSnip(t, c, "f(g()[], b)")
	a, b = c.Selection()
	c.InsertSnippet(a, b, codeSnip(".h(«0:»)"))
	wantSnip(t, c, "f(g().h([]), b)")
	press(r, window.KeyTab, 0)
	wantSnip(t, c, "f(g().h(), [b])")
	// One with stops of its own takes over.
	a, b = c.Selection()
	c.InsertSnippet(a, b, codeSnip("k(«1:x», «2:y»)«0:»"))
	wantSnip(t, c, "f(g().h(), k([x], y))")
	press(r, window.KeyTab, 0)
	press(r, window.KeyTab, 0)
	wantSnip(t, c, "f(g().h(), k(x, y)[])")
	if c.SnippetActive() {
		t.Fatal("the outer mode came back")
	}
}

func TestCodeEditorSnippetIME(t *testing.T) {
	c, r, h := newTestCode(t, "")
	c.InsertSnippet(0, 0, codeSnip("«1:a» = «1:a»«0:»"))
	c.IME(window.IMEEvent{Preedit: "にほ", CursorBegin: -1})
	r.Frame()
	r.Paint(h.Framebuffer())
	press(r, window.KeyTab, 0) // the composed text stays where it is
	if c.Text() != "a = a" || !c.SnippetActive() {
		t.Fatalf("composing: %q", c.Text())
	}
	c.IME(window.IMEEvent{Commit: "日本", CursorBegin: -1})
	wantSnip(t, c, "日本[] = 日本")
}

func TestCodeEditorSnippetTextForms(t *testing.T) {
	c, r, h := newTestCode(t, "  a\r\nb")
	c.UseTabs = true
	c.InsertSnippet(3, 3, Snippet{Text: "{\r\n\t\n}", Stops: []SnippetStop{{Ranges: []SnippetRange{{4, 4}}}}})
	wantSnip(t, c, "  a{\r\n  \t[]\r\n  }\r\nb")
	// A stop over several lines, and one in a line laid out in chunks.
	long := strings.Repeat("ab ", codeLongLine)
	c.SetText(long)
	c.InsertSnippet(len(long), len(long), codeSnip("«1:one\ntwo» «2:»«3:z»«0:»"))
	r.Frame()
	r.Paint(h.Framebuffer())
	c.ScrollTo(c.Offset())
	typeText(r, "1")
	press(r, window.KeyTab, 0)
	typeText(r, "2")
	press(r, window.KeyTab, 0)
	wantSnip(t, c, long+"1 2[z]")
	r.Frame()
	r.Paint(h.Framebuffer())
}

func TestCodeEditorSnippetBadInput(t *testing.T) {
	// An editor not in a Root takes one too.
	d := NewCodeEditor()
	sn := codeSnip("«1:a»,«2:b»«0:»")
	sn.Stops[0].Choices = []string{"x"}
	d.InsertSnippet(0, 0, sn)
	if d.Text() != "a,b" || !d.SnippetActive() || d.CompletionsShown() {
		t.Fatalf("detached: %q", d.Text())
	}

	c, r, h := newTestCode(t, "héllo")
	c.InsertSnippet(-5, 99, Snippet{Text: "é€", Stops: []SnippetStop{
		{Ranges: []SnippetRange{{-1, 2}, {3, 1}, {0, 99}}},
		{Ranges: []SnippetRange{{1, 3}, {0, 5}, {0, 5}, {0, 2}}},
		{},
		{Ranges: []SnippetRange{{5, 5}}},
	}})
	if c.Text() != "é€" {
		t.Fatalf("text %q", c.Text())
	}
	c.SetText("héllo")
	c.InsertSnippet(2, 2, Snippet{}) // inside é: before it
	wantSnip(t, c, "h[]éllo")
	// Very many stops are cut off, keeping the last.
	many := Snippet{Text: strings.Repeat("a", 3000)}
	for i := range 3000 {
		many.Stops = append(many.Stops, SnippetStop{Ranges: []SnippetRange{{i, i + 1}}})
	}
	c.SetText("")
	c.InsertSnippet(0, 0, many)
	if n := len(c.snip.spans); n != codeSnippetLimit || c.snip.spans[n-1].start != 2999 {
		t.Fatalf("%d spans", n)
	}

	// Random snippets and edits never panic, and leave valid text.
	rng := rand.New(rand.NewSource(1))
	parts := []string{"a", "é", " ", "\n", "\t", "\r\n", "(", "€"}
	keys := []window.Key{window.KeyTab, window.KeyTab, window.KeyLeft, window.KeyRight, window.KeyBackspace, window.KeyDelete, window.KeyUp, window.KeyEnter, window.KeyHome}
	for run := range 600 {
		c.SetText("x\ny")
		var text strings.Builder
		for range rng.Intn(12) {
			text.WriteString(parts[rng.Intn(len(parts))])
		}
		s := Snippet{Text: text.String()}
		for range rng.Intn(5) {
			var st SnippetStop
			for range rng.Intn(4) {
				a := rng.Intn(text.Len() + 2)
				st.Ranges = append(st.Ranges, SnippetRange{a, a + rng.Intn(6)*rng.Intn(2)})
			}
			s.Stops = append(s.Stops, st)
		}
		c.InsertSnippet(rng.Intn(4), rng.Intn(4), s)
		for range 30 {
			switch rng.Intn(8) {
			case 0:
				c.Undo()
			case 1:
				c.Redo()
			case 2:
				n := c.Buffer().Len()
				a := rng.Intn(n + 1)
				c.Replace(a, a+rng.Intn(3), parts[rng.Intn(len(parts))])
			case 3:
				mods := window.Mods(0)
				if rng.Intn(3) == 0 {
					mods = window.ModShift
				}
				press(r, keys[rng.Intn(len(keys))], mods)
			case 4:
				a, b := c.Selection()
				c.InsertSnippet(a, b, s)
			default:
				typeText(r, parts[rng.Intn(3)])
			}
			if !utf8.ValidString(c.Text()) {
				t.Fatalf("run %d: invalid text %q", run, c.Text())
			}
			if sn := c.snip; sn != nil {
				for _, x := range sn.spans {
					if !x.dead && (x.start < sn.start || x.end < x.start || x.end > sn.end || sn.end > c.Buffer().Len()) {
						t.Fatalf("run %d: span %+v of snippet [%d,%d] in %q", run, x, sn.start, sn.end, c.Text())
					}
				}
			}
		}
		if run%50 == 0 {
			r.Frame()
			r.Paint(h.Framebuffer())
		}
	}
}

// An undo or redo puts every stop back where it was at that text, also
// where the change alone does not tell whose text it was.
func TestCodeEditorSnippetUndoStops(t *testing.T) {
	c, r, _ := newTestCode(t, "")
	insert := func(s string) {
		c.SetText("")
		c.InsertSnippet(0, 0, codeSnip(s))
	}
	// Two stops that touch: the text deleted in the first is not taken
	// for text of the second.
	insert("«1:async »«2:name»;«2:name»«0:»")
	press(r, window.KeyBackspace, 0)
	press(r, window.KeyTab, 0)
	c.Undo()
	typeText(r, "x")
	wantSnip(t, c, "async x[]name;xname")
	// Mirrors that touch.
	insert("(«1:ab»«1:ab»)«0:»")
	press(r, window.KeyBackspace, 0)
	c.Undo()
	typeText(r, "x")
	wantSnip(t, c, "(abx[]abx)")
	c.Undo()
	c.Redo()
	typeText(r, "y")
	if got := c.Text(); got != "(abxyabxy)" {
		t.Fatalf("after redo: %q", got)
	}
	// A nested stop that was typed over comes back.
	insert("(«1:a, «2:b»»)«0:»")
	typeText(r, "q")
	c.Undo()
	press(r, window.KeyTab, 0)
	wantSnip(t, c, "(a, [b])")
	// Undo of typing in a snippet left with no text but it.
	insert("«1:xyz»«0:»")
	press(r, window.KeyBackspace, 0)
	typeText(r, "q")
	c.Undo()
	if !c.SnippetActive() {
		t.Fatal("undo of typing ended the mode")
	}
	c.Undo()
	wantSnip(t, c, "xyz[]")
	c.Undo()
	if c.Text() != "" || c.SnippetActive() {
		t.Fatalf("insertion undone: %q, active %v", c.Text(), c.SnippetActive())
	}
}

// The list of choices follows an import that comes late, and closes when
// a program's edit ends the mode.
func TestCodeEditorSnippetChoicesLateEdit(t *testing.T) {
	c, r, h := newTestCode(t, "x\n\n")
	r.Frame()
	r.Paint(h.Framebuffer())
	sn := codeSnip("f(«1:a», «2:b»)«0:»")
	sn.Stops[0].Choices = []string{"a", "b"}
	c.InsertSnippet(3, 3, sn)
	y := c.comp.layer.Anchor.Y
	c.Buffer().Insert(0, []byte("i\ni\n")) // as a language server's edits
	r.Frame()
	if got := c.comp.layer.Anchor.Y; got != y+2*c.lineH() {
		t.Fatalf("list at %v, want %v", got, y+2*c.lineH())
	}
	press(r, window.KeyDown, 0)
	press(r, window.KeyEnter, 0)
	wantSnip(t, c, "i\ni\nx\n\nf(b[], b)")
	press(r, window.KeyTab, window.ModShift)
	press(r, window.KeyTab, 0)
	press(r, window.KeyTab, window.ModShift)
	if !c.CompletionsShown() {
		t.Fatal("no choices")
	}
	c.Buffer().Replace(7, 1, []byte("g")) // the static text
	r.Frame()
	if c.SnippetActive() || c.CompletionsShown() {
		t.Fatalf("active %v, list %v", c.SnippetActive(), c.CompletionsShown())
	}
}

// A completion of what already stands there still puts the caret after
// it, in snippet mode as out of it.
func TestCodeEditorSnippetCompleteSame(t *testing.T) {
	c, r, _ := newTestCode(t, "")
	c.OnComplete = func(int) []CompletionItem {
		return []CompletionItem{{Label: "getName", HasRange: true, Start: 0, End: 7}}
	}
	c.InsertSnippet(0, 0, codeSnip("get«1:Name»()«0:»"))
	c.Select(4, 4)
	c.Complete()
	press(r, window.KeyEnter, 0)
	wantSnip(t, c, "getName[]()")
}

// An undo that brings back text deleted at an end of the snippet, in
// another stop than the current one, ends the mode, as anywhere else in
// it; typing would not go where the stop was. A program's text there does
// not.
func TestCodeEditorSnippetUndoAtEnds(t *testing.T) {
	for _, tc := range []struct{ snip, want string }{
		{"«1:pkg».New(«2:arg»)«0:»", "x := pkg.New(arg)"},
		{"«2:pkg».New(«1:arg»)«0:»", "x := pkg.New(arg)"},
		{"«2:a» + «1:b»«0:»", "x := a + b"},
	} {
		c, r, _ := newTestCode(t, "x := ")
		c.InsertSnippet(5, 5, codeSnip(tc.snip))
		press(r, window.KeyDelete, 0)
		press(r, window.KeyTab, 0)
		c.Undo()
		if c.Text() != tc.want || c.SnippetActive() {
			t.Errorf("%s: %q, mode %v", tc.snip, c.Text(), c.SnippetActive())
		}
	}
	// Redo of an import at the snippet's start keeps the mode.
	c, r, _ := newTestCode(t, "")
	c.InsertSnippet(0, 0, codeSnip("«1:pkg».New(«2:arg»)«0:»"))
	press(r, window.KeyTab, 0)
	c.Replace(0, 0, "import pkg\n")
	c.Undo()
	press(r, window.KeyTab, 0) // the undo left the caret in the first stop
	c.Redo()
	if !c.SnippetActive() {
		t.Fatalf("mode ended at %q", c.Text())
	}
	first := c.snip.spans[c.snip.stops[0][0]]
	if got := c.slice(first.start, first.end); got != "pkg" {
		t.Fatalf("stop 1 is %q of %q", got, c.Text())
	}
}

// Tab is the snippet's while a list that opened by itself shows: it must
// not insert anything on the way to the next stop. It is the list's once
// the arrows have moved the highlight (and after Ctrl+Space, see
// TestCodeEditorSnippetCompletion). Enter takes the item.
func TestCodeEditorSnippetTabWithList(t *testing.T) {
	c, r, _ := newTestCode(t, "")
	list := func() {
		t.Helper()
		c.SetText("")
		c.InsertSnippet(0, 0, codeSnip("f(«1:a», «2:b»)«0:»"))
		typeText(r, "x")
		c.ShowCompletions(c.caret.Offset(), []CompletionItem{{Label: "xml"}, {Label: "x509"}})
		if !c.CompletionsShown() {
			t.Fatal("no list")
		}
	}
	list()
	press(r, window.KeyTab, 0)
	wantSnip(t, c, "f(x, [b])")
	if c.CompletionsShown() {
		t.Fatal("the list stayed")
	}
	list()
	press(r, window.KeyDown, 0)
	press(r, window.KeyTab, 0)
	if got := c.Text(); got == "f(x, b)" || !c.SnippetActive() {
		t.Fatalf("after Down, Tab gave %q, active %v", got, c.SnippetActive())
	}
	list()
	press(r, window.KeyEnter, 0)
	if got := c.Text(); got == "f(x, b)" || !c.SnippetActive() {
		t.Fatalf("Enter gave %q, active %v", got, c.SnippetActive())
	}
}

// Hints a server places inside a snippet being filled in, where the code
// does not parse yet, do not show until the mode ends.
func TestCodeEditorSnippetHidesHints(t *testing.T) {
	c, r, _ := newTestCode(t, "")
	c.InsertSnippet(0, 0, codeSnip("f(«1:a», «2:b»)«0:»"))
	before := c.row(0).ins
	c.SetInlayHints([]InlayHint{{Offset: 3, Text: "times:"}})
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	if n := len(c.row(0).ins); n != 0 || len(before) != 0 {
		t.Fatalf("%d hints shown in a snippet", n)
	}
	press(r, window.KeyEscape, 0)
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	if n := len(c.row(0).ins); n != 1 {
		t.Fatalf("%d hints shown after it", n)
	}
}

// Plain text a program puts in the current stop is not the word being
// completed: the list goes, and so does an answer still to come, or
// taking an item would replace that text (#469).
func TestCodeEditorSnippetProgramPlainCompletion(t *testing.T) {
	c, r, _ := newTestCode(t, "")
	c.OnComplete = func(int) []CompletionItem { return nil }
	items := []CompletionItem{{Label: "barista"}}
	c.InsertSnippet(0, 0, codeSnip("f(«1:a», «2:b»)«0:»"))
	press(r, window.KeyDelete, 0)
	insert := func() {
		a, b := c.Selection()
		c.InsertSnippet(a, b, Snippet{Text: "bar"})
	}

	c.ShowCompletions(2, items)
	if !c.CompletionsShown() {
		t.Fatal("no list")
	}
	insert()
	if c.CompletionsShown() || !c.SnippetActive() {
		t.Errorf("list %v, snippet %v", c.CompletionsShown(), c.SnippetActive())
	}
	wantSnip(t, c, "f(bar[], b)")

	c.Replace(2, 5, "")
	c.Select(2, 2)
	c.Complete()
	insert()
	c.ShowCompletions(2, items)
	if c.CompletionsShown() {
		t.Errorf("a late answer over the program's text in %q", c.Text())
	}
}

// Mirrors are the editor's edits and not the user's, so a list in a stop
// that has one, right after it too, stays while the word is typed, and
// takes the word in the stop and its mirrors.
func TestCodeEditorSnippetMirrorCompletion(t *testing.T) {
	for _, m := range []struct{ snip, want string }{
		{"f(«1:», «1:»)«0:»", "f(fooBar, fooBar)"},
		{"f(«1:x»«1:x»)«0:»", "f(fooBarfooBar)"},
		{"«1:» = «1:»«0:»", "fooBar = fooBar"},
	} {
		c, r, _ := newTestCode(t, "")
		c.OnComplete = func(int) []CompletionItem { return codeCompItems("fooBar") }
		c.AutoComplete = true
		c.InsertSnippet(0, 0, codeSnip(m.snip))
		typeText(r, "f")
		r.Frame()
		typeText(r, "o")
		r.Frame()
		if !c.CompletionsShown() {
			t.Errorf("%s: no list in %q", m.snip, c.Text())
			continue
		}
		press(r, window.KeyEnter, 0)
		if got := c.Text(); got != m.want {
			t.Errorf("%s: got %q, want %q", m.snip, got, m.want)
		}
	}
}

// A choice replaces the stop's text: not one that a program has added to
// since the list opened (#469).
func TestCodeEditorSnippetChoiceProgramText(t *testing.T) {
	c, r, _ := newTestCode(t, "")
	c.InsertSnippet(0, 0, Snippet{Text: "f(x)", Stops: []SnippetStop{
		{Ranges: []SnippetRange{{2, 3}}, Choices: []string{"x", "choice"}},
		{Ranges: []SnippetRange{{4, 4}}},
	}})
	c.Replace(3, 3, "+1") // taken into the stop and its selection
	wantSnip(t, c, "f([x+1])")
	press(r, window.KeyDown, 0)
	press(r, window.KeyEnter, 0)
	if c.CompletionsShown() || !strings.Contains(c.Text(), "x+1") {
		t.Errorf("list %v, text %q", c.CompletionsShown(), c.Text())
	}
}
