package chart

import (
	"os"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

// A chart that is not shown, and the tooltip it keeps, let go of the
// fonts of the theme they were last drawn with (widget's #352).
func TestHiddenLetsGoOfFonts352(t *testing.T) {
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
	line := NewLineChart(wave("CPU", 10, 0, 30), wave("Memory", 10, 20, 50))
	line.SetXAxis(Axis{Title: "Time"})
	line.SetYAxis(Axis{Title: "Load"})
	bars, donut := weekBars(), budget()
	charts := widget.Column(line, bars, donut, NewGauge(0, 10, 5))
	tabs := widget.NewTabs().AddTab("Charts", charts).AddTab("Empty", widget.NewSpacer())
	h := widgettest.New(t, tabs, &widgettest.Options{Width: 700, Height: 1200})
	h.Root().SetTheme(theme(widget.Light))
	h.Frame()
	// Each chart keeps the content of its tooltip after it closed.
	for _, c := range []struct {
		w   widget.Widget
		tip *tipContent
	}{{line, &line.tip}, {bars, &bars.tip}, {donut, &donut.tip}} {
		h.Root().SetFocus(c.w)
		h.Press(window.KeyRight, 0)
		h.Frame()
		if len(c.tip.lays) == 0 {
			t.Fatalf("%T: no tooltip was laid out", c.w)
		}
	}
	tabs.Select(1)
	h.Frame()
	h.Root().SetTheme(theme(widget.Dark))
	h.Frame()

	for end := time.Now().Add(5 * time.Second); alive.Load() > 3 && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		runtime.GC()
	}
	if n := alive.Load(); n > 3 {
		t.Errorf("%d fonts are still in memory, want the 3 of the theme shown", n)
	}
	// Shown again, they are laid out anew.
	tabs.Select(0)
	h.Frame()
	if len(line.fr.legend) == 0 || len(line.fr.side.labels) == 0 || len(donut.legend) == 0 {
		t.Error("labels not laid out again")
	}
	runtime.KeepAlive(charts)
}

// A click or a hover that comes between a theme change and the next
// paint still finds the legend, whose texts were let go of (#352).
func TestDonutLegendHitAfterSetTheme352(t *testing.T) {
	d := budget()
	h := widgettest.New(t, d, &widgettest.Options{Width: 400, Height: 200})
	h.Frame()
	if len(d.legend) == 0 {
		t.Fatal("no legend")
	}
	at := gfx.Point{X: d.legend[1].x + 2, Y: d.legend[1].y + 2}
	if i := d.sliceAt(at); i != 1 {
		t.Fatalf("slice %d at the legend's second line, want 1", i)
	}
	h.Root().SetTheme(h.Root().Theme().WithScheme(widget.Dark))
	if i := d.sliceAt(at); i != 1 {
		t.Errorf("after SetTheme: slice %d at the legend's second line, want 1", i)
	}
}
