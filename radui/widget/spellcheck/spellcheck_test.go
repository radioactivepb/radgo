package spellcheck

import (
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/text/spell"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
)

const testAff = `SET UTF-8
LANG en_US
TRY esianrtolcdugmphbyfvkwzESIANRTOLCDUGMPHBYFVKWZ'
KEY qwertyuiop|asdfghjkl|zxcvbnm
WORDCHARS '

SFX S Y 1
SFX S 0 s .
`

const testDic = `8
the
cat
sat
on
mat
dog/S
house/S
hello
`

func testDict(t testing.TB) *spell.Dictionary {
	t.Helper()
	d, err := spell.Load([]byte(testAff), []byte(testDic))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func words(line string, st []widget.TextStyle) []string {
	var out []string
	for _, s := range st {
		out = append(out, line[s.Start:s.End])
	}
	return out
}

func TestStyleLine(t *testing.T) {
	c := New(testDict(t))
	line := "the catt sat on the mat with dogs"
	st := c.StyleLine(0, line)
	if got := strings.Join(words(line, st), ","); got != "catt,with" {
		t.Fatalf("marked %q, want catt,with", got)
	}
	for _, s := range st {
		if s.Wavy != gfx.RGB(224, 27, 36) || s.Color.A != 0 || s.Bold {
			t.Errorf("style %+v: want only the default red wavy line", s)
		}
	}
	c.Color = gfx.RGB(0, 0, 255)
	if st := c.StyleLine(0, line); st[0].Wavy != c.Color {
		t.Errorf("Color not used: %+v", st[0])
	}
	if st := c.StyleLine(0, "   "); st != nil {
		t.Errorf("blank line styled: %+v", st)
	}

	c.Ignore = func(i, start, end int) bool { return line[start:end] == "with" }
	if got := strings.Join(words(line, c.StyleLine(0, line)), ","); got != "catt" {
		t.Errorf("with Ignore: %q", got)
	}

	c.SetEnabled(false)
	if c.Enabled() || c.StyleLine(0, line) != nil {
		t.Error("disabled checker still marks")
	}
	c.SetEnabled(true)

	var nilDict Checker
	if nilDict.StyleLine(0, line) != nil {
		t.Error("checker without dictionary marks")
	}
}

func TestCache(t *testing.T) {
	c := New(testDict(t))
	c.StyleLine(0, "zzz")
	if _, ok := c.cur["zzz"]; !ok {
		t.Fatal("line not cached")
	}
	// Fill past the limit: the old generation moves to prev and is still
	// found (and promoted) there.
	for i := 0; i < cacheLines; i++ {
		c.cur[strings.Repeat("x", i+1)] = nil
	}
	c.StyleLine(0, "qqq")
	if _, ok := c.prev["zzz"]; !ok {
		t.Fatal("old generation dropped too early")
	}
	c.StyleLine(0, "zzz")
	if _, ok := c.cur["zzz"]; !ok {
		t.Error("line from prev not promoted")
	}
	c.Forget()
	if len(c.cur) != 0 || c.prev != nil {
		t.Error("Forget kept results")
	}
}

func TestWordAt(t *testing.T) {
	c := New(testDict(t))
	text := "the cat\nsat on teh mat\nhello"
	i := strings.Index(text, "teh")
	for _, at := range []int{i, i + 1, i + 3} {
		s, e, w, ok := c.WordAt(text, at)
		if !ok || s != i || e != i+3 || w != "teh" {
			t.Errorf("WordAt(%d) = %d %d %q %v", at, s, e, w, ok)
		}
	}
	if _, _, _, ok := c.WordAt(text, 1); ok {
		t.Error("WordAt found a misspelling in a correct word")
	}
	if _, _, _, ok := c.WordAt(text, len(text)+5); ok {
		t.Error("WordAt past the end")
	}
}

func TestMenu(t *testing.T) {
	d := testDict(t)
	c := New(d)
	a := widget.NewTextArea()
	a.SetStyler(c)
	a.SetText("the dgo sat")
	a.Select(5, 5)

	var added []string
	items := c.Menu(a, func(w string) { added = append(added, w) })
	if len(items) < 3 {
		t.Fatalf("menu has %d items", len(items))
	}
	if items[0].Label != "dog" {
		t.Errorf("first suggestion %q, want dog", items[0].Label)
	}
	items[0].Action()
	if a.Text() != "the dog sat" {
		t.Errorf("after suggestion: %q", a.Text())
	}
	if s, e := a.Selection(); s != 7 || e != 7 {
		t.Errorf("caret at %d,%d, want 7", s, e)
	}

	// Caret on a correct word: no items.
	if items := c.Menu(a, nil); items != nil {
		t.Errorf("menu on a correct word: %d items", len(items))
	}

	a.SetText("the zork sat")
	a.Select(6, 6)
	items = c.Menu(a, func(w string) { added = append(added, w) })
	var add *widget.MenuItem
	for _, it := range items {
		if strings.HasPrefix(it.Label, "Add") {
			add = it
		}
	}
	if add == nil {
		t.Fatal("no Add item")
	}
	add.Action()
	if len(added) != 1 || added[0] != "zork" {
		t.Errorf("onAdd got %q", added)
	}
	if !d.Check("zork") {
		t.Error("word not added to the dictionary")
	}
	if st := c.StyleLine(0, "the zork sat"); st != nil {
		t.Errorf("added word still marked: %+v", st)
	}

	c.SetEnabled(false)
	a.Select(1, 1)
	if c.Menu(a, nil) != nil {
		t.Error("disabled checker offers items")
	}
}

func TestCombined(t *testing.T) {
	c := New(testDict(t))
	bold := boldStyler{}
	s := widget.CombineStylers(bold, c)
	line := "the catt"
	st := s.StyleLine(0, line)
	var wavy, b bool
	for _, x := range st {
		if x.Wavy.A != 0 && line[x.Start:x.End] == "catt" {
			wavy = true
		}
		if x.Bold {
			b = true
		}
	}
	if !wavy || !b {
		t.Errorf("combined styles lost a layer: %+v", st)
	}
}

type boldStyler struct{}

func (boldStyler) TextChanged(int, int, string) {}
func (boldStyler) StyleLine(i int, line string) []widget.TextStyle {
	return []widget.TextStyle{{Start: 0, End: len(line), Bold: true}}
}

func TestURLs(t *testing.T) {
	c := New(testDict(t))
	line := "the cat see https://exmple.com/pth and www.foo.org or bob@exmple.net (http://zz.yy) qqq"
	if got := strings.Join(words(line, c.StyleLine(0, line)), ","); got != "see,and,or,qqq" {
		t.Errorf("marked %q", got)
	}
	c.CheckURLs = true
	c.Forget()
	if got := words(line, c.StyleLine(0, line)); len(got) < 10 {
		t.Errorf("CheckURLs marked only %q", got)
	}
}

// Each of these takes the menu.
var (
	_ Target = (*widget.TextArea)(nil)
	_ Target = (*widget.RichEditor)(nil)
	_ Target = (*widget.CodeEditor)(nil)
)

func TestMenuRichEditor(t *testing.T) {
	d := testDict(t)
	c := New(d)
	e := widget.NewRichEditor(nil)
	if err := e.SetMarkdown("the **dgo** sat `zork` with [zork](https://x.org)\n\n```\nzork\n```\n"); err != nil {
		t.Fatal(err)
	}
	e.SetStyler(c)
	at := func(s string, n int) int {
		i := -1
		for ; n > 0; n-- {
			i += 1 + strings.Index(e.Text()[i+1:], s)
		}
		return i
	}
	caret := func(i int) { e.Select(i, i) }
	caret(at("dgo", 1) + 1)
	items := c.MenuFor(e, nil)
	if len(items) == 0 || items[0].Label != "dog" || items[0].Disabled {
		t.Fatalf("menu %v", items)
	}
	items[0].Action()
	if got := e.Markdown(); !strings.HasPrefix(got, "the **dog** sat `zork` with [zork](https://x.org)\n") {
		t.Errorf("after the suggestion: %q", got)
	}
	if a, b := e.Selection(); a != 7 || b != 7 {
		t.Errorf("caret %d,%d, want 7", a, b)
	}
	e.Undo()
	if !strings.HasPrefix(e.Markdown(), "the **dgo** sat") {
		t.Errorf("undone: %q", e.Markdown())
	}
	// Code is not prose.
	for _, n := range []int{1, 3} {
		caret(at("zork", n) + 1)
		if m := c.MenuFor(e, nil); m != nil {
			t.Errorf("zork %d in code has a menu", n)
		}
	}
	caret(at("zork", 2) + 1)
	items = c.MenuFor(e, nil)
	if len(items) == 0 {
		t.Fatal("no menu in a link")
	}
	items[len(items)-2].Action()
	if !d.Check("zork") || c.MenuFor(e, nil) != nil {
		t.Error("word not added")
	}
	c.AddWordTo(nil, "blorp")
	c.AddWord(nil, "blorb")
	if !d.Check("blorp") || !d.Check("blorb") {
		t.Error("word not added without an editor")
	}
}

// In a read-only editor the suggestions are shown, not usable.
func TestMenuReadOnly(t *testing.T) {
	c := New(testDict(t))
	a := widget.NewTextArea()
	a.SetText("the dgo sat")
	a.Select(5, 5)
	a.SetReadOnly(true)
	items := c.Menu(a, nil)
	if len(items) == 0 || items[0].Label != "dog" || !items[0].Disabled {
		t.Errorf("read-only menu %v", items)
	}
	for _, it := range items {
		if strings.HasPrefix(it.Label, "Add") && it.Disabled {
			t.Error("adding a word is disabled")
		}
	}
}
