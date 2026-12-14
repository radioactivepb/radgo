package markdown

// Kind is the type of a Node.
type Kind uint8

// Block kinds.
const (
	Document Kind = iota
	BlockQuote
	List
	Item
	CodeBlock
	HTMLBlock
	Paragraph
	Heading
	ThematicBreak
	Table              // GFM
	TableRow           // GFM; the first row of a table is its header
	TableCell          // GFM
	FootnoteDefinition // GFM

	// Inline kinds.
	Text
	SoftBreak
	LineBreak
	Code
	HTMLInline
	Emph
	Strong
	Link
	Image
	Strikethrough     // GFM
	FootnoteReference // GFM
)

var kindNames = [...]string{
	"document", "block_quote", "list", "item", "code_block", "html_block", "paragraph",
	"heading", "thematic_break", "table", "table_row", "table_cell", "footnote_definition",
	"text", "softbreak", "linebreak", "code", "html_inline", "emph", "strong", "link",
	"image", "strikethrough", "footnote_reference",
}

// String returns the kind's name in snake case, as cmark's XML uses ("block_quote").
func (k Kind) String() string {
	if int(k) < len(kindNames) {
		return kindNames[k]
	}
	return "unknown"
}

// IsBlock reports whether nodes of this kind are blocks.
func (k Kind) IsBlock() bool { return k <= FootnoteDefinition }

// Align is a table column alignment.
type Align uint8

// Table column alignments.
const (
	AlignNone Align = iota
	AlignLeft
	AlignCenter
	AlignRight
)

// ListData describes a list or list item.
type ListData struct {
	Ordered    bool
	Start      int  // ordered lists: the first number
	Delimiter  byte // ordered lists: '.' or ')'
	BulletChar byte // bullet lists: '-', '+' or '*'
	Tight      bool // no blank lines between items or their blocks

	padding   int
	markerOff int
}

// Node is an element of a parsed document. Nodes form a tree through the
// Parent, FirstChild, LastChild, Prev and Next links.
type Node struct {
	Kind                  Kind
	Parent, Prev, Next    *Node
	FirstChild, LastChild *Node

	// Literal is the content of Text, Code, HTMLInline, HTMLBlock and
	// CodeBlock nodes.
	Literal string
	// Level is the level of a Heading (1-6).
	Level int
	// Setext reports a heading written with an underline.
	Setext bool
	// Info is the info string of a fenced CodeBlock ("go" in ```go).
	Info string
	// Fenced reports a fenced CodeBlock.
	Fenced bool
	// Destination and Title belong to Links and Images.
	Destination, Title string
	// List holds the details of List and Item nodes.
	List *ListData
	// Task and Checked describe a GFM task list Item ("- [x] done").
	Task, Checked bool
	// Align holds the column alignments of a Table, and the alignment of
	// a TableCell.
	Align []Align
	// Label is the label of a FootnoteDefinition or FootnoteReference;
	// Index numbers footnotes from 1 in order of first reference.
	Label string
	Index int
	// RefIndex numbers the references to one footnote, from 1.
	RefIndex int

	// Start and End are byte offsets of the node in the source: blocks
	// span whole lines (End excludes the final newline); inlines span
	// their markup, delimiters included. Nodes made by the parser
	// without source text (a footnote's back reference) have End <= Start.
	Start, End int
	// Line is the 1-based source line where the node starts.
	Line int

	// Parser state.
	open            bool
	lastLineBlank   bool
	lastLineChecked bool
	// blankRun is, for a List or FootnoteDefinition, 1 + the parser's
	// unlinks (mod 2^32) when the last line that reached it was blank,
	// else 0. As an int32 here it fills padding on 64-bit systems.
	blankRun      int32
	content       []byte
	contentMap    []span // content offset -> source offset
	fenceChar     byte
	fenceLength   int
	fenceOffset   int
	htmlBlockType int
	cellText      string
	literal       bool // a Paragraph cut at the node budget: its content is one plain Text
	// textMap is, for a Text during the inline phase, 1 + the index of
	// its litMap in blockParser.maps, or 0 for none. It fills padding
	// after literal on 64-bit systems.
	textMap int32
}

