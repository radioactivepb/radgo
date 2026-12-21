package emojipicker

import (
	"git.radon.win/radon/radgo/radlib/unicode/emoji"
	"git.radon.win/radon/radgo/radui/text"
)

// CanDraw reports whether face f draws s as one colour glyph: the test
// the picker uses to hide emoji its fonts cannot show (see
// Options.Show). It is false for a nil face, for an empty s, and when
// the fonts draw s as several glyphs (a ZWJ sequence the emoji font does
// not know falls apart into its people), as a plain outline or as the
// missing-glyph box.
//
// Shaping is not cheap: call it once for each emoji and keep the answer.
// Checking all base emoji with Noto Color Emoji took about 7 ms on a
// shared x86-64 Linux machine.
func CanDraw(f *text.Face, s string) bool {
	if f == nil || s == "" {
		return false
	}
	r := f.Shape(s, false)
	if len(r.Glyphs) != 1 {
		return false
	}
	g := r.Glyphs[0]
	return g.ID != 0 && g.Font != nil && g.Font.IsColorGlyph(g.ID)
}

// filter decides which emoji the picker offers: Options.Show, or CanDraw
// with the picker's face. It keeps each answer.
type filter struct {
	show  func(*emoji.Emoji) bool // Options.Show; nil for CanDraw
	face  *text.Face              // for CanDraw
	known map[*emoji.Emoji]bool
}

func newFilter(show func(*emoji.Emoji) bool) *filter {
	return &filter{show: show, known: map[*emoji.Emoji]bool{}}
}

// setFace sets the face CanDraw checks with. A new face forgets the
// CanDraw answers; Options.Show answers are kept.
func (f *filter) setFace(face *text.Face) {
	if face == f.face {
		return
	}
	f.face = face
	if f.show == nil {
		clear(f.known)
	}
}

// ok reports whether e is offered. A nil e is not.
func (f *filter) ok(e *emoji.Emoji) bool {
	if e == nil {
		return false
	}
	if v, seen := f.known[e]; seen {
		return v
	}
	var v bool
	if f.show != nil {
		v = f.show(e)
	} else {
		if f.face == nil {
			return false // not known yet: no answer is kept
		}
		v = CanDraw(f.face, e.String())
	}
	f.known[e] = v
	return v
}
