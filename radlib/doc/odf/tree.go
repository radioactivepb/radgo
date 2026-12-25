package odf

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"

	"git.radon.win/radon/radgo/radlib/doc/internal/opc"
)

// node is an XML element or, with name "", a text node.
type node struct {
	space, name string
	attrs       []xml.Attr
	kids        []*node
	text        string
}

var errTooComplex = errors.New("odf: XML nested too deeply or too large")

// errTooMany is errTooComplex for more nodes or attributes than allowed.
var errTooMany = fmt.Errorf("%w: too many nodes", errTooComplex)

// maxSpaceBudget bounds the total spaces a part's text:s elements expand to.
const maxSpaceBudget = 16 << 20

func parseTree(r io.Reader, maxNodes int) (*node, error) {
	t, _, err := parseTreeCount(r, maxNodes)
	return t, err
}

// parseTreeCount is parseTree also returning how many nodes it made, when
// it fails too.
func parseTreeCount(r io.Reader, maxNodes int) (*node, int, error) {
	d := xml.NewDecoder(opc.GuardXML(r))
	d.Strict = false
	root := &node{}
	stack := []*node{root}
	n, attrs := 0, 0
	budget := maxSpaceBudget // total spaces text:s elements may expand to
	for {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, n, err
		}
		top := stack[len(stack)-1]
		switch t := tok.(type) {
		case xml.StartElement:
			n++
			// Attributes are bounded too: they take as much memory as
			// elements. A formula cell has five, or six with a currency,
			// in two elements.
			attrs += len(t.Attr)
			if len(stack) > 512 {
				return nil, n, errTooComplex
			}
			if n > maxNodes || attrs > 3*maxNodes+1024 {
				return nil, n, errTooMany
			}
			e := &node{space: t.Name.Space, name: t.Name.Local, attrs: t.Attr}
			if e.is(nsText, "s") {
				if budget -= spaces(e); budget < 0 {
					return nil, n, errTooComplex
				}
			}
			top.kids = append(top.kids, e)
			stack = append(stack, e)
		case xml.EndElement:
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
		case xml.CharData:
			n++
			if n > maxNodes {
				return nil, n, errTooMany
			}
			top.kids = append(top.kids, &node{text: string(t)})
		}
	}
	return root, n, nil
}

const (
	nsOffice = "urn:oasis:names:tc:opendocument:xmlns:office:1.0"
	nsStyle  = "urn:oasis:names:tc:opendocument:xmlns:style:1.0"
	nsText   = "urn:oasis:names:tc:opendocument:xmlns:text:1.0"
	nsTable  = "urn:oasis:names:tc:opendocument:xmlns:table:1.0"
	nsDraw   = "urn:oasis:names:tc:opendocument:xmlns:drawing:1.0"
	nsFO     = "urn:oasis:names:tc:opendocument:xmlns:xsl-fo-compatible:1.0"
	nsXlink  = "http://www.w3.org/1999/xlink"
	nsDC     = "http://purl.org/dc/elements/1.1/"
	nsMeta   = "urn:oasis:names:tc:opendocument:xmlns:meta:1.0"
	nsSVG    = "urn:oasis:names:tc:opendocument:xmlns:svg-compatible:1.0"
)

func (e *node) is(space, name string) bool { return e != nil && e.space == space && e.name == name }

// attr returns the attribute in namespace space with the local name.
func (e *node) attr(space, name string) string {
	if e == nil {
		return ""
	}
	for _, a := range e.attrs {
		if a.Name.Local == name && (a.Name.Space == space || space == "") {
			return a.Value
		}
	}
	return ""
}

func (e *node) child(space, name string) *node {
	if e == nil {
		return nil
	}
	for _, k := range e.kids {
		if k.is(space, name) {
			return k
		}
	}
	return nil
}

func (e *node) path(steps ...string) *node {
	// steps alternate namespace, name
	for i := 0; i+1 < len(steps) && e != nil; i += 2 {
		e = e.child(steps[i], steps[i+1])
	}
	return e
}

// textContent returns all text below e, with text:s, text:tab and
// text:line-break expanded.
func (e *node) textContent() string {
	var b strings.Builder
	var walk func(*node)
	walk = func(n *node) {
		if n.name == "" {
			b.WriteString(n.text)
			return
		}
		if n.space == nsText {
			switch n.name {
			case "s":
				b.WriteString(strings.Repeat(" ", spaces(n)))
				return
			case "tab":
				b.WriteByte('\t')
				return
			case "line-break":
				b.WriteByte('\n')
				return
			case "note", "tracked-changes":
				return
			}
		}
		if n.is(nsOffice, "annotation") {
			return
		}
		for _, k := range n.kids {
			walk(k)
		}
	}
	walk(e)
	return b.String()
}

func spaces(n *node) int {
	c := 1
	if v := n.attr(nsText, "c"); v != "" {
		c = 0
		for _, ch := range v {
			if ch < '0' || ch > '9' {
				break
			}
			c = c*10 + int(ch-'0')
			if c > 1000 {
				break
			}
		}
	}
	return min(max(c, 1), 1000)
}
