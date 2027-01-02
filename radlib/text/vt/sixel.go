package vt

import (
	"bytes"
	"image"

	"git.radon.win/radon/radgo/radlib/image/sixel"
)

// dcs handles a DCS string: DECRQSS (DCS $ q) and sixel (final 'q').
func (s *Screen) dcs(data []byte) {
	s.settle()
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
		s.unknown()
		return
	}
	if s.noPictures || !s.workLeft() {
		s.unknown()
		return
	}
	opt := &sixel.Options{MaxSide: maxImageSide, MaxPixels: int(s.imageLimit() / 4)}
	var img *image.RGBA
	s.besides(func() { img = sixel.DecodeOptions(data[i+1:], opt) }, func(ok bool) {
		if !ok || img == nil {
			s.unknown()
			return
		}
		s.showSixel(img)
	})
}

// showSixel shows a sixel image at the cursor.
func (s *Screen) showSixel(img *image.RGBA) {
	im := &Image{ID: s.gfx.newID(), Pix: img, own: true}
	x := s.cur.x
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	cols, rows := (w+s.cellW-1)/s.cellW, (h+s.cellH-1)/s.cellH
	p := &Placement{Image: im, Src: img.Bounds(), W: w, H: h, Cols: cols, Rows: rows}
	s.replaceOwn(cols, rows)
	// Drawing one can paint each pixel several times. All of it is counted
	// once it is done, so an image is either whole or not there.
	s.addWork(sixelWork*int64(len(img.Pix)) + s.scrollWork(rows))
	if !s.addImage(im) {
		return
	}
	// The text cursor ends up on the line below the image, in the column
	// where the image started.
	s.show(p, rows)
	s.cur.x = x
	s.cur.wrapNext = false
}

// replaceOwn removes the images without an id that one of cols by rows
// cells, drawn at the cursor, covers whole: it replaces them (animations,
// redraws).
func (s *Screen) replaceOwn(cols, rows int) {
	x, line := s.cur.x, s.hist.total+int64(s.cur.y)
	s.deletePlacements(func(q *Placement) bool {
		return q.alt == s.modes.AltScreen && q.line >= line && q.Col >= x &&
			q.line+int64(q.Rows) <= line+int64(rows) && q.Col+q.Cols <= x+cols && q.Image.own
	})
}
