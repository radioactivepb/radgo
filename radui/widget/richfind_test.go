package widget

import (
	"math/rand/v2"
	"regexp"
	"strings"
	"testing"
	"unicode"

	"git.radon.win/radon/radgo/radui/window"
)

// richReload checks e's model and that what it writes as Markdown reads
// back as the same text and Markdown.
func richReload(t testing.TB, e *RichEditor) {
	t.Helper()
	richCheck(t, e)
	md := e.Markdown()
	f := NewRichEditor(nil)
	if err := f.SetMarkdown(md); err != nil {
		t.Fatal(err)
	}
	richCheck(t, f)
	source := false
	for _, p := range e.doc.paras {
		source = source || p.Source
	}
	// The lines of a kept table that an edit broke are read back as one
	// paragraph.
	if got := f.Markdown(); got != md && (!source || richLetters(got) != richLetters(md)) {
		t.Errorf("Markdown %q written again as %q", md, got)
	}
	// Empty paragraphs and spaces at line ends have no Markdown form.
	words := func(s string) string {
		s = strings.NewReplacer("\u2028", " ", "\uFFFC", " ").Replace(s)
		return strings.Join(strings.Fields(s), " ")
	}
	if f.Markdown() == "" && words(e.Text()) != "" {
		t.Errorf("text %q written as nothing", e.Text())
	}
	if source {
		return // written in the writer's own form
	}
	if a, b := words(e.Text()), words(f.Text()); a != b {
		t.Errorf("text %q read back as %q (Markdown %q)", a, b, md)
	}
}

// richLetters returns s's letters and digits.
func richLetters(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return r
		}
		return -1
	}, s)
}

func richFindBar(t *testing.T, src string) (*FindBar, *RichEditor, *Root) {
	t.Helper()
	e := NewRichEditor(nil)
	f := NewFindBar(e, nil)
	r, _ := newTestRoot(t, 700, 400, f)
	if err := e.SetMarkdown(src); err != nil {
		t.Fatal(err)
	}
	e.Focus()
	r.Layout()
	r.Frame()
	return f, e, r
}

func TestFindBarRichEditor(t *testing.T) {
	f, e, r := richFindBar(t, "# A cat\n\nsome **cat** here  \ncat ![cat](p.png)cat\n\n```\ncat\n```\n")
	press(r, window.KeyF, window.ModPrimary)
	if !f.IsOpen() || r.Focus() != f.query {
		t.Fatalf("Primary+F: open %v, focus %T", f.IsOpen(), r.Focus())
	}
	typeText(r, "cat")
	text := e.Text()
	var want []int
	for i := 0; ; {
		k := strings.Index(text[i:], "cat")
		if k < 0 {
			break
		}
		want = append(want, i+k)
		i += k + 3
	}
	if _, n := f.Matches(); n != 5 || len(want) != 5 {
		t.Fatalf("%d matches, want 5 (%v)", n, want)
	}
	for k := 0; k < 6; k++ {
		a, b := e.Selection()
		wantSel(t, a, b, want[k%5], want[k%5]+3)
		if cur, _ := f.Matches(); cur != k%5+1 {
			t.Errorf("step %d: match %d", k, cur)
		}
		press(r, window.KeyEnter, 0)
	}
	press(r, window.KeyEnter, window.ModShift)
	if cur, _ := f.Matches(); cur != 1 {
		t.Errorf("Shift+Enter: match %d, want 1", cur)
	}
	r.Frame()
	// Every match has a background, and bold ones stay bold.
	th := e.Theme()
	marked := 0
	for i, box := range e.area.ed.layout(e.area.textWidth()).paras {
		for _, sp := range box.rich.Spans {
			if bg := sp.Style.Background; bg == matchBackground(th) || bg == currentMatchBackground(th) {
				marked++
				if sp.Text != "cat" {
					t.Errorf("paragraph %d: %q marked", i, sp.Text)
				}
				if i == 1 && strings.HasPrefix(e.Text()[box.start:], "some cat") && marked == 2 && sp.Style.Face != th.Face(Bold, 0) {
					t.Error("the bold match lost its face")
				}
			}
		}
	}
	if marked != 5 {
		t.Errorf("%d spans marked, want 5", marked)
	}
	// Escape gives the keyboard back and takes the marks off.
	press(r, window.KeyEscape, 0)
	if f.IsOpen() || !e.area.Focused() || e.area.ed.findMarks != nil {
		t.Errorf("Escape: open %v, focus %T", f.IsOpen(), r.Focus())
	}
	richCheck(t, e)
	// A match does not span a hard line break or a picture.
	f.SetOptions(FindOptions{Regexp: true})
	f.Open()
	f.SetQuery(`here.cat|cat.cat`)
	if _, n := f.Matches(); n != 0 {
		t.Errorf("%d matches across a line break or picture", n)
	}
	// A selection holding a picture is not taken as the query.
	i := strings.Index(e.Text(), "\uFFFC")
	e.Select(i-1, i+3)
	f.Open()
	if f.Query() != `here.cat|cat.cat` {
		t.Errorf("query %q", f.Query())
	}
}

