package yaml

import (
	"strings"
)

// Kind is the kind of a Node.
type Kind uint8

// The kinds of Node.
const (
	DocumentNode Kind = 1 + iota
	SequenceNode
	MappingNode
	ScalarNode
	AliasNode
)

// String returns the Kind as readable text.
func (k Kind) String() string {
	switch k {
	case DocumentNode:
		return "document"
	case SequenceNode:
		return "sequence"
	case MappingNode:
		return "mapping"
	case ScalarNode:
		return "scalar"
	case AliasNode:
		return "alias"
	}
	return "invalid"
}

// Node is a node of a YAML document tree, as Parse returns it and as
// Marshal accepts it.
//
// A DocumentNode has one child in Content. A MappingNode's Content holds
// keys and values in turn. An AliasNode's Alias points at the anchored
// node it refers to.
type Node struct {
	Kind  Kind
	Style ScalarStyle // for scalars
	Flow  bool        // for collections: written in flow style ([...], {...})

	// Tag is the node's tag. Tags in the YAML core namespace are written
	// short ("!!str", "!!int", "!!map"); others in full. After parsing,
	// untagged nodes carry the tag the core schema resolves them to.
	Tag string

	Value   string // scalar value; alias name for AliasNode
	Anchor  string
	Alias   *Node
	Content []*Node

	Line, Column int // 1-based start position, 0 if unknown

	explicitTag bool // Tag was written in the document
}

// Core schema tags.
const (
	nullTag      = "!!null"
	boolTag      = "!!bool"
	strTag       = "!!str"
	intTag       = "!!int"
	floatTag     = "!!float"
	timestampTag = "!!timestamp"
	seqTag       = "!!seq"
	mapTag       = "!!map"
	binaryTag    = "!!binary"
	mergeTag     = "!!merge"
)

const longTagPrefix = "tag:yaml.org,2002:"

func shortTag(t string) string {
	if strings.HasPrefix(t, longTagPrefix) {
		return "!!" + t[len(longTagPrefix):]
	}
	return t
}

func longTag(t string) string {
	if strings.HasPrefix(t, "!!") {
		return longTagPrefix + t[2:]
	}
	return t
}

// ShortTag returns the node's tag, resolving it from the value for
// untagged scalars.
func (n *Node) ShortTag() string {
	if n.Tag != "" && n.Tag != "!" {
		return shortTag(n.Tag)
	}
	switch n.Kind {
	case MappingNode:
		return mapTag
	case SequenceNode:
		return seqTag
	case ScalarNode:
		if n.Tag == "!" || n.Style != PlainStyle && n.Style != AnyStyle {
			return strTag
		}
		tag, _ := resolve(n.Value)
		return tag
	case AliasNode:
		if n.Alias != nil {
			return n.Alias.ShortTag()
		}
	}
	return ""
}

// IsZero reports whether n is the zero Node.
func (n *Node) IsZero() bool {
	return n.Kind == 0 && n.Style == 0 && !n.Flow && n.Tag == "" && n.Value == "" &&
		n.Anchor == "" && n.Alias == nil && n.Content == nil && n.Line == 0 && n.Column == 0
}

// composer builds node trees from parser events.
type composer struct {
	p       *parser
	anchors map[string]*Node
	ev      event
	nodes   int
}

func (c *composer) next() event {
	c.ev = c.p.next()
	return c.ev
}

// document composes the next document, or returns nil at the stream end.
func (c *composer) document() *Node {
	e := c.ev
	if e.typ == eStreamStart {
		e = c.next()
	}
	if e.typ == eStreamEnd || e.typ == eNone {
		return nil
	}
	if e.typ != eDocumentStart {
		c.p.fail(e.start, "expected document start")
	}
	c.anchors = map[string]*Node{}
	doc := &Node{Kind: DocumentNode, Line: e.start.Line + 1, Column: e.start.Column + 1}
	c.next()
	doc.Content = []*Node{c.node()}
	if c.ev.typ != eDocumentEnd {
		c.p.fail(c.ev.start, "expected document end")
	}
	c.next()
	return doc
}

func (c *composer) node() *Node {
	e := c.ev
	c.nodes++
	n := &Node{Line: e.start.Line + 1, Column: e.start.Column + 1, Anchor: e.anchor}
	if e.tag != "" {
		n.Tag = shortTag(e.tag)
		n.explicitTag = true
	}
	switch e.typ {
	case eAlias:
		n.Kind = AliasNode
		n.Value = e.anchor
		n.Anchor = ""
		target, ok := c.anchors[e.anchor]
		if !ok {
			c.p.fail(e.start, "unknown anchor '"+e.anchor+"' referenced")
		}
		n.Alias = target
		c.next()
		return n
	case eScalar:
		n.Kind = ScalarNode
		n.Value = e.value
		n.Style = e.style
		if n.Tag == "" {
			n.Tag = n.ShortTag()
		} else if n.Tag == "!" {
			n.Tag = strTag
		}
		c.register(n)
		c.next()
		return n
	case eSequenceStart:
		n.Kind = SequenceNode
		n.Flow = e.flow
		if n.Tag == "" || n.Tag == "!" {
			n.Tag = seqTag
		}
		c.register(n)
		c.next()
		for c.ev.typ != eSequenceEnd {
			n.Content = append(n.Content, c.node())
		}
		c.next()
		return n
	case eMappingStart:
		n.Kind = MappingNode
		n.Flow = e.flow
		if n.Tag == "" || n.Tag == "!" {
			n.Tag = mapTag
		}
		c.register(n)
		c.next()
		for c.ev.typ != eMappingEnd {
			n.Content = append(n.Content, c.node(), c.node())
		}
		c.next()
		return n
	}
	c.p.fail(e.start, "unexpected event")
	return nil
}

func (c *composer) register(n *Node) {
	if n.Anchor != "" {
		c.anchors[n.Anchor] = n
	}
}

// Parse parses all documents of a YAML stream into DocumentNodes.
func Parse(data []byte) (docs []*Node, err error) {
	rs, err := decodeInput(data)
	if err != nil {
		return nil, err
	}
	c := &composer{p: newParser(rs)}
	defer func() {
		if r := recover(); r != nil {
			se, ok := r.(*SyntaxError)
			if !ok {
				panic(r)
			}
			docs, err = nil, se
		}
	}()
	c.next()
	for {
		d := c.document()
		if d == nil {
			return docs, nil
		}
		docs = append(docs, d)
	}
}
