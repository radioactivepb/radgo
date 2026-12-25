package epub

import (
	"encoding/xml"
	"io"
	"strings"

	"git.radon.win/radon/radgo/radlib/text/textenc"
)

// charsetReader decodes XML in legacy encodings (ISO-8859-1 package
// documents turn up in old EPUB 2 files).
func charsetReader(label string, r io.Reader) (io.Reader, error) {
	e := textenc.Lookup(label)
	if e == nil {
		return r, nil // let encoding/xml report it
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	return strings.NewReader(e.DecodeString(data)), nil
}

// node is a small XML element tree for navigation documents.
type node struct {
	name  string // local name
	attrs []xml.Attr
	kids  []*node
	text  string // character data directly inside, for leaves
}

func (n *node) attr(local string) string {
	for _, a := range n.attrs {
		if a.Name.Local == local {
			return a.Value
		}
	}
	return ""
}

func parseTree(data []byte) (*node, error) {
	d := newDecoder(data)
	root := &node{}
	stack := []*node{root}
	for count := 0; ; count++ {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return root, err
		}
		if count > 1<<22 || len(stack) > 512 {
			return root, ErrTooLarge
		}
		top := stack[len(stack)-1]
		switch t := tok.(type) {
		case xml.StartElement:
			n := &node{name: strings.ToLower(t.Name.Local), attrs: t.Attr}
			top.kids = append(top.kids, n)
			stack = append(stack, n)
		case xml.EndElement:
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
		case xml.CharData:
			top.kids = append(top.kids, &node{text: string(t)})
		}
	}
	return root, nil
}

// textOf returns the collapsed text of an element.
func (n *node) textOf() string {
	var b strings.Builder
	var walk func(*node)
	walk = func(n *node) {
		if n.name == "" {
			b.WriteString(n.text)
		}
		for _, k := range n.kids {
			walk(k)
		}
	}
	walk(n)
	return strings.Join(strings.Fields(b.String()), " ")
}

func (n *node) find(f func(*node) bool) *node {
	if f(n) {
		return n
	}
	for _, k := range n.kids {
		if r := k.find(f); r != nil {
			return r
		}
	}
	return nil
}

// readTOC reads the table of contents. A missing or broken one is left
// empty; it returns an error only for one past a limit.
func (b *Book) readTOC() error {
	if nav := b.findNav(); nav != nil {
		if data, err := b.readRaw(nav.Path); err == nil {
			if err := b.check(data); err != nil {
				return err
			}
			if root, _ := parseTree(data); root != nil {
				n := root.find(func(n *node) bool {
					return n.name == "nav" && strings.Contains(" "+n.attr("type")+" ", " toc ")
				})
				if n == nil {
					n = root.find(func(n *node) bool { return n.name == "nav" })
				}
				if n != nil {
					if ol := n.find(func(n *node) bool { return n.name == "ol" || n.name == "ul" }); ol != nil {
						b.TOC = navList(ol, nav.Path, 0)
					}
				}
			}
		}
		if len(b.TOC) > 0 {
			return nil
		}
	}
	if b.ncxPath == "" {
		return nil
	}
	data, err := b.readRaw(b.ncxPath)
	if err != nil {
		return nil
	}
	if err := b.check(data); err != nil {
		return err
	}
	root, _ := parseTree(data)
	if root == nil {
		return nil
	}
	navMap := root.find(func(n *node) bool { return n.name == "navmap" })
	if navMap != nil {
		b.TOC = ncxPoints(navMap, b.ncxPath, 0)
	}
	return nil
}

func navList(ol *node, base string, depth int) []*TOCEntry {
	if depth > 64 {
		return nil
	}
	var out []*TOCEntry
	for _, li := range ol.kids {
		if li.name != "li" {
			continue
		}
		e := &TOCEntry{}
		for _, k := range li.kids {
			switch k.name {
			case "a":
				e.Title = k.textOf()
				if h := k.attr("href"); h != "" {
					e.Path, e.Fragment = resolve(base, h)
				}
			case "span":
				if e.Title == "" {
					e.Title = k.textOf()
				}
			case "ol", "ul":
				e.Children = navList(k, base, depth+1)
			}
		}
		if e.Title != "" || len(e.Children) > 0 {
			out = append(out, e)
		}
	}
	return out
}

func ncxPoints(parent *node, base string, depth int) []*TOCEntry {
	if depth > 64 {
		return nil
	}
	var out []*TOCEntry
	for _, np := range parent.kids {
		if np.name != "navpoint" {
			continue
		}
		e := &TOCEntry{}
		for _, k := range np.kids {
			switch k.name {
			case "navlabel":
				e.Title = k.textOf()
			case "content":
				if s := k.attr("src"); s != "" {
					e.Path, e.Fragment = resolve(base, s)
				}
			}
		}
		e.Children = ncxPoints(np, base, depth+1)
		out = append(out, e)
	}
	return out
}