func TestFindBarRichReplaceFormats(t *testing.T) {
	for _, c := range []struct {
		src, query, with, want string
		re                     bool
	}{
		{src: "a **cat** b", query: "cat", with: "dog", want: "a **dog** b\n"},
		{src: "a **cat** b", query: "cat", with: "cats", want: "a **cats** b\n"},
		{src: "a **cat** b", query: "cat", with: "", want: "a  b\n"},
		{src: "[cat](/u) b", query: "cat", with: "cats and", want: "[cats and](/u) b\n"},
		{src: "[cat](/u \"tip\") b", query: "cat", with: "x", want: "[x](/u \"tip\") b\n"},
		{src: "`cat` ~~cat~~ *cat*", query: "cat", with: "dog", want: "`dog` ~~dog~~ *dog*\n"},
		{src: "**cat** dog", query: "cat dog", with: "car dig", want: "**car dig**\n"},
		{src: "foo**bar**", query: "foobar", with: "foobaz", want: "foo**baz**\n"},
		{src: "foo**bar**", query: "foobar", with: "foobar!", want: "foo**bar!**\n"},
		{src: "# cat\n\n- cat\n- [x] cat\n\n> cat\n\n```go\ncat\n\tcat\n```\n", query: "cat", with: "a dog",
			want: "# a dog\n\n- a dog\n- [x] a dog\n\n> a dog\n\n```go\na dog\n\ta dog\n```\n"},
		{src: "| cat | b |\n| --- | --- |\n| cat | 2 |\n", query: "cat", with: "dog", want: "| dog | b |\n| --- | --- |\n| dog | 2 |\n"},
		{src: "a ![cat](p.png) cat", query: "cat", with: "dog", want: "a ![cat](p.png) dog\n"},
		{src: "a ![p](p.png) b", query: ".+", with: "[$0]", re: true, want: "\\[a \\]![p](p.png)\\[ b\\]\n"},
		{src: "**one** *two*", query: `(\w+) (\w+)`, with: "$0, $2", re: true, want: "**one** *two, two*\n"},
		{src: "cat", query: "cat", with: "*dog* # <b>", want: "\\*dog\\* # \\<b>\n"},
		{src: "<kbd>cat</kbd> cat", query: "cat", with: "dog", want: "<kbd>dog</kbd> dog\n"},
		{src: "aa **aa**", query: "a", with: "bc", want: "bcbc **bcbc**\n"},
		// What a group keeps keeps its formats, links and tags.
		{src: "a **b** c", query: ".+", with: "[$0]", re: true, want: "\\[a **b** c\\]\n"},
		{src: "a <b>x</b> c", query: ".+", with: "($0)", re: true, want: "(a <b>x</b> c)\n"},
		{src: "see[^1] y\n\n[^1]: n", query: "see.*", with: "($0)", re: true, want: "(see[^1] y)\n\n[^1]: n\n"},
		{src: "**one** [two](/u)", query: `(\w+) (?P<x>\w+)`, with: "${x}, $1!", re: true, want: "[two](/u), **one**!\n"},
		// A tag stays a tag while it is one.
		{src: `<span class="cat">cat</span> z`, query: "cat", with: "dog", want: `<span class="dog">dog</span> z` + "\n"},
		{src: "x<br>y", query: "br", with: "hr", want: "x\\<hr>y\n"},
		{src: "<span>x</span> **b**", query: "span", with: "div", want: "\\<div>x\\</div> **b**\n"},
		{src: `<a>x</a> <ab>`, query: "a", with: "ab", want: "\\<ab>x\\</ab> \\<abb>\n"},
		{src: "x<br>y", query: "br", with: "a b=", want: "x\\<a b=>y\n"},
		{src: `**<span class="cat">x</span>**`, query: "cat", with: `d"og`, want: "**\\<span class=\"d\"og\">x</span>**\n"},
		// Cells past a table's columns stay in its last one.
		{src: "| cat | b |\n| --- | --- |\n| cat | 2 |\n", query: "2", with: "a|b|c", want: "| cat | b |\n| --- | --- |\n| cat | a\\|b\\|c |\n"},
		// A link that shows its address follows it; another does not.
		{src: "see https://cat.com now", query: "cat", with: "dog", want: "see <https://dog.com> now\n"},
		{src: "<me@cat.com>", query: "cat.com", with: "dog.org", want: "<me@dog.org>\n"},
		{src: "<https://cat.com>", query: "cat.com", with: "cat.com/x", want: "<https://cat.com/x>\n"},
		{src: "<https://cat.com>", query: "https://cat.com", with: "my cat", want: "[my cat](https://cat.com)\n"},
		{src: "<https://cat.com>", query: ".+", with: "$0!", re: true, want: "<https://cat.com>!\n"},
		{src: "[cat](/u)", query: "(c)(at)", with: "[$1-$2]", re: true, want: "\\[[c-at](/u)\\]\n"},
		{src: "<me@cat.com>", query: "me", with: "some", want: "<some@cat.com>\n"},
		{src: "<me@me.com> <https://a.me>", query: "me", with: "some", want: "<some@some.com> <https://a.some>\n"},
		{src: "<https://cat.com>", query: "cat", with: "${0}s", re: true, want: "<https://cats.com>\n"},
		{src: "<https://ab.com>", query: `(a)(b)\.`, with: "$2$1.", re: true, want: "<https://ba.com>\n"},
		{src: "cat <https://cat.com><https://b.cat> cat", query: "cat", with: "x", want: "x <https://x.com><https://b.x> x\n"},
		{src: "[my cat dog](/u)", query: "cat", with: "($0)", re: true, want: "[my (cat) dog](/u)\n"},
		{src: "<b>x</b> foo", query: `(.+) (\w+)`, with: "$2 $1", re: true, want: "foo <b>x</b>\n"},
		{src: "see[^1] foo\n\n[^1]: n\n", query: `(\S+) (foo)`, with: "$2 $1", re: true, want: "foo see[^1]\n\n[^1]: n\n"},
		{src: "[cat](https://cat.com)", query: "cat", with: "dog", want: "[dog](https://cat.com)\n"},
	} {
		for _, all := range []bool{true, false} {
			f, e, r := richFindBar(t, c.src)
			before, text := e.Markdown(), e.Text()
			f.SetOptions(FindOptions{Regexp: c.re})
			f.OpenReplace()
			f.SetQuery(c.query)
			f.SetReplacement(c.with)
			_, n := f.Matches()
			if all {
				if got := f.ReplaceAll(); got != n || n == 0 {
					t.Errorf("%q: replaced %d of %d", c.src, got, n)
				}
			} else {
				e.Select(0, 0)
				f.Next()
				for range n {
					f.Replace()
				}
			}
			r.Frame()
			richReload(t, e)
			if got := e.Markdown(); got != c.want {
				t.Errorf("%q, %q to %q (all %v): %q, want %q", c.src, c.query, c.with, all, got, c.want)
			}
			steps := n
			if all {
				steps = 1
			}
			after := e.Markdown()
			for range steps {
				e.Undo()
				richCheck(t, e)
			}
			if e.Text() != text || e.Markdown() != before || e.CanUndo() {
				t.Errorf("%q (all %v): after %d undos %q, more %v", c.src, all, steps, e.Markdown(), e.CanUndo())
			}
			for range steps {
				e.Redo()
			}
			if e.Markdown() != after {
				t.Errorf("%q: redo %q, want %q", c.src, e.Markdown(), after)
			}
			richCheck(t, e)
		}
	}
}

