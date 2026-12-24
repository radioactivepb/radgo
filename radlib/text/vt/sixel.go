package vt

import (
	"bytes"

	"git.radon.win/radon/radgo/radlib/image/sixel"
)

// dcs handles a DCS string: DECRQSS (DCS $ q) and sixel (final 'q').
func (s *Screen) dcs(data []byte) {
	if bytes.HasPrefix(data, []byte("$q")) {
		s.decrqss(string(data[2:]))
		return
	}
	if bytes.HasPrefix(data, []byte("+q")) {
		s.xtgettcap(data[2:])
		return
	}
	// Skip the numeric parameters to find the final byte.
	i := 0
	for i < len(data) && (data[i] >= '0' && data[i] <= '9' || data[i] == ';') {
		i++
	}
	if i >= len(data) || data[i] != 'q' {
		return
	}
	if !s.workLeft() {
		return
	}
	img := sixel.DecodeOptions(data[i+1:], &sixel.Options{MaxSide: maxImageSide, MaxPixels: int(s.imageLimit() / 4)})
	if img == nil {
		return
	}
	im := &Image{ID: s.gfx.newID(), Pix: img, own: true}
	x := s.cur.x
	p := &Placement{Image: im, Src: img.Bounds()}
	// A sixel drawn over an older one (animations, redraws) replaces it.
	line := s.hist.total + int64(s.cur.y)
	cols := (img.Bounds().Dx() + s.cellW - 1) / s.cellW
	rows := (img.Bounds().Dy() + s.cellH - 1) / s.cellH
	s.deletePlacements(func(q *Placement) bool {
		return q.alt == s.modes.AltScreen && q.line >= line && q.Col >= x &&
			q.line+int64(q.Rows) <= line+int64(rows) && q.Col+q.Cols <= x+cols && q.Image.own
	})
	// Drawing one can paint each pixel several times. All of it is counted
	// once it is done, so an image is either whole or not there.
	s.addWork(sixelWork*int64(len(img.Pix)) + s.scrollWork(rows))
	if !s.addImage(im) {
		return
	}
	s.place(p, true)
	// The text cursor ends up on the line below the image, in the column
	// where the image started.
	s.indexN(p.Rows)
	s.cur.x = x
	s.cur.wrapNext = false
}
