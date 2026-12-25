package chart

import (
	"math"
	"testing"

	"git.radon.win/radon/radgo/radui/widget"
)

// Hebrew legend labels take the room they need, not half the chart.
func TestDonutRightToLeftLegendWidth(t *testing.T) {
	ring := func(a, b string) float64 {
		d := NewDonut(Slice{Label: a, Value: 2}, Slice{Label: b, Value: 1})
		harness(t, d, 220, 160, widget.Light, 1)
		return d.ro
	}
	if latin, hebrew := ring("Rent", "Fun"), ring("דיור", "פנאי"); hebrew < latin-1 {
		t.Errorf("ring radius %v with Hebrew labels, %v with Latin ones", hebrew, latin)
	}
}

// A gauge's Hebrew word is under its value, in the middle.
func TestGaugeRightToLeftLabelCentred(t *testing.T) {
	g := NewGauge(0, 100, 50)
	g.SetThresholds([]Threshold{{From: 0, Label: "תקין"}})
	h := harness(t, g, 200, 200, widget.Light, 1)
	img := h.Image()
	sz := g.Size()
	// The word is in the lines below the dial's middle.
	r := min(sz.W, sz.H)/2 - max(2, min(sz.W, sz.H)*0.1)/2 - 1
	cy := int(sz.H/2 + r*0.15)
	bg := img.At(100, cy-35)
	lo, hi := math.MaxInt, -1
	for y := cy + 4; y < cy+16; y++ {
		for x := 60; x < 140; x++ {
			if img.At(x, y) != bg {
				lo, hi = min(lo, x), max(hi, x)
			}
		}
	}
	if mid := float64(lo+hi) / 2; hi < 0 || math.Abs(mid-100) > 4 {
		t.Errorf("text at %d..%d, not centred on 100", lo, hi)
	}
}