func TestFindBarRichReplaceLimits(t *testing.T) {
	f, e, r := richFindBar(t, "**cat** cat")
	changes := 0
	e.OnChange = func() { changes++ }
	f.OpenReplace()
	f.SetQuery("cat")
	f.SetReplacement("cats")
	e.SetMaxLength(8)
	e.Select(0, 3)
	before := e.Markdown()
	if n := f.ReplaceAll(); n != 0 || e.Markdown() != before || changes != 0 || e.CanUndo() {
		t.Errorf("Replace All over the limit: %d, %q, %d changes", n, e.Markdown(), changes)
	}
	e.Select(0, 3)
	f.Replace()
	if e.Markdown() != "**cats** cat\n" || changes != 1 {
		t.Errorf("Replace to the limit: %q, %d changes", e.Markdown(), changes)
	}
	f.Replace() // the second, one past the limit
	if a, b := e.Selection(); e.Markdown() != "**cats** cat\n" || a != 5 || b != 8 {
		t.Errorf("Replace past the limit: %q, selection %d,%d", e.Markdown(), a, b)
	}
	richCheck(t, e)
	e.SetMaxLength(0)
	e.SetReadOnly(true)
	f.Close()
	f.OpenReplace()
	if !f.replRow.Hidden() || !f.expand.Hidden() {
		t.Error("a read-only editor has a replacement field")
	}
	f.Replace()
	if n := f.ReplaceAll(); n != 0 || e.Markdown() != "**cats** cat\n" {
		t.Errorf("read-only: replaced %d, %q", n, e.Markdown())
	}
	f.Next()
	if a, b := e.Selection(); b-a != 3 {
		t.Errorf("read-only: Next selected %d,%d", a, b)
	}
	r.Frame()
}

