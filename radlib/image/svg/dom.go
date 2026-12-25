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

// Namespaces used in SVG documents.
const (
	NS      = "http://www.w3.org/2000/svg"
	XLinkNS = "http://www.w3.org/1999/xlink"
	XMLNS   = "http://www.w3.org/XML/1998/namespace"
)

// An Element is an element of an SVG document as parsed, before
// styling and rendering. It implements selector.Element, so CSS
// selectors match it.
type Element struct {
	// Space is the namespace URI and Name the local name.
	Space, Name string
	Attr        []xml.Attr
	Children    []*Element
	parent      *Element
	index       int // position among the parent's element children
	// Text is the element's character data, with child elements' text
	// marked by their position in Content.
	Content []Content
	// sheets are the <?xml-stylesheet?> instructions in front of the root.
	sheets []string
}

// Content is one piece of an element's content in document order:
// text, or a child element.
type Content struct {
	Text  string
	Child *Element
}

// Attrib returns the value of the attribute with the given local name
// and namespace ("" for none).
func (e *Element) Attrib(space, name string) (string, bool) {
	for _, a := range e.Attr {
		if a.Name.Local == name && a.Name.Space == space {
			return a.Value, true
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
		for _, c := range e.Content {
			if c.Child != nil {
				walk(c.Child)
			} else {
				b.WriteString(c.Text)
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
func (e *Element) FirstChild() selector.Element {
	if len(e.Children) == 0 {
		return nil
	}
	return e.Children[0]
}

// PrevSibling returns the previous sibling element, or nil.
func (e *Element) PrevSibling() selector.Element {
	if e.parent == nil || e.index == 0 {
		return nil
	}
	return e.parent.Children[e.index-1]
}

// NextSibling returns the next sibling element, or nil.
func (e *Element) NextSibling() selector.Element {
	if e.parent == nil || e.index+1 >= len(e.parent.Children) {
		return nil
	}
	return e.parent.Children[e.index+1]
}

// LocalName returns the element's local name, such as "rect".
func (e *Element) LocalName() string { return e.Name }

// Namespace returns the element's namespace URL (NS for SVG elements).
func (e *Element) Namespace() string { return e.Space }

// EachAttr calls fn for each attribute until fn returns false.
func (e *Element) EachAttr(fn func(namespace, name, value string) bool) {
	for _, a := range e.Attr {
		if !fn(a.Name.Space, a.Name.Local, a.Value) {
			return
		}
	}
}

// IsEmpty reports whether the element has no child elements and no
// text, for the :empty selector.
func (e *Element) IsEmpty() bool {
	if len(e.Children) > 0 {
		return false
	}
	for _, c := range e.Content {
		if c.Text != "" {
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

// maxElements bounds the size of a parsed document.
const maxElements = 1 << 20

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
	data, err := io.ReadAll(io.LimitReader(r, 256<<20))
	if err != nil {
		return nil, err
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
			pel.Content = append(pel.Content, Content{Text: string(ptext)})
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
				return nil, errors.New("svg: too many elements")
			}
			e := &Element{Space: t.Name.Space, Name: t.Name.Local, Attr: cleanAttrs(t.Attr)}
			if len(stack) == 0 {
				if root != nil {
					continue
				}
				root = e
				root.sheets = sheets
			} else {
				p := stack[len(stack)-1]
				e.parent, e.index = p, len(p.Children)
				p.Children = append(p.Children, e)
				p.Content = append(p.Content, Content{Child: e})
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
func cleanAttrs(as []xml.Attr) []xml.Attr {
	out := as[:0:0]
	for _, a := range as {
		if a.Name.Space == "xmlns" || (a.Name.Space == "" && a.Name.Local == "xmlns") {
			continue
		}
		if a.Name.Space == "xml" {
			a.Name.Space = XMLNS
		}
		if a.Name.Space == "xlink" {
			a.Name.Space = XLinkNS
		}
		out = append(out, a)
	}
	return out
}

// fromHTML converts an svg element of a parsed HTML document (and its
// subtree) into elements.
func fromHTML(n *html.Node) *Element {
	var conv func(n *html.Node, parent *Element) *Element
	conv = func(n *html.Node, parent *Element) *Element {
		e := &Element{Space: n.Namespace, Name: n.Data, parent: parent}
		for _, a := range n.Attr {
			e.Attr = append(e.Attr, xml.Attr{Name: xml.Name{Space: a.Namespace, Local: a.Key}, Value: a.Val})
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			switch c.Type {
			case html.ElementNode:
				ch := conv(c, e)
				ch.index = len(e.Children)
				e.Children = append(e.Children, ch)
				e.Content = append(e.Content, Content{Child: ch})
			case html.TextNode:
				e.Content = append(e.Content, Content{Text: c.Data})
			}
		}
		return e
	}
	return conv(n, nil)
}

// ParseElement reads an SVG document into its element tree without
// resolving it, for callers that inspect or edit the source before
// passing it to Build.
func ParseElement(r io.Reader) (*Element, error) { return parseXML(r) }
