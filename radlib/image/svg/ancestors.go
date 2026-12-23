package svg

import (
	"strings"

	"git.radon.win/radon/radgo/radlib/web/css/cascade"
)

// ancQuery names an attribute that text reads from the nearest element
// that sets it.
type ancQuery uint8

const (
	ancWritingMode ancQuery = iota // writing-mode, "inherit" skipped
	ancSpace                       // xml:space
	ancLang                        // xml:lang or lang
	ancDominant                    // dominant-baseline, "inherit" skipped
)

type ancKey struct {
	e *Element
	q ancQuery
}

type ancVal struct {
	v  string
	ok bool
}

// own reads q from e alone.
func (q ancQuery) own(e *Element) (string, bool) {
	switch q {
	case ancWritingMode, ancDominant:
		name := "writing-mode"
		if q == ancDominant {
			name = "dominant-baseline"
		}
		if v, ok := e.attr(name); ok {
			v = strings.ToLower(strings.TrimSpace(v))
			if v != "inherit" {
				return v, true
			}
		}
	case ancSpace:
		if v, ok := e.Attrib(XMLNS, "space"); ok {
			return strings.TrimSpace(v), true
		}
	case ancLang:
		if v, ok := e.Attrib(XMLNS, "lang"); ok {
			return strings.TrimSpace(v), true
		}
		if v, ok := e.attr("lang"); ok {
			return strings.TrimSpace(v), true
		}
	}
	return "", false
}

// inherited returns q from e or its nearest ancestor that sets it.
// Answers are kept for every element walked, so many text elements
// under one deep tree cost one walk.
func (c *conv) inherited(e *Element, q ancQuery) (string, bool) {
	if c.anc == nil {
		c.anc = map[ancKey]ancVal{}
	}
	var path []*Element
	var res ancVal
	for p := e; p != nil; p = p.parent {
		if r, ok := c.anc[ancKey{p, q}]; ok {
			res = r
			break
		}
		path = append(path, p)
		if v, ok := q.own(p); ok {
			res = ancVal{v, true}
			break
		}
	}
	for _, p := range path {
		c.anc[ancKey{p, q}] = res
	}
	return res.v, res.ok
}

// decorations returns a bit per decoNames entry that s or one of its
// ancestors sets, kept per style like inherited.
func (c *conv) decorations(s *cascade.Style) uint8 {
	if c.decoMemo == nil {
		c.decoMemo = map[*cascade.Style]uint8{}
	}
	var path []*cascade.Style
	var bits uint8
	for p := s; p != nil; p = p.Parent() {
		if b, ok := c.decoMemo[p]; ok {
			bits = b
			break
		}
		path = append(path, p)
	}
	for i := len(path) - 1; i >= 0; i-- {
		for k, name := range decoNames {
			if hasDecoration(path[i], name) {
				bits |= 1 << k
			}
		}
		c.decoMemo[path[i]] = bits
	}
	return bits
}