// The caret and a selection elsewhere stay on their text.
func TestRichReplaceKeepsSelection(t *testing.T) {
	_, e, _ := richFindBar(t, "a cat, **b** cat")
	i := strings.Index(e.Text(), "b")
	e.Select(i, i+1)
	if !e.replaceMany([]richEdit{{a: 2, b: 5, s: "horse"}}, nil) {
		t.Fatal("refused")
	}
	if a, b := e.Selection(); e.Text()[a:b] != "b" {
		t.Errorf("selection %q", e.Text()[a:b])
	}
	richReload(t, e)
}

// Kept source replaced by nothing is a plain paragraph again, and a
// footnote reference's label keeps its place.
func TestRichReplaceSource(t *testing.T) {
	f, e, _ := richFindBar(t, "a [^one] b\n\n[^one]: note\n\n***\n")
	f.OpenReplace()
	f.SetQuery("one")
	f.SetReplacement("two")
	if n := f.ReplaceAll(); n != 2 || e.Markdown() != "a [^two] b\n\n___\n\n[^two]: note\n" {
		t.Errorf("%d replaced: %q", n, e.Markdown())
	}
	richCheck(t, e)
	f.SetQuery("***")
	f.SetReplacement("")
	f.ReplaceAll()
	richCheck(t, e)
	for i, p := range e.doc.paras {
		a, b := e.bounds(i)
		if p.Source && a == b {
			t.Errorf("paragraph %d is empty source", i)
		}
	}
}

// Next goes past a match that ends inside a grapheme cluster, and
// replacing all replaces it.
func TestFindInsideCluster(t *testing.T) {
	f, e, _ := richFindBar(t, "xe\u0301 e")
	f.OpenReplace()
	f.SetQuery("e")
	f.Next()
	f.Next()
	f.Next()
	if a, b := e.Selection(); b == a {
		t.Errorf("selection %d,%d", a, b)
	}
	f.SetReplacement("a")
	if n := f.ReplaceAll(); n != 2 || e.Text() != "xa\u0301 a" {
		t.Errorf("%d: %+q", n, e.Text())
	}
	richReload(t, e)
	// Replace replaces it too.
	e.SetMarkdown("xe\u0301 b")
	f.SetQuery("e")
	e.Select(0, 0)
	f.Next()
	if cur, n := f.Matches(); cur != 1 || n != 1 {
		t.Errorf("match %d of %d", cur, n)
	}
	if f.Replace(); e.Text() != "xa\u0301 b" {
		t.Errorf("Replace: %+q", e.Text())
	}
	a := NewTextArea()
	a.SetText("xe\u0301 e")
	g := NewFindBar(a, nil)
	newTestRoot(t, 300, 200, g)
	g.Open()
	g.SetQuery("e")
	g.Next()
	if x, y := a.Selection(); x != 5 || y != 6 {
		t.Errorf("TextArea: Next stays at %d,%d", x, y)
	}
	for _, c := range [][4]string{{"xe\u0301 b", "e", "a", "xa\u0301 b"}, {"xe\u0301 b", "\u0301", "", "xe b"}} {
		for _, all := range []bool{true, false} {
			a.SetText(c[0])
			g.SetQuery("")
			g.SetQuery(c[1])
			g.SetReplacement(c[2])
			if all {
				g.ReplaceAll()
			} else {
				g.Replace()
			}
			if a.Text() != c[3] {
				t.Errorf("TextArea, all %v: %+q, want %+q", all, a.Text(), c[3])
			}
		}
	}
	// A match shown in another text is forgotten.
	a.SetText("xe\u0301 b")
	g.SetQuery("e")
	g.Next()
	g.Close()
	a.SetText("xabc b")
	a.Select(1, 4)
	if g.Open(); g.Query() != "abc" {
		t.Errorf("query %q, want the selection", g.Query())
	}
}

