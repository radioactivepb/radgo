// Package stale keeps what a window's pictures lack. A window has several
// of them in turn, so each misses what changed while others were shown.
package stale

import (
	"image"
	"slices"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// Area is where a picture differs from the last frame: a few rectangles
// that don't overlap.
type Area []image.Rectangle

// Whole returns the area of a new picture of the size.
func Whole(size image.Point) Area { return Area{{Max: size}} }

// Add notes that r differs from the last frame, in a picture of the size.
func (a *Area) Add(r image.Rectangle, size image.Point) {
	r = r.Intersect(image.Rectangle{Max: size})
	if r.Empty() {
		return
	}
	// Areas must not be copied twice, so those that overlap become one.
	l := *a
	for i := 0; i < len(l); {
		if s := l[i]; r.In(s) {
			return
		} else if r.Overlaps(s) {
			r = r.Union(s)
			l = slices.Delete(l, i, i+1)
			i = 0
		} else {
			i++
		}
	}
	const many = 16
	if len(l) == many {
		for _, s := range l {
			r = r.Union(s)
		}
		l = l[:0]
	}
	*a = append(l, r)
}

// Copy adds the copies to f that bring the picture to up to date with the
// parts that the frame is made of.
func (a Area) Copy(f *device.Frame, to device.Texture, parts []device.Part) {
	for _, r := range a {
		for _, x := range parts {
			by := x.At.Sub(x.From.Min)
			if s := r.Sub(by).Intersect(x.From); !s.Empty() {
				f.Copy(to, s.Min.Add(by), x.Texture, s)
			}
		}
	}
}
