package docx

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"

	"git.radon.win/radon/radgo/radlib/doc/internal/opc"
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

// errTooMany is errTooComplex for more nodes or attributes than allowed.
var errTooMany = fmt.Errorf("%w: too many nodes", errTooComplex)

// parseTree reads an XML document into a tree, bounded in depth, node
// count and attributes: three times the nodes (a plain paragraph with
// Word's revision IDs has eight in three elements), and a little for a small
// budget's namespace declarations.
func parseTree(r io.Reader, maxNodes int) (*elem, error) {
	t, _, err := parseTreeCount(r, maxNodes)
	return t, err
}

// parseTreeCount is parseTree also returning how many nodes it made, when
// it fails too.
func parseTreeCount(r io.Reader, maxNodes int) (_ *elem, nodes int, _ error) {
	d := xml.NewDecoder(opc.GuardXML(r))
	d.Strict = false
	root := &elem{}
	// Each open element keeps its own text buffer, set as elem.text once
	// at its end tag: text that resumes after a child element is appended,
	// never copied again (issue #409), and text split into many tokens
	// (comments, CDATA) stays linear.
	type frame struct {
		e    *elem
		text []byte
	}
	stack := []frame{{e: root}}
	attrs := 0
	pop := func() {
		f := &stack[len(stack)-1]
		if len(f.text) > 0 {
			f.e.text = string(f.text)
		}
		stack = stack[:len(stack)-1]
	}
	for {
		tok, err := d.Token()
		if err == io.EOF {
			for len(stack) > 1 {
				pop()
			}
			break
		}
		if err != nil {
			return nil, nodes, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			nodes++
			attrs += len(t.Attr)
			if len(stack) > 256 {
				return nil, nodes, errTooComplex
			}
			if nodes > maxNodes || attrs > 3*maxNodes+1024 {
				return nil, nodes, errTooMany
			}
			e := &elem{space: t.Name.Space, name: t.Name.Local, attrs: t.Attr}
			top := stack[len(stack)-1].e
			top.kids = append(top.kids, e)
			stack = append(stack, frame{e: e})
		case xml.EndElement:
			if len(stack) > 1 {
				pop()
			}
		case xml.CharData:
			f := &stack[len(stack)-1]
			if top := f.e; top.name == "t" || top.name == "instrText" || top.name == "delText" || (top.name == "posOffset" || top.name == "align") && (top.space == nsWP || top.space == nsWPStrict) || top.space == nsDC || top.space == nsDCTerms || top.space == nsCP {
				f.text = append(f.text, t...)
			}
		}
	}
	return root, nodes, nil
}

const (
	nsW  = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	nsDC = "http://purl.org/dc/elements/1.1/"
	nsWP = "http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing"
	// nsWPStrict is nsWP in Strict Open XML files.
	nsWPStrict = "http://purl.oclc.org/ooxml/drawingml/wordprocessingDrawing"
	nsDCTerms  = "http://purl.org/dc/terms/"
	nsCP       = "http://schemas.openxmlformats.org/package/2006/metadata/core-properties"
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

// children returns e's children, none for a nil e.
func (e *elem) children() []*elem {
	if e == nil {
		return nil
	}
	return e.kids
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

// findOutsideBoxes is find without looking into text box content.
func (e *elem) findOutsideBoxes(name string) *elem {
	if e == nil {
		return nil
	}
	for _, k := range e.kids {
		if k.name == name {
			return k
		}
		if k.name == "txbxContent" {
			continue
		}
		if f := k.findOutsideBoxes(name); f != nil {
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
