package svg

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"regexp"
	"strings"

	"git.radon.win/radon/radgo/radlib/web/css/selector"
	"git.radon.win/radon/radgo/radlib/web/html"
)

// Namespaces used in SVG documents, with the names that package web/html
// has for them.
const (
	NS      = "http://www.w3.org/2000/svg"
	XLinkNS = "http://www.w3.org/1999/xlink"
	XMLNS   = "http://www.w3.org/XML/1998/namespace" // of xml:lang and xml:space
)

// An Element is an element of an SVG document as parsed, before
// styling and rendering. It implements selector.Element, so CSS
// selectors match it.
//
// Its methods edit it: attributes with SetAttrib and RemoveAttrib, what it
// holds with AppendChild, InsertBefore, RemoveChild, AppendText and SetText.
// A new element is &Element{Space: NS, Name: "rect"}. Build only reads the
// tree, and a Document doesn't change with it: build it again after an edit.
// Several goroutines may read a tree or build it at a time, as long as none
// edits it.
//
// Experimental: how elements are edited may still change.
type Element struct {
	// Space is the namespace URI and Name the local name.
	Space, Name string

	attrs       []attribute
	first, last *item // the children, and the text between them
	children    int   // how many there are
	parent      *Element
	at          item // the element's place in its parent
	// sheets are the <?xml-stylesheet?> instructions in front of the root.
	sheets []string
}

type attribute struct{ space, name, value string }

// An item is a piece of what an element holds, in a linked list.
type item struct {
	text       string
	child      *Element
	prev, next *item
}

// Content is one piece of an element's content in document order:
// text, or a child element.
//
// Experimental: how elements are edited may still change.
type Content struct {
	Text  string
	Child *Element
}

// Attrib returns the value of the attribute with the given local name
// and namespace ("" for none).
func (e *Element) Attrib(space, name string) (string, bool) {
	for i := range e.attrs {
		if a := &e.attrs[i]; a.name == name && a.space == space {
			return a.value, true
		}
	}
	return "", false
}

// attr returns an unnamespaced attribute.
func (e *Element) attr(name string) (string, bool) { return e.Attrib("", name) }

// ParentElement returns the parent element, or nil.
func (e *Element) ParentElement() *Element { return e.parent }

// ID returns the id attribute.
func (e *Element) ID() string {
	v, _ := e.attr("id")
	return v
}

// href returns the href or xlink:href attribute.
func (e *Element) href() (string, bool) {
	if v, ok := e.attr("href"); ok {
		return v, true
	}
	return e.Attrib(XLinkNS, "href")
}

// is reports whether e is an SVG element with one of the names.
func (e *Element) is(names ...string) bool {
	if e == nil || e.Space != NS {
		return false
	}
	for _, n := range names {
		if e.Name == n {
			return true
		}
	}
	return false
}

// TextContent returns the concatenated text of the element and its
// descendants.
func (e *Element) TextContent() string {
	var b strings.Builder
	var walk func(*Element)
	walk = func(e *Element) {
		for it := e.first; it != nil; it = it.next {
			if it.child != nil {
				walk(it.child)
			} else {
				b.WriteString(it.text)
			}
		}
	}
	walk(e)
	return b.String()
}

// Element implements selector.Element, so the cascade can match it.

// Parent returns the parent element, or nil at the root.
func (e *Element) Parent() selector.Element {
	if e.parent == nil {
		return nil
	}
	return e.parent
}

// FirstChild returns the first child element, or nil.
func (e *Element) FirstChild() selector.Element { return asSelector(childFrom(e.first)) }

// PrevSibling returns the previous sibling element, or nil.
func (e *Element) PrevSibling() selector.Element { return asSelector(e.prevElement()) }

// NextSibling returns the next sibling element, or nil.
func (e *Element) NextSibling() selector.Element { return asSelector(e.nextElement()) }

func asSelector(e *Element) selector.Element {
	if e == nil {
		return nil
	}
	return e
}