// span maps content bytes [at, at+len) to source offset src.
type span struct{ at, src int }

// AppendChild adds child as the last child of n.
func (n *Node) AppendChild(child *Node) {
	child.unlink()
	child.Parent = n
	if n.LastChild != nil {
		n.LastChild.Next = child
		child.Prev = n.LastChild
		n.LastChild = child
	} else {
		n.FirstChild, n.LastChild = child, child
	}
}

// InsertBefore inserts sibling before n.
func (n *Node) InsertBefore(sibling *Node) {
	sibling.unlink()
	sibling.Prev = n.Prev
	if sibling.Prev != nil {
		sibling.Prev.Next = sibling
	}
	sibling.Next = n
	n.Prev = sibling
	sibling.Parent = n.Parent
	if sibling.Prev == nil && sibling.Parent != nil {
		sibling.Parent.FirstChild = sibling
	}
}

// InsertAfter inserts sibling after n.
func (n *Node) InsertAfter(sibling *Node) {
	sibling.unlink()
	sibling.Next = n.Next
	if sibling.Next != nil {
		sibling.Next.Prev = sibling
	}
	sibling.Prev = n
	n.Next = sibling
	sibling.Parent = n.Parent
	if sibling.Next == nil && sibling.Parent != nil {
		sibling.Parent.LastChild = sibling
	}
}

// Unlink removes n from its parent.
func (n *Node) Unlink() { n.unlink() }

func (n *Node) unlink() {
	if n.Prev != nil {
		n.Prev.Next = n.Next
	} else if n.Parent != nil {
		n.Parent.FirstChild = n.Next
	}
	if n.Next != nil {
		n.Next.Prev = n.Prev
	} else if n.Parent != nil {
		n.Parent.LastChild = n.Prev
	}
	n.Parent, n.Next, n.Prev = nil, nil, nil
}

// Walk calls fn for n and every descendant in document order: entering
// is true on the way down and false on the way back up (for nodes that
// can have children). Returning false from fn on entering skips the
// node's children.
func (n *Node) Walk(fn func(n *Node, entering bool) bool) {
	cur := n
	entering := true
	for cur != nil {
		if entering {
			descend := fn(cur, true)
			if descend && cur.FirstChild != nil {
				cur = cur.FirstChild
				continue
			}
			if cur.canHaveChildren() {
				fn(cur, false)
			}
		} else {
			fn(cur, false)
		}
		if cur == n {
			return
		}
		if cur.Next != nil {
			cur, entering = cur.Next, true
		} else {
			cur, entering = cur.Parent, false
		}
	}
}

func (n *Node) canHaveChildren() bool {
	switch n.Kind {
	case CodeBlock, HTMLBlock, ThematicBreak, Text, SoftBreak, LineBreak, Code, HTMLInline, FootnoteReference:
		return false
	}
	return true
}

// Text returns the plain text of n and its descendants: the literal
// content of text and code, with breaks as newlines or spaces.
func (n *Node) Text() string {
	var b []byte
	n.Walk(func(c *Node, entering bool) bool {
		if !entering {
			if c == n {
				return true
			}
			if c.Kind.IsBlock() && c.Kind != Document && c.Next != nil && c.Kind != TableCell {
				b = append(b, '\n')
			} else if c.Kind == TableCell && c.Next != nil {
				b = append(b, '\t')
			}
			return true
		}
		switch c.Kind {
		case Text, Code, CodeBlock:
			b = append(b, c.Literal...)
		case SoftBreak:
			b = append(b, ' ')
		case LineBreak:
			b = append(b, '\n')
		}
		return true
	})
	return string(b)
}
