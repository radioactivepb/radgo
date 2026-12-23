package main

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/internal/testutil"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/pdfexport"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

func TestMain(m *testing.M) { testutil.IsolatedMain(m) }

// The dashboard lays out, shows each chart to screen readers, and
// takes new samples; the PDF export of it writes a PDF.
func TestDashboard(t *testing.T) {
	d := newData()
	start := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	for i := range 5 {
		d.sample(start.Add(time.Duration(i) * time.Second))
	}
	t.Cleanup(func() { garbage = nil })
	h := widgettest.New(t, dashboard(d, true), &widgettest.Options{Width: 1000, Height: 760})
	h.Find(a11y.RoleImage, "Heap and goroutines")
	h.Find(a11y.RoleImage, "Builds this week")
	h.Find(a11y.RoleImage, "Spending")
	if got := h.Find(a11y.RoleProgressBar, "Load").Value(); got != 42 {
		t.Fatalf("gauge value = %v, want 42", got)
	}
	d.sample(start.Add(5 * time.Second))
	h.Frame()
	if n := d.heap.Len(); n != 6 {
		t.Fatalf("heap has %d samples, want 6", n)
	}

	c := d.snapshot()
	if c.heap.Len() != 6 || c.gcs.Len() != 6 {
		t.Fatalf("snapshot has %d and %d samples, want 6", c.heap.Len(), c.gcs.Len())
	}
	x0, y0 := d.routines.At(3)
	if x1, y1 := c.routines.At(3); x1 != x0 || y1 != y0 {
		t.Fatalf("snapshot point 3 = (%v, %v), want (%v, %v)", x1, y1, x0, y0)
	}
	// The test theme: the default one needs fonts on the machine.
	th, err := widgettest.Theme(widget.Light)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := pdfexport.Write(&buf, dashboard(c, false), &pdfexport.Options{Theme: th}); err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(buf.Bytes(), []byte("%PDF-")) {
		t.Fatalf("export does not start with %%PDF-: %q", buf.Bytes()[:min(16, buf.Len())])
	}
}

// The context menu of the bar chart, scrolled into view as in the smoke
// kit, copies that chart's data and not another's.
func TestCopyBarChart(t *testing.T) {
	d := newData()
	d.sample(time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC))
	t.Cleanup(func() { garbage = nil })
	h := widgettest.New(t, widget.NewScrollView(dashboard(d, true)), &widgettest.Options{Width: 700, Height: 500})
	h.Scroll(350, 250, 0, 5000)
	h.Settle(200)
	h.RightClick(h.Find(a11y.RoleImage, "Builds this week").Center())
	h.Settle(200)
	h.Find(a11y.RoleMenuItem, "Copy data").Click()
	if got := h.Root().Clipboard(); !strings.HasPrefix(got, "category\tBuilds\tFailures\nMon\t12\t2\n") {
		t.Fatalf("clipboard = %q", got)
	}
}

// The Dark switch shows the theme the window has, at the start and when
// the desktop changes, one click changes it, and from then on the
// desktop no longer does (#109).
func TestDarkSwitch(t *testing.T) {
	h := widgettest.New(t, widget.NewLabel(""), nil)
	r := h.Root()
	r.SetFollowSystem(true)
	r.Handle(window.AppearanceEvent{Scheme: window.PreferDark})
	dark := darkSwitch(r)
	r.SetContent(dark)
	h.Frame()
	click := func() { h.Find(a11y.RoleToggleButton, "Dark").Click() }
	check := func(when string, want widget.Scheme) {
		t.Helper()
		if r.Theme().Scheme != want || dark.On() != (want == widget.Dark) {
			t.Errorf("%s: theme %v, switch on %v; want %v", when, r.Theme().Scheme, dark.On(), want)
		}
	}
	check("start on a dark desktop", widget.Dark)
	r.Handle(window.AppearanceEvent{Scheme: window.PreferLight})
	check("desktop turned light", widget.Light)
	r.Handle(window.AppearanceEvent{Scheme: window.PreferDark})
	check("desktop turned dark", widget.Dark)
	click()
	check("one click", widget.Light)
	r.Handle(window.AppearanceEvent{Scheme: window.PreferLight})
	r.Handle(window.AppearanceEvent{Scheme: window.PreferDark})
	check("desktop changed after the click", widget.Light)
	click()
	check("second click", widget.Dark)
}

// In a narrow window the row of "This week" wraps: the bar chart is
// still there and no chart runs past the window's edge (#174).
func TestNarrowWindow(t *testing.T) {
	d := newData()
	d.sample(time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC))
	t.Cleanup(func() { garbage = nil })
	for _, w := range []int{240, 300, 362, 560, 700, 1000} {
		h := widgettest.New(t, widget.NewScrollView(dashboard(d, true)), &widgettest.Options{Width: w, Height: 1400})
		for _, name := range []string{"Heap and goroutines", "Builds this week", "Spending"} {
			r := h.Find(a11y.RoleImage, name).Bounds()
			if r.W < 150 || r.H < 100 || r.X < 0 || r.X+r.W > float64(w) {
				t.Errorf("window %d wide: %q at %v", w, name, r)
			}
		}
	}
}