// childFrom returns the first element from it on, or nil.
func childFrom(it *item) *Element {
	for it != nil && it.child == nil {
		it = it.next
	}
	if it == nil {
		return nil
	}
	return it.child
}

func (e *Element) nextElement() *Element { return childFrom(e.at.next) }

func (e *Element) prevElement() *Element {
	it := e.at.prev
	for it != nil && it.child == nil {
		it = it.prev
	}
	if it == nil {
		return nil
	}
	return it.child
}

// LocalName returns the element's local name, such as "rect".
func (e *Element) LocalName() string { return e.Name }

// Namespace returns the element's namespace URL (NS for SVG elements).
func (e *Element) Namespace() string { return e.Space }

// EachAttr calls fn for each attribute until fn returns false.
func (e *Element) EachAttr(fn func(namespace, name, value string) bool) {
	for _, a := range e.attrs {
		if !fn(a.space, a.name, a.value) {
			return
		}
	}
}

// IsEmpty reports whether the element has no child elements and no
// text, for the :empty selector.
func (e *Element) IsEmpty() bool {
	for it := e.first; it != nil; it = it.next {
		if it.child != nil || it.text != "" {
			return false
		}
	}
	return true
}

// ErrNotSVG reports a document whose root is not an SVG svg element.
var ErrNotSVG = errors.New("svg: root element is not <svg>")

// ErrEntityExpansion reports a document whose internal DTD entities
// expand past 16 MB (an "XML bomb").
var ErrEntityExpansion = errors.New("svg: entity expansion too large")

// ErrTooLarge reports a document of more than 256 MB or 2^20 elements.
var ErrTooLarge = errors.New("svg: document too large")

// The largest document that is parsed, in bytes and in elements.
const (
	maxBytes    = 256 << 20
	maxElements = 1 << 20
)

// entityDecl matches internal DTD entity declarations.
var entityDecl = regexp.MustCompile(`<!ENTITY\s+([A-Za-z_:][-A-Za-z0-9._:]*)\s+(?:"([^"]*)"|'([^']*)')\s*>`)

// maxEntityExpansion bounds the size of a document after expanding
// internal DTD entities.
const maxEntityExpansion = 16 << 20

// doctype returns the document's DOCTYPE declaration and the offset in data
// of what follows it, or nil if there is none before the root element. It
// reads data with the decoder that parseXML uses, so that both agree on
// where the declaration starts and ends.
func doctype(data []byte) (decl []byte, end int) {
	d := newDecoder(data)
	for {
		tok, err := d.RawToken()
		if err != nil {
			return nil, 0
		}
		switch t := tok.(type) {
		case xml.StartElement:
			return nil, 0
		case xml.Directive:
			if bytes.HasPrefix(t, []byte("DOCTYPE")) {
				return t, int(d.InputOffset())
			}
		}
	}
}

func newDecoder(data []byte) *xml.Decoder {
	d := xml.NewDecoder(bytes.NewReader(data))
	d.Strict = false
	d.AutoClose = xml.HTMLAutoClose
	d.Entity = xml.HTMLEntity
	return d
}

// expandEntities replaces references to entities declared in the
// document's internal DTD subset with their text, which may contain
// markup (encoding/xml would only insert it as character data). It is the
// only place that expands them, so its limit holds for every document; a
// reference it leaves (one nested too deep) stays as written.
func expandEntities(data []byte) ([]byte, error) {
	decl, end := doctype(data)
	ents := map[string]string{}
	for _, m := range entityDecl.FindAllSubmatch(decl, -1) {
		v := string(m[2])
		if len(m[3]) > 0 {
			v = string(m[3])
		}
		ents[string(m[1])] = v
	}
	if len(ents) == 0 {
		return data, nil
	}
	head := data[:end]
	body := string(data[end:])
	for round := 0; round < 8 && strings.Contains(body, "&"); round++ {
		changed := false
		var b strings.Builder
		for {
			j := strings.IndexByte(body, '&')
			if j < 0 {
				b.WriteString(body)
				break
			}
			k := strings.IndexByte(body[j:], ';')
			if k < 0 {
				b.WriteString(body)
				break
			}
			if v, ok := ents[body[j+1:j+k]]; ok {
				b.WriteString(body[:j])
				b.WriteString(v)
				changed = true
			} else {
				b.WriteString(body[:j+k+1])
			}
			body = body[j+k+1:]
			if b.Len() > maxEntityExpansion {
				return nil, ErrEntityExpansion
			}
		}
		body = b.String()
		if !changed {
			break
		}
	}
	return append(append([]byte{}, head...), body...), nil
}

