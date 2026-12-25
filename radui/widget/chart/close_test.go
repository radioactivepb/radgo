package chart

import (
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/testfont/testtheme"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

// closeHost is a Host that can only be closed, so that Root.Close runs
// what waits for the window's close.
type closeHost struct{ fb *gfx.Surface }

func (h *closeHost) Size() (int, int)          { return 400, 300 }
func (h *closeHost) Scale() float64            { return 1 }
func (h *closeHost) FramePending() bool        { return false }
func (h *closeHost) Present() error            { return nil }
func (h *closeHost) SetCursor(window.Cursor)   {}
func (h *closeHost) Framebuffer() *gfx.Surface { return h.fb }
func (h *closeHost) Close()                    {}

// A series the app keeps must not keep the charts of closed windows.
func TestClosedWindowStopsWatchingSeries(t *testing.T) {
	th, err := testtheme.New(widget.Light)
	if err != nil {
		t.Fatal(err)
	}
	s := NewSeries("CPU", nil)
	for range 3 {
		h := &closeHost{fb: gfx.NewSurface(400, 300)}
		r := widget.NewRoot(h, th)
		spark := NewSparkline(s)
		r.SetContent(widget.Column(NewLineChart(s), spark))
		r.Layout()
		r.Paint(h.fb)
		if n := len(s.watchers); n != 2 {
			t.Fatalf("%d watchers while shown", n)
		}
		r.Close()
		// Nor does a change to a chart of the closed window.
		spark.SetSeries(s)
		if n := len(s.watchers); n != 0 {
			t.Errorf("after closing the window the series still has %d watchers", n)
		}
	}
}
