//go:build linux && (amd64 || arm64)

package main

import (
	"fmt"
	"image"
	"math"
	"os"
	"slices"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/paint"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/vulkan"
	"git.radon.win/radon/radgo/radui/internal/testfont/testtheme"
	"git.radon.win/radon/radgo/radui/internal/testutil"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/chart"
	"git.radon.win/radon/radgo/radui/window"
)

func TestMain(m *testing.M) { testutil.IsolatedMain(m) }

// The size of the frames that the benchmarks draw: a 4K screen.
const speedW, speedH = 3840, 2160

// openCard opens the card whose name RADUI_GPU_TEST is a part of, or the
// best one if that is empty or "need".
func openCard(tb testing.TB) *vulkan.Device {
	o := vulkan.Options{Software: true, Name: os.Getenv("RADUI_GPU_TEST")}
	if o.Name == "need" {
		o.Name = ""
	}
	d, err := vulkan.Open(o)
	if err != nil {
		tb.Skip(err)
	}
	return d
}

// speedHost is a host without a window. Its scale is 2, as on many 4K
// screens.
type speedHost struct {
	fb       *gfx.Surface
	presents int
}

func (h *speedHost) Size() (int, int)                { return speedW / 2, speedH / 2 }
func (h *speedHost) Scale() float64                  { return 2 }
func (h *speedHost) FramePending() bool              { return false }
func (h *speedHost) SetCursor(window.Cursor)         {}
func (h *speedHost) Framebuffer() *gfx.Surface       { h.fb.ResetState(); return h.fb }
func (h *speedHost) FramebufferAge() int             { return min(h.presents, 1) }
func (h *speedHost) Present() error                  { h.presents++; return nil }
func (h *speedHost) PresentDamage(...gfx.Rect) error { return h.Present() }

// speedCard is a speedHost whose frames a graphics card draws.
type speedCard struct {
	speedHost
	c    *paint.Canvas
	last device.Ticket
}

type speedCanvas struct {
	*paint.Canvas
	kept bool
}

func (c speedCanvas) Kept() bool    { return c.kept }
func (c speedCanvas) LCDText() bool { return false }

func (h *speedCard) BeginFrame() window.FrameCanvas {
	if err := h.c.Begin(); err != nil {
		panic(err)
	}
	h.c.Scale(2, 2)
	return speedCanvas{h.c, h.presents > 0}
}

func (h *speedCard) Present() (err error) {
	h.presents++
	h.last, err = h.c.End(nil)
	return err
}
func (h *speedCard) PresentDamage(...gfx.Rect) error { return h.Present() }

// speedCase is something that moves: step makes the change of the next
// frame.
type speedCase struct {
	name  string
	build func(r *widget.Root) (content widget.Widget, step func(at time.Duration))
}

var speedCases = []speedCase{
	{"picture", stageCase(scaled)},
	{"gradient", stageCase(gradient)},
	{"fading", stageCase(fading)},
	{"shadows", stageCase(shadows)},
	{"backdrop", stageCase(backdrop)},
	{"text", stageCase(words)},
	{"list", func(r *widget.Root) (widget.Widget, func(time.Duration)) {
		l := widget.NewList(5000, func(i int) string { return fmt.Sprintf("Row %d of the list", i+1) })
		return l, func(at time.Duration) {
			r.Handle(window.ScrollEvent{X: 200, Y: 200, DY: math.Copysign(2.3, math.Sin(at.Seconds()*math.Pi)), Precise: true})
		}
	}},
	{"dialog", func(r *widget.Root) (widget.Widget, func(time.Duration)) {
		s := &stage{kind: gradient}
		open := false
		return s, func(at time.Duration) {
			if !open {
				open = true
				r.Alert("A dialog", "It has a soft shadow, and the window behind it is dimmed.", nil)
			}
			s.at = at
			s.Invalidate()
		}
	}},
	{"blurred", func(r *widget.Root) (widget.Widget, func(time.Duration)) {
		th := *r.Theme()
		th.ScrimBlur = 8
		r.SetTheme(&th)
		s := &stage{kind: gradient}
		open := false
		return s, func(at time.Duration) {
			if !open {
				open = true
				r.Alert("A dialog", "The window behind it is blurred.", nil)
			}
			s.at = at
			s.Invalidate()
		}
	}},
	{"charts", func(r *widget.Root) (widget.Widget, func(time.Duration)) {
		a, b := chart.NewSeries("A", &chart.SeriesOptions{Capacity: 300}), chart.NewSeries("B", &chart.SeriesOptions{Capacity: 300})
		add := func(at time.Duration) {
			x := at.Seconds()
			a.Append(x, 50+30*math.Sin(x*3)+5*math.Sin(x*31))
			b.Append(x, 40+20*math.Cos(x*2)+5*math.Cos(x*23))
		}
		for i := range 300 {
			add(time.Duration(i-300) * 7 * time.Millisecond)
		}
		line := chart.NewLineChart(a, b)
		line.SetArea(true)
		gauge := chart.NewGauge(0, 100, 30)
		bars := chart.NewBarChart([]string{"Mo", "Tu", "We", "Th", "Fr"}, chart.BarSeries{Name: "Builds", Values: []float64{12, 19, 14, 22, 17}})
		donut := chart.NewDonut(chart.Slice{Label: "Rent", Value: 1200}, chart.Slice{Label: "Food", Value: 450}, chart.Slice{Label: "Travel", Value: 300})
		all := widget.Column(widget.Grow(line, 2), widget.Grow(widget.Row(widget.Grow(bars, 1), widget.Grow(gauge, 1), widget.Grow(donut, 1)), 1)).WithAlign(widget.AlignStretch)
		return all, func(at time.Duration) {
			add(at)
			gauge.SetValue(50 + 50*math.Sin(at.Seconds()))
			r.Invalidate()
		}
	}},
}

