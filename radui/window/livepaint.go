package window

import "git.radon.win/radon/radgo/radui/gfx"

// uncovered returns the parts of a cw by ch window that a fw by fh frame
// drawn at its top left leaves bare, as {left, top, right, bottom}: a
// strip on the right and one along the bottom (under the frame only, so
// the two don't overlap).
func uncovered(fw, fh, cw, ch int) [][4]int {
	var rs [][4]int
	if cw > fw && ch > 0 {
		rs = append(rs, [4]int{fw, 0, cw, ch})
	}
	if ch > fh && fw > 0 {
		rs = append(rs, [4]int{0, fh, min(fw, cw), ch})
	}
	return rs
}

// edgeColor is the colour of s's bottom right pixel as a Windows
// COLORREF (0x00BBGGRR), for filling the window beyond a frame of the
// old size. The surface holds premultiplied BGRA, which the window shows
// as is, so alpha is ignored as BitBlt ignores it. An empty surface
// gives black.
func edgeColor(s *gfx.Surface) uint32 {
	if s == nil || s.W <= 0 || s.H <= 0 {
		return 0
	}
	i := (s.H-1)*s.Stride + (s.W-1)*4
	if i < 0 || i+2 >= len(s.Pix) {
		return 0
	}
	b, g, r := s.Pix[i], s.Pix[i+1], s.Pix[i+2]
	return uint32(r) | uint32(g)<<8 | uint32(b)<<16
}
