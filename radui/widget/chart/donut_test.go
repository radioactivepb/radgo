package chart

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/intl/number"
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

func budget() *Donut {
	return NewDonut(
		Slice{Label: "Rent", Value: 50},
		Slice{Label: "Food", Value: 30},
		Slice{Label: "Broken", Value: math.NaN()},
		Slice{Label: "Zero", Value: 0},
		Slice{Label: "Fun", Value: 20},
	)
}

func TestDonutGoldens(t *testing.T) {
	d := budget()
	d.SetCenterText("$1,000")
	harness(t, d, 280, 160, widget.Light, 1).Golden("testdata/donut.png", tol)
	var many []Slice
	for i := range 12 {
		many = append(many, Slice{Label: fmt.Sprint("Part ", i), Value: float64(12 - i)})
	}
	tall := NewDonut(many...)
	th, _ := widgettest.Theme(widget.Dark)
	widgettest.New(t, tall, &widgettest.Options{Width: 200, Height: 360, Theme: th}).Golden("testdata/donut-folded-dark.png", tol)
}

func TestDonutFolding(t *testing.T) {
	d := budget()
	if got := labels(d.Shown()); got != "Rent Food Fun" || d.total != 100 {
		t.Errorf("shown %q, total %v", got, d.total)
	}
	var many []Slice
	for i, v := range []float64{5, 1, 9, 2, 8, 3, 7, 4, 6, 0.5} {
		many = append(many, Slice{Label: fmt.Sprint("s", i), Value: v})
	}
	d.SetSlices(many...)
	// The 7 largest stay, in their order; 1, 2 and 0.5 fold.
	if got := labels(d.Shown()); got != "s0 s2 s4 s5 s6 s7 s8 Other" {
		t.Errorf("folded %q", got)
	}
	if o := d.Shown()[7]; o.Value != 3.5 {
		t.Errorf("Other is %v", o.Value)
	}
	d.SetOtherLabel("Rest")
	if got := d.Shown()[7].Label; got != "Rest" {
		t.Errorf("other label %q", got)
	}
	d.SetSlices(Slice{Label: "big", Value: math.MaxFloat64}, Slice{Label: "big2", Value: math.MaxFloat64})
	if math.IsInf(d.total, 0) || d.share(math.MaxFloat64) != 0.5 {
		t.Errorf("huge values: total %v, share %v", d.total, d.share(math.MaxFloat64))
	}
	// Tiny folded values next to huge kept ones: Other is still there,
	// with a share of 0, and the kept slices keep theirs.
	mixed := []Slice{{Label: "a", Value: 1e-300}, {Label: "b", Value: 1e-300}}
	for i := range 7 {
		mixed = append(mixed, Slice{Label: fmt.Sprint(i), Value: 1e308})
	}
	d.SetSlices(mixed...)
	if n := len(d.shown); n != 8 || d.shown[7].Label != "Other" || d.shown[7].Value != 2e-300 || math.Abs(d.shareOf(6)-1.0/7) > 1e-9 {
		t.Errorf("mixed: %v, share of the last kept %v", d.shown, d.shareOf(6))
	}
	// Twenty huge slices: 7 kept at 5% each, Other 65%.
	var huge []Slice
	for i := range 20 {
		huge = append(huge, Slice{Label: fmt.Sprint(i), Value: 1e308})
	}
	d.SetSlices(huge...)
	sum := 0.0
	for i := range d.shown {
		sum += d.shareOf(i)
	}
	if math.Abs(d.shareOf(0)-0.05) > 1e-9 || math.Abs(d.shareOf(7)-0.65) > 1e-9 || math.Abs(sum-1) > 1e-9 {
		t.Errorf("huge shares %v, Other %v, sum %v", d.shareOf(0), d.shareOf(7), sum)
	}
}

func labels(s []Slice) string {
	var out []string
	for _, x := range s {
		out = append(out, x.Label)
	}
	return strings.Join(out, " ")
}

func TestDonutHoverKeysAndText(t *testing.T) {
	d := budget()
	d.SetLabel("Budget")
	var said []string
	d.sp.say = func(s string) { said = append(said, s) }
	var hov []int
	d.OnHover = func(i int) { hov = append(hov, i) }
	h := harness(t, d, 280, 160, widget.Light, 1)
	// On the ring, just right of the top: Rent.
	mid := (d.ro + d.ri) / 2
	h.Move(d.cx+5, d.cy-mid)
	if len(hov) != 1 || hov[0] != 0 || d.tip.text() != "Rent: 50%" {
		t.Fatalf("hover %v %q", hov, d.tip.text())
	}
	// Left of the top: the last slice, Fun.
	h.Move(d.cx-5, d.cy-mid)
	if hov[len(hov)-1] != 2 {
		t.Errorf("left of top: %v", hov)
	}
	h.Move(d.cx, d.cy) // the hole
	if hov[len(hov)-1] != -1 {
		t.Errorf("hole: %v", hov)
	}
	h.Find(a11y.RoleImage, "Budget").Focus()
	h.Press(window.KeyRight, 0)
	h.Press(window.KeyRight, 0)
	h.Press(window.KeyEnd, 0)
	if got := strings.Join(said, " | "); got != "Rent: 50% | Food: 30% | Fun: 20%" {
		t.Errorf("said %q", got)
	}
	h.Press(window.KeyEscape, 0)
	if hov[len(hov)-1] != -1 {
		t.Error("Escape")
	}
	if desc := h.Find(a11y.RoleImage, "Budget").Description(); desc != "Donut chart, 3 slices. Rent: 50%. Food: 30%. Fun: 20%." {
		t.Errorf("description %q", desc)
	}
	d.SetNumber(&number.Options{Style: "currency", Currency: "USD"})
	if got := d.sliceText(0); got != "Rent: $50.00 (50%)" {
		t.Errorf("currency text %q", got)
	}
	if got := d.CopyText(); got != "label\tvalue\nRent\t50\nFood\t30\nFun\t20\n" {
		t.Errorf("CopyText %q", got)
	}
	if s := NewDonut().Summary(); s != "Donut chart, no data." {
		t.Errorf("empty %q", s)
	}
	// Fewer slices before a paint: hit tests use the new ones.
	d.SetSlices(Slice{Label: "One", Value: 1})
	h.Move(d.legend[0].x+2, d.legend[0].y+2)
	h.Root().SetContent(NewDonut())
	h.Frame()
}
