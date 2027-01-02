package dlna

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
)

// Limits of one XML document from the network.
const (
	maxDepth = 32
	maxNodes = 100_000
	maxAttrs = 64
)

// node is an element of a parsed document. Names are without their namespace
// prefixes, which devices choose freely and now and then wrongly.
type node struct {
	name string
	attr []xml.Attr
	text []byte
	kids []*node
}

// parseXML reads a document into a tree. Entities that a document declares
// itself are not known to encoding/xml, so nothing grows when read.
func parseXML(data []byte) (*node, error) {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	data = bytes.ToValidUTF8(data, []byte("\uFFFD"))
	// Titles from file names can have control characters, which XML forbids
	// and which would lose the whole list.
	data = bytes.Map(func(r rune) rune {
		if r < 0x20 && r != '\t' && r != '\n' && r != '\r' {
			return ' '
		}
		return r
	}, data)
	d := xml.NewDecoder(bytes.NewReader(data))
	d.CharsetReader = func(charset string, r io.Reader) (io.Reader, error) {
		switch strings.ToLower(charset) {
		case "utf8", "us-ascii", "iso-8859-1": // in practice all are UTF-8 or ASCII
			return r, nil
		}
		return nil, fmt.Errorf("unknown character set %q", charset)
	}
	root := &node{}
	stack := []*node{root}
	nodes := 0
	for {
		t, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("dlna: XML: %w", err)
		}
		switch t := t.(type) {
		case xml.StartElement:
			nodes++
			if nodes > maxNodes || len(stack) > maxDepth || len(t.Attr) > maxAttrs {
				return nil, fmt.Errorf("%w: XML of too many or too deep elements", ErrTooLarge)
			}
			n := &node{name: t.Name.Local, attr: t.Attr}
			up := stack[len(stack)-1]
			up.kids = append(up.kids, n)
			stack = append(stack, n)
		case xml.EndElement:
			stack = stack[:len(stack)-1]
		case xml.CharData:
			n := stack[len(stack)-1]
			n.text = append(n.text, t...)
		}
	}
	if len(stack) != 1 || len(root.kids) == 0 {
		return nil, errors.New("dlna: XML: no document")
	}
	return root.kids[0], nil
}

// child returns the first element of that name in n, or nil.
func (n *node) child(name string) *node {
	if n == nil {
		return nil
	}
	for _, k := range n.kids {
		if k.name == name {
			return k
		}
	}
	return nil
}

// value returns the text of the first element of that name in n.
func (n *node) value(name string) string {
	if k := n.child(name); k != nil {
		return strings.TrimSpace(string(k.text))
	}
	return ""
}

// at returns the value of an attribute.
func (n *node) at(name string) string {
	for _, a := range n.attr {
		if a.Name.Local == name && a.Name.Space != "xmlns" {
			return a.Value
		}
	}
	return ""
}

// escape writes s as XML text. It uses the five names that XML has, and not
// numbers for the quotes as xml.EscapeText does: MiniDLNA reads only those in a
// search.
func escape(s string) string {
	return escaper.Replace(strings.Map(func(r rune) rune {
		if r < 0x20 && r != '\t' && r != '\n' && r != '\r' || r == 0xfffe || r == 0xffff {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, "\uFFFD")))
}

var escaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;", "\r", "&#13;")
