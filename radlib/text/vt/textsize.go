package vt

import (
	"bytes"
	"strconv"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/unicode/segment"
)

// oscTextSize handles kitty's text sizing protocol, OSC 66 ; metadata ;
// text.
//
// Without Options.TextSizing the text is printed at the normal size, as if
// it had come without the OSC. A program that asks learns that from the
// cursor: a space sent with w=2 or s=2 moves it by one cell, where a
// terminal with sizes moves it by two. Some (libvaxis, OpenTUI) ask with w=1
// instead, and take any movement for a yes, so a space with only that is
// ignored then. They would send wide characters with a w=2 that has no
// effect.
func (s *Screen) oscTextSize(data []byte) {
	meta, raw, ok := bytes.Cut(data, []byte{';'})
	if !ok {
		s.unknown()
	}
	if !ok || !s.textSizing && string(meta) == "w=1" && string(raw) == " " {
		return
	}
	size, part, ok := parseTextSize(meta)
	if part != (sizedPart{}) && !(ok && s.textSizing) {
		// Part of a character. Programs find out whether that works by a
		// space with w=2:c=1 moving the cursor by one cell, so without the
		// option it must not; and a character sent row by row would show
		// once for each of them.
		return
	}
	text := make([]byte, 0, len(raw))
	for len(raw) > 0 {
		r, n := decodeText(raw)
		if !isControlRune(r) {
			text = utf8.AppendRune(text, r)
		}
		raw = raw[n:]
	}
	if len(text) == 0 {
		return
	}
	// The text is a character or more of its own: but for a combining mark at
	// its start it does not join what is before it, nor what comes after it,
	// and the line drawing set is not for it.
	set, gl, ss := s.cur.charset, s.cur.gl, s.cur.ss
	s.cur.charset, s.cur.gl, s.cur.ss = [4]charset{}, 0, 0
	s.gb = segment.GraphemePlain
	normal := size == sizedKey{scale: 1}
	if s.textSizing && ok && !normal && len(text) <= maxSizedText {
		s.printSized(string(text), size, part)
	} else {
		s.printPlain(string(text))
	}
	s.gb = segment.GraphemePlain
	s.cur.charset, s.cur.gl, s.cur.ss = set, gl, ss
}

// textSizeMax has the largest value of each key.
var textSizeMax = [256]uint8{'s': 7, 'w': 7, 'n': 15, 'd': 15, 'v': 2, 'h': 2, 'x': 48, 'y': 6, 'c': 49, 'r': 7}

// parseTextSize reads the metadata. ok is false when a value is not one that
// the protocol has, or the part is not inside of the block. Keys it does not
// know are ignored.
func parseTextSize(meta []byte) (size sizedKey, part sizedPart, ok bool) {
	size.scale = 1
	v := [256]int{'s': 1}
	ok = true
	for kv := range bytes.SplitSeq(meta, []byte{':'}) {
		k, val, _ := bytes.Cut(kv, []byte{'='})
		if len(k) != 1 || textSizeMax[k[0]] == 0 {
			continue
		}
		n, err := strconv.Atoi(string(val))
		if most := int(textSizeMax[k[0]]); err != nil || n < 0 || n > most {
			ok, n = false, most
		}
		v[k[0]] = n
	}
	ok = ok && v['s'] > 0
	size.scale, size.width = uint8(v['s']), uint8(v['w'])
	if v['n'] > 0 && v['n'] < v['d'] {
		size.num, size.den = uint8(v['n']), uint8(v['d'])
		size.valign, size.halign = SizeAlign(v['v']), SizeAlign(v['h'])
	}
	part = sizedPart{v['x'], v['y'], v['c'], v['r']}
	if part == (sizedPart{}) {
		return size, part, ok
	}
	if part.cols == 0 {
		part.cols = size.cols() - part.x
	}
	if part.rows == 0 {
		part.rows = int(size.scale) - part.y
	}
	ok = ok && size.width > 0 && part.cols > 0 && part.rows > 0 &&
		part.x+part.cols <= size.cols() && part.y+part.rows <= int(size.scale)
	return size, part, ok
}

// decodeText is utf8.DecodeRune, but takes a cut-off or otherwise broken
// sequence as one character, as the parser does in plain text.
func decodeText[T string | []byte](p T) (r rune, n int) {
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
	r, _ = utf8.DecodeRuneInString(string(p[:n]))
	return r, n
}
