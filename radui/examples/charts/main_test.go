package main

import (
	"bytes"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/internal/testutil"
	"git.radon.win/radon/radgo/radui/widget/pdfexport"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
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
	var buf bytes.Buffer
	if err := pdfexport.Write(&buf, dashboard(c, false), nil); err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(buf.Bytes(), []byte("%PDF-")) {
		t.Fatalf("export does not start with %%PDF-: %q", buf.Bytes()[:min(16, buf.Len())])
	}
}