// TestRichReplaceRandom compares replaceMany with the text it should
// give, and checks the model after each.
func TestRichReplaceRandom(t *testing.T) {
	rng := rand.New(rand.NewPCG(93, 1))
	src := "**ab** a_b_ [cab](/u) `ba` ![p](q)a  \nb\n\n- a\n- [x] **b**\n\n> ba\n\n```\nab\nba\n```\n\n<i>a</i> [^a]\n\n[^a]: b\n"
	pats := []string{"(a)(b?)", "(.)(.)", "a", "b", "ab|ba", "[ab]+", "i", ".", `\^a`, ".+", " "}
	reps := []string{"$2$1", "[$1]", "", "a", "xy", "$0$0", "e\u0301", "b$0", "日本", "\uFFFC", " "}
	for range 60 {
		e, r := richEditorRoot(t, src)
		f := &richFind{areaFind: areaFind{a: e.area}, e: e}
		for range 6 {
			re := regexp.MustCompile(pats[rng.IntN(len(pats))])
			rep := reps[rng.IntN(len(reps))]
			var want strings.Builder
			pos := 0
			text := e.Text()
			f.lines(0, func(ls int, line []byte) bool {
				want.WriteString(text[pos:ls])
				want.WriteString(strings.ReplaceAll(re.ReplaceAllString(string(line), rep), "\uFFFC", ""))
				pos = ls + len(line)
				return true
			})
			want.WriteString(text[pos:])
			paras := len(e.doc.paras)
			before := e.Markdown()
			n := f.replaceAll(re, rep)
			if e.Text() != want.String() || len(e.doc.paras) != paras {
				t.Fatalf("%v to %q in %q: %q, want %q", re, rep, text, e.Text(), want.String())
			}
			richCheck(t, e)
			if after := e.Markdown(); n > 0 && e.Text() != text {
				e.Undo()
				richCheck(t, e)
				if e.Markdown() != before {
					t.Fatalf("undo: %q, want %q", e.Markdown(), before)
				}
				e.Redo()
				if e.Markdown() != after {
					t.Fatalf("redo: %q, want %q", e.Markdown(), after)
				}
			}
			r.Frame()
		}
	}
}

func BenchmarkRichReplaceAll(b *testing.B) {
	src := strings.Repeat("a **cat** and <https://cat.com>\n\n", 5000)
	for range b.N {
		e := NewRichEditor(nil)
		e.SetMarkdown(src)
		f := &richFind{areaFind: areaFind{a: e.area}, e: e}
		if n := f.replaceAll(regexp.MustCompile("cat"), "dog"); n != 10000 {
			b.Fatal(n)
		}
	}
}

