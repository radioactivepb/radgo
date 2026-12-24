package vt

import (
	"bytes"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/unicode/segment"
)

// oscTextSize handles kitty's text sizing protocol, OSC 66 ; metadata ;
// text. Other sizes are not supported, so the text is printed at the normal
// one, as if it had come without the OSC. A program that asks learns that
// from the cursor: a space sent with w=2 or s=2 moves it by one cell, where
// a terminal with sizes moves it by two.
func (s *Screen) oscTextSize(data []byte) {
	meta, text, ok := bytes.Cut(data, []byte{';'})
	if !ok {
		return
	}
	for kv := range bytes.SplitSeq(meta, []byte{':'}) {
		if k, _, _ := bytes.Cut(kv, []byte{'='}); len(k) == 1 && bytes.IndexByte([]byte("xycr"), k[0]) >= 0 {
			// Part of a character. Programs find out whether that works by
			// a space with w=2:c=1 moving the cursor by one cell, so it
			// must not; and a character sent row by row would show once
			// for each of them.
			return
		}
	}
	// The text is a character or more of its own: it does not join what is
	// before or after it, and the line drawing set is not for it.
	set, gl, ss := s.cur.charset, s.cur.gl, s.cur.ss
	s.cur.charset, s.cur.gl, s.cur.ss = [4]charset{}, 0, 0
	s.gb = segment.GraphemePlain
	for len(text) > 0 {
		r, n := utf8.DecodeRune(text)
		if !isControlRune(r) {
			s.print(r)
		}
		text = text[n:]
	}
	s.gb = segment.GraphemePlain
	s.cur.charset, s.cur.gl, s.cur.ss = set, gl, ss
}
