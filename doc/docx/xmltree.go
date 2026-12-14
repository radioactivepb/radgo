package docx

import (
	"encoding/xml"
	"errors"
	"io"
	"strings"
)

// elem is a node of a small XML tree: Word parts are read whole and
// walked, which keeps the format logic simple.
type elem struct {
	space, name string // namespace URI and local name
	attrs       []xml.Attr
	kids        []*elem
	text        string // character data directly inside, for leaf text elements
}

var errTooComplex = errors.New("docx: XML nested too deeply or too large")

// parseTree reads an XML document into a tree, bounded in depth and node
// count.
func parseTree(r io.Reader, maxNodes int) (*elem, error) {
	d := xml.NewDecoder(r)
	d.Strict = false
	root := &elem{}
	stack := []*elem{root}
	nodes := 0
	// Text accumulates in buf for cur, so character data split into many
	// tokens (comments, CDATA) is linear, not quadratic.
	var cur *elem
	var buf []byte
	flush := func() {
		if cur != nil {
			cur.text = string(buf)
			cur, buf = nil, buf[:0]
		}
	}
	for {
		tok, err := d.Token()
		if err == io.EOF {
			flush()
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			flush()
			nodes++
			if len(stack) > 256 || nodes > maxNodes {
				return nil, errTooComplex
			}
			e := &elem{space: t.Name.Space, name: t.Name.Local, attrs: t.Attr}
			top := stack[len(stack)-1]
			top.kids = append(top.kids, e)
			stack = append(stack, e)
		case xml.EndElement:
			flush()
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
		case xml.CharData:
			top := stack[len(stack)-1]
			if top.name == "t" || top.name == "instrText" || top.name == "delText" || top.space == nsDC || top.space == nsDCTerms || top.space == nsCP {
				if cur != top {
					flush()
					cur, buf = top, append(buf[:0], top.text...)
				}
				buf = append(buf, t...)
			}
		}
	}
	return root, nil
}

const (
	nsW       = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	nsDC      = "http://purl.org/dc/elements/1.1/"
	nsDCTerms = "http://purl.org/dc/terms/"
	nsCP      = "http://schemas.openxmlformats.org/package/2006/metadata/core-properties"
)

// attr returns an attribute by local name (Word attributes are namespaced
// w:val, r:id and so on; local names are unambiguous in practice).
func (e *elem) attr(name string) string {
	if e == nil {
		return ""
	}
	for _, a := range e.attrs {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

// attrNS returns an attribute whose namespace URI ends with suffix.
func (e *elem) attrNS(suffix, name string) string {
	if e == nil {
		return ""
	}
	for _, a := range e.attrs {
		if a.Name.Local == name && strings.HasSuffix(a.Name.Space, suffix) {
			return a.Value
		}
	}
	return ""
}

// child returns the first child with a local name.
func (e *elem) child(name string) *elem {
	if e == nil {
		return nil
	}
	for _, k := range e.kids {
		if k.name == name {
			return k
		}
	}
	return nil
}

// path follows a chain of child names.
func (e *elem) path(names ...string) *elem {
	for _, n := range names {
		e = e.child(n)
	}
	return e
}

// find returns the first descendant with a local name, depth first.
func (e *elem) find(name string) *elem {
	if e == nil {
		return nil
	}
	for _, k := range e.kids {
		if k.name == name {
			return k
		}
		if f := k.find(name); f != nil {
			return f
		}
	}
	return nil
}

// on reports a toggle property such as <w:b/> or <w:b w:val="0"/>; ok is
// false when the element is absent.
func on(e *elem) (v, ok bool) {
	if e == nil {
		return false, false
	}
	switch e.attr("val") {
	case "0", "false", "off", "none":
		return false, true
	}
	return true, true
}