func TestRichTemplateParts(t *testing.T) {
	re := regexp.MustCompile(`(?P<a>x)|(?P<b>y)(?P<a>z)?(w)?`)
	rng := rand.New(rand.NewPCG(93, 2))
	pieces := []string{"$", "$$", "{", "}", "a", "b", "0", "1", "2", "01", "9", "999999999999", "é", " ", "-", "_", "${a}", "$1", "${4}"}
	for range 20000 {
		tmpl := ""
		for range rng.IntN(6) {
			tmpl += pieces[rng.IntN(len(pieces))]
		}
		for _, src := range []string{"x", "yzw", "y"} {
			m := re.FindStringSubmatchIndex(src)
			got := ""
			for _, p := range templateParts(re, tmpl) {
				got += p.text
				for _, g := range p.groups {
					if m[2*g] >= 0 {
						got += src[m[2*g]:m[2*g+1]]
						break
					}
				}
			}
			if want := string(re.ExpandString(nil, tmpl, src, m)); got != want {
				t.Fatalf("%q on %q: %q, want %q", tmpl, src, got, want)
			}
		}
	}
}

// Replace All leaves the caret and a selection between matches on their
// text, and the format actions in step with it.
func TestReplaceAllKeepsSelection(t *testing.T) {
	f, e, _ := richFindBar(t, "plain **cat** two **cat**")
	bold := e.FormatActions()[0]
	i := strings.Index(e.Text(), "two")
	e.Select(i, i+3)
	f.SetQuery("cat")
	f.SetReplacement("elephant")
	f.ReplaceAll()
	if a, b := e.Selection(); e.Text()[a:b] != "two" || bold.Checked() {
		t.Errorf("selected %q, bold %v", e.Text()[a:b], bold.Checked())
	}
	e.Undo()
	e.Redo()
	if a, b := e.Selection(); e.Text()[a:b] != "two" {
		t.Errorf("after redo %q", e.Text()[a:b])
	}
	a := NewTextArea()
	a.SetText("cat one two cat")
	g := NewFindBar(a, nil)
	newTestRoot(t, 300, 200, g)
	a.Select(8, 11)
	g.SetQuery("cat")
	g.SetReplacement("elephant")
	g.ReplaceAll()
	if x, y := a.Selection(); a.Text()[x:y] != "two" {
		t.Errorf("TextArea: selected %q", a.Text()[x:y])
	}
}

// A "|" typed in a kept table stays in the output.
func TestRichTableTypedBar(t *testing.T) {
	for _, src := range []string{"| a | b |\n| --- | --- |\n| c | d |\n", "a | b\n--- | ---\nc | d\n"} {
		e, r := richEditorRoot(t, src)
		i := strings.Index(e.Text(), "d")
		e.Select(i+1, i+1)
		typeText(r, "|x")
		richReload(t, e)
		if got := e.Markdown(); got != "| a | b |\n| --- | --- |\n| c | d\\|x |\n" {
			t.Errorf("%q: %q", src, got)
		}
	}
}

// Whole word finds words that begin or end with any script's letters,
// and replaces them.
func TestFindBarWholeWordAnyScript(t *testing.T) {
	for _, q := range []string{"été", "привет", "café", "שלום", "Über"} {
		f, e, _ := richFindBar(t, "a "+q+" b "+q+"x")
		f.SetOptions(FindOptions{WholeWord: true})
		f.Open()
		f.SetQuery(q)
		if _, n := f.Matches(); n != 1 {
			t.Errorf("whole word %q: %d matches, want 1", q, n)
		}
		st := &MatchStyler{Pattern: f.Pattern()}
		if got := st.StyleLine(0, e.Text()); len(got) != 1 {
			t.Errorf("MatchStyler %q: %v", q, got)
		}
		f.repl.SetText("z")
		f.ReplaceAll()
		if want := "a z b " + q + "x"; e.Text() != want {
			t.Errorf("Replace All %q: %q, want %q", q, e.Text(), want)
		}
	}
	c := NewCodeEditor()
	c.SetText("é éé é")
	re, err := findPattern("é", FindOptions{WholeWord: true})
	if err != nil {
		t.Fatal(err)
	}
	if n := c.ReplaceAll(re, "e"); n != 2 || c.Text() != "e éé e" {
		t.Errorf("CodeEditor.ReplaceAll: %d, %q", n, c.Text())
	}
}

// Whole word does not make an invalid query a valid one.
func TestFindWholeWordInvalid(t *testing.T) {
	for _, q := range []string{"a)|(b", "a(", "[z"} {
		for _, whole := range []bool{false, true} {
			if re, err := findPattern(q, FindOptions{Regexp: true, WholeWord: whole}); err == nil {
				t.Errorf("%q, whole word %v: pattern %v", q, whole, re)
			}
		}
	}
}
