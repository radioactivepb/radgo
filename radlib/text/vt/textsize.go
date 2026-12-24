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
// a terminal with sizes moves it by two. Some (libvaxis, OpenTUI) ask with
// w=1 instead, and take any movement for a yes, so a space with only that is
// ignored. They would send wide characters with a w=2 that has no effect.
func (s *Screen) oscTextSize(data []byte) {
	meta, text, ok := bytes.Cut(data, []byte{';'})
	if !ok {
		return
	}
	if string(meta) == "w=1" && string(text) == " " {
		return
	}
	for kv := range bytes.SplitSeq(meta, []byte{':'}) {
		k, v, _ := bytes.Cut(kv, []byte{'='})
		if len(k) == 1 && bytes.IndexByte([]byte("xycr"), k[0]) >= 0 && len(bytes.Trim(v, "0")) > 0 {
			// Part of a character. Programs find out whether that works by
			// a space with w=2:c=1 moving the cursor by one cell, so it
			// must not; and a character sent row by row would show once
			// for each of them.
			return
		}
	}
	// The text is a character or more of its own: but for a combining mark at
	// its start it does not join what is before it, nor what comes after it,
	// and the line drawing set is not for it.
	set, gl, ss := s.cur.charset, s.cur.gl, s.cur.ss
	s.cur.charset, s.cur.gl, s.cur.ss = [4]charset{}, 0, 0
	s.gb = segment.GraphemePlain
	for len(text) > 0 {
		r, n := decodeText(text)
		if !isControlRune(r) {
			s.print(r)
		}
		text = text[n:]
	}
	s.gb = segment.GraphemePlain
	s.cur.charset, s.cur.gl, s.cur.ss = set, gl, ss
}

// decodeText is utf8.DecodeRune, but takes a cut-off or otherwise broken
// sequence as one character, as the parser does in plain text.
func decodeText(p []byte) (r rune, n int) {
	want := 1
	switch b := p[0]; {
	case b&0xe0 == 0xc0:
		want = 2
	case b&0xf0 == 0xe0:
		want = 3
	case b&0xf8 == 0xf0:
		want = 4
	}
	for n = 1; n < min(want, len(p)) && p[n]&0xc0 == 0x80; n++ {
	}
	r, _ = utf8.DecodeRune(p[:n])
	return r, n
}