func stageCase(kind int) func(*widget.Root) (widget.Widget, func(time.Duration)) {
	return func(*widget.Root) (widget.Widget, func(time.Duration)) {
		s := &stage{kind: kind}
		return s, func(at time.Duration) { s.at = at; s.Invalidate() }
	}
}

// BenchmarkFrame draws moving frames of 4K size with the graphics card and
// with the CPU renderer. It reports how long the program takes for a frame
// (ms/frame, and ms/95% that 95 of 100 stay under), and how long it is from
// the frame's start until the card is done with it (ms/card).
func BenchmarkFrame(b *testing.B) {
	d := openCard(b)
	defer d.Close()
	b.Log(d.Info())
	p := paint.New(d, 256<<20)
	defer p.Close()
	for _, s := range speedCases {
		b.Run(s.name+"/card", func(b *testing.B) {
			c, err := p.NewCanvas(speedW, speedH)
			if err != nil {
				b.Fatal(err)
			}
			defer c.Close()
			h := &speedCard{c: c}
			measure(b, s, h, func() {
				if h.last != nil && !h.last.Wait(10*time.Second) {
					b.Fatal("the card doesn't finish")
				}
			})
		})
		b.Run(s.name+"/cpu", func(b *testing.B) {
			measure(b, s, &speedHost{fb: gfx.NewSurface(speedW, speedH)}, nil)
		})
	}
}

func measure(b *testing.B, s speedCase, h widget.Host, wait func()) {
	th, err := testtheme.New(widget.Light)
	if err != nil {
		b.Fatal(err)
	}
	r := widget.NewRoot(h, th)
	content, step := s.build(r)
	r.SetContent(content)
	at := time.Duration(0)
	var drawn, done []time.Duration
	frame := func() {
		at += 7 * time.Millisecond // 144 a second
		step(at)
		start := time.Now()
		if err := r.Frame(); err != nil {
			b.Fatal(err)
		}
		drawn = append(drawn, time.Since(start))
		if wait != nil {
			wait()
			done = append(done, time.Since(start))
		}
	}
	for range 10 { // caches fill
		frame()
	}
	drawn, done = nil, nil
	b.ReportAllocs()
	for b.Loop() {
		frame()
	}
	report := func(ds []time.Duration, q float64, unit string) {
		if len(ds) > 0 {
			slices.Sort(ds)
			b.ReportMetric(ds[int(float64(len(ds)-1)*q)].Seconds()*1000, unit)
		}
	}
	report(drawn, 0.5, "ms/frame")
	report(drawn, 0.95, "ms/95%")
	report(done, 0.5, "ms/card")
}

// BenchmarkOpen is how long it takes to open the card, in the background,
// and to close it.
func BenchmarkOpen(b *testing.B) {
	var closing time.Duration
	for b.Loop() {
		d := openCard(b)
		start := time.Now()
		d.Close()
		closing += time.Since(start)
	}
	b.ReportMetric(closing.Seconds()*1000/float64(b.N), "ms/close")
}

// BenchmarkResize is how long a window waits for a picture of a new size
// that the compositor can show.
func BenchmarkResize(b *testing.B) {
	d := openCard(b)
	defer d.Close()
	mods, err := d.Modifiers()
	if err != nil {
		b.Skip(err)
	}
	n := 0
	for b.Loop() {
		n++
		size := image.Pt(speedW-n%64, speedH-n%32)
		s, err := d.NewShared(size.X, size.Y, mods)
		if err != nil {
			b.Skip(err)
		}
		s.Free()
	}
}
