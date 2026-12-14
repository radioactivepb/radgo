package vt

import (
	"bytes"
	"sync"
)

// OSC 8 hyperlinks: ESC ] 8 ; params ; URI ST starts a link, an empty URI
// ends it. Text printed in between carries the link in Cell.Link, an index
// into a process-wide table, so a cell stays the same size. Cells with the
// same URI and the same id= parameter share an index, which is what lets a
// link broken over several lines (or redrawn by a program) highlight as
// one.

const (
	maxLinkURI   = 8 << 10  // longer URIs are not made into links
	maxLinkBytes = 16 << 20 // links stop being recorded past this much
)

var links struct {
	sync.Mutex
	uris  []string // [0] unused: 0 means no link
	ids   map[string]uint16
	bytes int
}

// LinkURI returns the URI of link id, or "" for none.
func LinkURI(id uint16) string {
	if id == 0 {
		return ""
	}
	links.Lock()
	defer links.Unlock()
	if int(id) < len(links.uris) {
		return links.uris[id]
	}
	return ""
}

func internLink(params, uri []byte) uint16 {
	var id []byte
	for _, kv := range bytes.Split(params, []byte(":")) {
		if v, ok := bytes.CutPrefix(kv, []byte("id=")); ok {
			id = v
		}
	}
	key := string(id) + "\x00" + string(uri)
	links.Lock()
	defer links.Unlock()
	if n, ok := links.ids[key]; ok {
		return n
	}
	if links.ids == nil {
		links.ids = map[string]uint16{}
		links.uris = []string{""}
	}
	// Full: the text is still shown, just not as a link. Reusing old
	// indexes could make a click open a different URI than the one shown.
	if len(links.uris) > 0xffff || links.bytes+len(key) > maxLinkBytes {
		return 0
	}
	n := uint16(len(links.uris))
	links.uris = append(links.uris, string(uri))
	links.ids[key] = n
	links.bytes += len(key)
	return n
}

// oscLink handles the part of OSC 8 after "8;".
func (s *Screen) oscLink(data []byte) {
	params, uri, ok := bytes.Cut(data, []byte(";"))
	if !ok || len(uri) == 0 || len(uri) > maxLinkURI || !printableURI(uri) {
		s.cur.link = 0
		return
	}
	s.cur.link = internLink(params, uri)
}

// printableURI rejects URIs with control characters or spaces, which no
// real URI has and which could hide what a click would open.
func printableURI(uri []byte) bool {
	for _, b := range uri {
		if b <= ' ' || b == 0x7f {
			return false
		}
	}
	return true
}