// parseXML parses an SVG (XML) document into elements.
func parseXML(r io.Reader) (*Element, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxBytes {
		return nil, ErrTooLarge
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	if data, err = expandEntities(data); err != nil {
		return nil, err
	}
	d := newDecoder(data)
	var root *Element
	var stack []*Element
	var sheets []string
	count := 0
	// Adjacent character data tokens (split by comments or CDATA) are
	// gathered in ptext and stored once, so the cost stays linear.
	var pel *Element
	var ptext []byte
	flush := func() {
		if pel != nil {
			pel.AppendText(string(ptext))
			pel, ptext = nil, nil
		}
	}
	for {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			if root != nil {
				break // keep what parsed, as browsers render up to the error
			}
			return nil, err
		}
		switch t := tok.(type) {
		case xml.ProcInst:
			if t.Target == "xml-stylesheet" && root == nil {
				sheets = append(sheets, string(t.Inst))
			}
		case xml.StartElement:
			flush()
			count++
			if count > maxElements {
				return nil, ErrTooLarge
			}
			e := &Element{Space: t.Name.Space, Name: t.Name.Local, attrs: cleanAttrs(t.Attr)}
			if len(stack) == 0 {
				if root != nil {
					continue
				}
				root = e
				root.sheets = sheets
			} else {
				stack[len(stack)-1].AppendChild(e)
			}
			stack = append(stack, e)
		case xml.EndElement:
			flush()
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		case xml.CharData:
			if len(stack) > 0 {
				pel = stack[len(stack)-1]
				ptext = append(ptext, t...)
			}
		}
	}
	flush()
	if root == nil {
		return nil, ErrNotSVG
	}
	return root, nil
}

// cleanAttrs drops namespace declarations and resolves the xml prefix.
func cleanAttrs(as []xml.Attr) []attribute {
	var out []attribute
	for _, a := range as {
		space := a.Name.Space
		switch {
		case space == "xmlns" || space == "" && a.Name.Local == "xmlns":
			continue
		case space == "xml":
			space = XMLNS
		case space == "xlink":
			space = XLinkNS
		}
		if out == nil {
			out = make([]attribute, 0, len(as))
		}
		out = append(out, attribute{space, a.Name.Local, a.Value})
	}
	return out
}

// fromHTML converts an svg element of a parsed HTML document (and its
// subtree) into elements, and notes their nodes unless nodes is nil.
func fromHTML(n *html.Node, nodes map[*Element]*html.Node) *Element {
	var conv func(n *html.Node) *Element
	conv = func(n *html.Node) *Element {
		e := &Element{Space: n.Namespace, Name: n.Data}
		if nodes != nil {
			nodes[e] = n
		}
		for _, a := range n.Attr {
			e.attrs = append(e.attrs, attribute{a.Namespace, a.Key, a.Val})
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			switch c.Type {
			case html.ElementNode:
				e.AppendChild(conv(c))
			case html.TextNode:
				e.AppendText(c.Data)
			}
		}
		return e
	}
	return conv(n)
}

// ParseElement reads an SVG document into its element tree without
// resolving it, for callers that inspect or edit the source before
// passing it to Build. Comments, processing instructions and namespace
// declarations are left out. The root can be any element; Build checks that
// it is an <svg>. As in Parse, what comes before an error is kept.
//
// Experimental: how elements are edited may still change.
func ParseElement(r io.Reader) (*Element, error) { return parseXML(r) }
