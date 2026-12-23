package fontconfig

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
)

// node is one element of a configuration file.
type node struct {
	name string
	attr []xml.Attr
	kids []*node
	text strings.Builder // character data directly inside the element
	line int
}

func (n *node) get(attr string) string {
	for _, a := range n.attr {
		if a.Name.Space == "" && a.Name.Local == attr {
			return a.Value
		}
	}
	return ""
}

// value returns the element's text with surrounding white space removed.
func (n *node) value() string { return strings.TrimSpace(n.text.String()) }

// parseXML reads a whole file into a tree. encoding/xml expands only the
// five predefined entities and numeric references (never external ones).
// The tree is not bounded by the file size: an element of four bytes
// ("<a/>") becomes a node of a few hundred, and its Skipped line more.
// So *nelems counts the elements read, summed over a Load, and past
// maxElements parsing stops with ErrTooLarge; nesting stops at
// maxNesting.
func parseXML(data []byte, nelems *int) (*node, error) {
	d := xml.NewDecoder(bytes.NewReader(data))
	d.Strict = true
	var root *node
	var stack []*node
	for {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrSyntax, err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if len(stack) >= maxNesting {
				return nil, fmt.Errorf("%w: elements nested over %d deep", ErrTooLarge, maxNesting)
			}
			if *nelems++; *nelems > maxElements {
				return nil, fmt.Errorf("%w: over %d elements", ErrTooLarge, maxElements)
			}
			line, _ := d.InputPos()
			n := &node{name: t.Name.Local, attr: t.Attr, line: line}
			if len(stack) == 0 {
				if root != nil {
					return nil, fmt.Errorf("%w: more than one root element", ErrSyntax)
				}
				root = n
			} else {
				p := stack[len(stack)-1]
				p.kids = append(p.kids, n)
			}
			stack = append(stack, n)
		case xml.EndElement:
			stack = stack[:len(stack)-1]
		case xml.CharData:
			if len(stack) > 0 {
				stack[len(stack)-1].text.Write(t)
			}
		}
	}
	if root == nil {
		return nil, errors.Join(ErrSyntax, errors.New("no root element"))
	}
	if root.name != "fontconfig" {
		return nil, fmt.Errorf("%w: root element is <%s>, not <fontconfig>", ErrSyntax, root.name)
	}
	return root, nil
}
