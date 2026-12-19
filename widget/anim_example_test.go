package widget_test

import (
	"fmt"
	"math"
	"time"

	"git.radon.win/radon/radui-go/v2/gfx"
	"git.radon.win/radon/radui-go/v2/widget"
)

// Easing curves map the share of the duration gone to the share of
// the way the value has moved.
func ExampleEasing() {
	ease := widget.CubicBezier(0.25, 0.1, 0.25, 1) // CSS "ease"
	for _, t := range []float64{0, 0.25, 0.5, 1} {
		fmt.Printf("%.2f: linear %.2f, ease-out %.2f, ease %.2f\n", t, widget.Linear(t), widget.EaseOut(t), ease(t))
	}
	// Output:
	// 0.00: linear 0.00, ease-out 0.00, ease 0.00
	// 0.25: linear 0.25, ease-out 0.58, ease 0.41
	// 0.50: linear 0.50, ease-out 0.88, ease 0.80
	// 1.00: linear 1.00, ease-out 1.00, ease 1.00
}

// A label that flashes the accent colour and fades back to the text
// colour over a third of a second, as after a search jumps to it.
func ExampleRoot_Tween() {
	var root *widget.Root   // the window's root
	var found *widget.Label // the label to flash
	flash := func() {
		from, to := root.Theme().Accent, root.Theme().Text
		root.Tween(time.Second/3, widget.EaseOut, func(t float64) {
			found.Color = widget.Mix(from, to, t)
			found.Invalidate()
		})
	}
	_ = flash
}

// LerpRect moves a rectangle part of the way to another: the basis of
// a selection box gliding to a new item.
func ExampleLerpRect() {
	from := gfx.Rect{X: 0, Y: 0, W: 100, H: 20}
	to := gfx.Rect{X: 0, Y: 40, W: 60, H: 20}
	fmt.Printf("%+v\n", widget.LerpRect(from, to, 0.5))
	// Output:
	// {X:0 Y:20 W:80 H:20}
}

// An app's own animation that honours the desktop's reduce-motion
// setting: a pulsing badge that holds still when motion is reduced.
// (Tween and the built-in transitions do this by themselves.) An app
// with a "Reduce motion" setting of its own sets Root.ReduceMotion.
func ExampleRoot_ReducedMotion() {
	var root *widget.Root   // the window's root
	var badge *widget.Label // the badge to pulse
	pulse := func() {
		if root.ReducedMotion() {
			return
		}
		start := time.Now()
		root.Animate(func(now time.Time) bool {
			t := now.Sub(start).Seconds()
			badge.Color = widget.Mix(root.Theme().Accent, root.Theme().Text, (1+math.Sin(t*4))/2)
			badge.Invalidate()
			return !root.ReducedMotion() && t < 3
		})
	}
	_ = pulse
}
