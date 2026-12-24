package widget

import (
	"math"

	"git.radon.win/radon/radgo/radui/text"
)

// A synthetic italic (text.Font.SyntheticSlant) leans past the advance of
// its last letter, further than the pixel that damage and clips otherwise
// allow for.

// slantReach is how far, in logical pixels, past their advance the letters
// of face's synthetic italic may reach: 0 for any other face.
func slantReach(f *text.Face) float64 {
	if f == nil || len(f.Fonts) == 0 {
		return 0
	}
	s := f.Fonts[0].SyntheticSlant()
	if s == 0 {
		return 0
	}
	return math.Ceil(s * f.Metrics().Ascent)
}

// leaner is a widget whose text may run to its edges and be slanted: the
// damage it asks for grows by what inkReach returns.
type leaner interface{ inkReach() float64 }

// inkReach covers the letters painted last and those painted next.
func (l *Label) inkReach() float64 {
	if l.Theme() == nil {
		return l.painted
	}
	return max(l.painted, slantReach(l.face()))
}

// inkReach covers the letters painted last and those painted next.
func (t *RichText) inkReach() float64 {
	reach := t.painted
	if th := t.Theme(); th != nil {
		for i := range t.spans {
			reach = max(reach, slantReach(spanFace(th, &t.spans[i])))
		}
	}
	return reach
}
