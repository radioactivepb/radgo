package widget

import (
	"os"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/text"
)

// The fonts of a theme that a Root no longer shows are let go of, though
// glyphs drawn with them are still cached: each font holds its whole
// file, some 33 MB a theme on a desktop (#329).
func TestSetThemeLetsGoOfFonts329(t *testing.T) {
	var alive atomic.Int32
	newTheme := func(s Scheme) *Theme {
		font := func(name string) []*text.Font {
			b, err := os.ReadFile("../internal/testfont/testdata/" + name)
			if err != nil {
				t.Fatal(err)
			}
			f, err := text.Parse(b)
			if err != nil {
				t.Fatal(err)
			}
			alive.Add(1)
			runtime.AddCleanup(f, func(int) { alive.Add(-1) }, 0)
			return []*text.Font{f}
		}
		return NewThemeFonts(s, font("inter-regular.otf"), font("inter-bold.otf"), font("dejavu-sans-mono.ttf"))
	}
	label := func(i int) string { return "row" }
	area, code, rich := NewTextArea(), NewCodeEditor(), NewRichText(Span{Text: "Rich text"})
	area.SetText("some text")
	code.SetText("x := 1\n")
	h := newTestHost(600, 900)
	r := NewRoot(h, newTheme(Light))
	r.SetContent(Column(NewHeading("Themes"), NewButton("A button", nil), NewParagraph("Some text"),
		NewTextField("field"), area, code, rich, NewList(3, label),
		NewTable([]TableColumn{{Title: "A"}}, 3, func(row, col int) string { return "cell" }),
		NewCheckbox("check", nil), NewTabs()))
	r.SetFocus(area)
	for k := range 6 {
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
		r.SetTheme(newTheme([]Scheme{Dark, Light}[k%2]))
	}
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	const want = 3 // the fonts of the theme shown
	for end := time.Now().Add(5 * time.Second); alive.Load() > want && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		runtime.GC()
	}
	if n := alive.Load(); n > want {
		t.Errorf("%d fonts of 7 themes are still in memory, want %d", n, want)
	}
	runtime.KeepAlive(r)
}
