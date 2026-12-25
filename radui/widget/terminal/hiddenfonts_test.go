package terminal

import (
	"os"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
)

// A terminal taken out of its window lets go of the fonts of the theme
// it was drawn with, and draws again when it is put back (widget's #352).
func TestRemovedLetsGoOfFonts352(t *testing.T) {
	var alive atomic.Int32
	theme := func(s widget.Scheme) *widget.Theme {
		font := func(name string) []*text.Font {
			b, err := os.ReadFile("../../internal/testfont/testdata/" + name)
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
		return widget.NewThemeFonts(s, font("inter-regular.otf"), font("inter-bold.otf"), font("dejavu-sans-mono.ttf"))
	}
	out := NewOutput(nil)
	out.Write([]byte("some output\n"))
	col := widget.Column(out)
	h := widgettest.New(t, col, &widgettest.Options{Width: 300, Height: 200})
	h.Root().SetTheme(theme(widget.Light))
	h.Frame()
	if len(out.c.runs) == 0 {
		t.Fatal("no text was drawn")
	}
	cols, rows := out.c.cols, out.c.rows
	col.SetChildren()
	h.Frame()
	h.Root().SetTheme(theme(widget.Dark))
	h.Frame()
	for end := time.Now().Add(5 * time.Second); alive.Load() > 3 && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		runtime.GC()
	}
	if n := alive.Load(); n > 3 {
		t.Errorf("%d fonts are still in memory, want the 3 of the theme shown", n)
	}
	out.Write([]byte("more output\n")) // while it is out
	col.SetChildren(out)
	h.Frame()
	if len(out.c.runs) == 0 || out.c.cols != cols || out.c.rows != rows {
		t.Errorf("put back: %d texts drawn at %dx%d, want some at %dx%d", len(out.c.runs), out.c.cols, out.c.rows, cols, rows)
	}
}
