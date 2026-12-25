package vt

import (
	"bytes"
	"strings"
	"unicode"
	"unicode/utf8"
)

// OSC 8 hyperlinks: ESC ] 8 ; params ; URI ST starts a link, an empty URI
// ends it. Text printed in between carries the link in Cell.Link, an index
// into a table of the Screen's own, so a cell stays the same size. Cells
// with the same URI and the same id= parameter share an index, which is
// what lets a link broken over several lines (or redrawn by a program)
// highlight as one.

const maxLinkURI = 8 << 10 // longer URIs are not made into links

// maxLinks and maxLinkBytes bound a screen's link table: ids are 16 bits,
// and the keys (id= parameter and URI) take at most maxLinkBytes.
// Variables so tests can fill the table quickly.
var (
	maxLinks     = 0xffff
	maxLinkBytes = 16 << 20
)

// linkTable is a screen's table of links. When it is full, the ids no cell
// (and no cursor) uses any more are reclaimed (see Screen.collectRefs). An
// id in use is never given to another URI: a click must open the URI the
// program linked the text to.
type linkTable struct {
	keys  []string // by id - 1: id= parameter, NUL, URI; "" for a free id
	ids   map[string]uint16
	free  []uint16
	bytes int // of the keys in use
	wait  int // see refill
}

// LinkURI returns the URI of link id (a Cell.Link of s), or "" for none.
func (s *Screen) LinkURI(id uint16) string {
	t := &s.links
	if id == 0 || int(id) > len(t.keys) {
		return ""
	}
	k := t.keys[id-1]
	return k[strings.IndexByte(k, 0)+1:]
}

func (s *Screen) internLink(params, uri []byte) uint16 {
	var id []byte
	for _, kv := range bytes.Split(params, []byte(":")) {
		if v, ok := bytes.CutPrefix(kv, []byte("id=")); ok {
			id = v
		}
	}
	t := &s.links
	key := string(id) + "\x00" + string(uri)
	if n, ok := t.ids[key]; ok {
		return n
	}
	full := func() bool {
		return len(t.free) == 0 && len(t.keys) >= maxLinks || t.bytes+len(key) > maxLinkBytes
	}
	if full() {
		s.refill(&t.wait)
		if full() {
			// The text is still shown, just not as a link.
			return 0
		}
	}
	if t.ids == nil {
		t.ids = map[string]uint16{}
	}
	var n uint16
	if len(t.free) > 0 {
		n = t.free[len(t.free)-1]
		t.free = t.free[:len(t.free)-1]
		t.keys[n-1] = key
	} else {
		t.keys = append(t.keys, key)
		n = uint16(len(t.keys))
	}
	t.ids[key] = n
	t.bytes += len(key)
	return n
}

// oscLink handles the part of OSC 8 after "8;".
func (s *Screen) oscLink(data []byte) {
	params, uri, ok := bytes.Cut(data, []byte(";"))
	if !ok || len(uri) == 0 || len(uri) > maxLinkURI || !printableURI(uri) {
		if !ok || len(uri) > 0 {
			s.unknown()
		}
		s.cur.link = 0
		return
	}
	s.cur.link = s.internLink(params, uri)
}

// printableURI rejects URIs with control characters (C1, bidirectional and
// line-separating ones too), spaces or invalid UTF-8, which no real URI has
// and which could hide what a click would open. Other text outside ASCII is
// let through, as programs do link to it without percent-encoding.
func printableURI(uri []byte) bool {
	if !utf8.Valid(uri) {
		return false
	}
	for _, r := range string(uri) {
		if r == ' ' || unicode.In(r, unicode.Cc, unicode.Zl, unicode.Zp, unicode.Bidi_Control) {
			return false
		}
	}
	return true
}
