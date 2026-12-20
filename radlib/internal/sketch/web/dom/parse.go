package dom

import (
	"io"

	"git.radon.win/radon/radlib-go/v2/web/html"
)

// ParseOptions configure HTML parsing into a [Document].
type ParseOptions struct {
	// Scripting enables the scripting flag (noscript is raw text, and
	// script elements are prepared). The zero value parses with
	// scripting disabled, which is what a document gets when no script
	// will run (Stage 1: noscript content renders).
	Scripting bool
	// Encoding is the transport-layer charset (Content-Type), or "" to
	// sniff (BOM, then <meta> prescan of the first 1024 bytes, then
	// windows-1252), as html.Parser.Encoding.
	Encoding string
	// IframeSrcdoc marks an iframe srcdoc document (never quirks).
	IframeSrcdoc bool
}

// ParseHTML parses a complete HTML document from r into doc, which must
// be an empty HTML document. It sets the quirks mode and character set.
// On [ErrQuotaExceeded] the partial document is kept (see [Limits]);
// read errors from r are returned as they are.
//
// Until web/html gains the tree-builder sink (DESIGN.md "Parser
// integration"), ParseHTML parses with html.Parser and converts the
// result with [FromHTML]; the output is the same. After that it runs an
// [HTMLParser] to completion.
func ParseHTML(doc *Document, r io.Reader, o ParseOptions) error { panic("unimplemented") }

// ParseFragment runs the HTML fragment parsing algorithm with context
// as the context element and returns the nodes in a new fragment owned
// by context's node document (innerHTML, insertAdjacentHTML,
// createContextualFragment).
func ParseFragment(context *Element, markup string, o ParseOptions) (*DocumentFragment, error) {
	panic("unimplemented")
}

// FromHTML converts a web/html tree (a Document node, a fragment or a
// single node with its descendants) into new nodes owned by doc and
// returns the root of the copy. A DocumentNode becomes a
// DocumentFragment unless doc is empty, in which case its children are
// appended to doc and doc's mode is taken from it. Template contents
// become template contents owned by doc's template contents owner. The
// walk is iterative. Errors: [ErrQuotaExceeded] past doc's limits (the
// partial copy is returned).
//
// It is the Stage 1 bridge and a tool for callers that already hold an
// html.Node tree; the browser's loading path is [HTMLParser].
func FromHTML(doc *Document, n *html.Node) (*Node, error) { panic("unimplemented") }

// ParseStatus is the state an [HTMLParser] stopped in.
type ParseStatus uint8

// Parser states.
const (
	// NeedInput: all written input is consumed; Write more or Close.
	NeedInput ParseStatus = iota + 1
	// Yielded: the token budget of this Run was used up; run event-loop
	// tasks (and render, for progressive display), then Run again.
	Yielded
	// PausedForScript: a parser-blocking script must run (or finish
	// loading) before parsing continues; see PendingScript.
	PausedForScript
	// EncodingChanged: a <meta charset> named a different encoding after
	// the tentative one was used; the loader restarts parsing from the
	// original bytes with [HTMLParser.Restart] (HTML "change the
	// encoding").
	EncodingChanged
	// Done: the input ended and the tree is complete (the document's
	// "stop parsing" steps ran up to the point the HTML layer takes over:
	// DOMContentLoaded and load are the HTML layer's).
	Done
)

// HTMLParser is the incremental HTML parser of a document, the browser
// loading path: bytes arrive with Write, the event loop drives it with
// Run, and it pauses for parser-blocking scripts. It needs the
// web/html tree-builder proposal (DESIGN.md); until that lands every
// method panics.
type HTMLParser struct {
	doc  *Document
	opts ParseOptions
	sink HTMLSink
}

// NewHTMLParser returns a parser that builds into doc (an empty HTML
// document).
func NewHTMLParser(doc *Document, o ParseOptions) *HTMLParser { panic("unimplemented") }

// Write appends network bytes. Decoding is incremental (text/textenc
// Decoder); the first 1024 bytes are buffered for the <meta> prescan
// unless the encoding is already certain.
func (p *HTMLParser) Write(b []byte) { panic("unimplemented") }

// Close marks the end of the input.
func (p *HTMLParser) Close() { panic("unimplemented") }

// Run tokenizes and builds until input runs out, maxTokens tokens were
// processed (0 means no budget), a script blocks, the encoding must
// change, or parsing is done.
func (p *HTMLParser) Run(maxTokens int) ParseStatus { panic("unimplemented") }

// PendingScript returns the parser-blocking script after
// PausedForScript, else nil.
func (p *HTMLParser) PendingScript() *Element { panic("unimplemented") }

// InsertAtInsertionPoint implements document.write's "insert into the
// input stream at the insertion point" while the parser is paused for
// a script or running it. [ErrInvalidState] when there is no insertion
// point.
func (p *HTMLParser) InsertAtInsertionPoint(s string) error { panic("unimplemented") }

// Restart discards the document's children and starts over with the
// given encoding (after EncodingChanged); the caller writes the bytes
// again.
func (p *HTMLParser) Restart(encoding string) { panic("unimplemented") }

// Abort implements "abort a parser": the tree stays as it is and later
// Writes are ignored.
func (p *HTMLParser) Abort() { panic("unimplemented") }

// HTMLSink is the web/dom side of the proposed html.Sink[H]: the tree
// builder's only way to touch the DOM. Handles are *Node. The method set
// below is the proposal (DESIGN.md "Parser integration"); once web/html
// has the interface, HTMLSink satisfies html.Sink[*Node].
//
// The sink applies [Limits] itself: Insert clamps depth (the element
// goes under the ancestor at MaxDepth-1), CreateElement drops
// attributes past MaxAttributes, and Stopped reports true once
// MaxNodes is reached, which the tree builder treats as end of input.
// Parser insertions run the DOM insert algorithm with the parser
// flags: no "children changed" records are suppressed, mutation
// observers see them, and custom-element reactions (later) are queued
// as the HTML Standard says.
type HTMLSink struct {
	doc       *Document
	scripting bool
	err       error
}

// NewHTMLSink returns a sink building into doc.
func NewHTMLSink(doc *Document, scripting bool) *HTMLSink { panic("unimplemented") }

// Err returns the first limit error, or nil.
func (s *HTMLSink) Err() error { return s.err }

// Document returns the document node.
func (s *HTMLSink) Document() *Node { panic("unimplemented") }

// CreateElement is "create an element for a token": a new element in
// the intended parent's node document, with the token's attributes (no
// mutation records for them), created-by-parser flag set, element hooks
// and form-control state attached. A template gets its contents
// fragment.
func (s *HTMLSink) CreateElement(local, namespace string, attrs []html.Attribute, intendedParent *Node) *Node {
	panic("unimplemented")
}

// CreateComment creates a comment.
func (s *HTMLSink) CreateComment(data string) *Node { panic("unimplemented") }

// CreateProcessingInstruction creates a processing instruction.
func (s *HTMLSink) CreateProcessingInstruction(target, data string) *Node { panic("unimplemented") }

// AppendDoctype appends a doctype to the document.
func (s *HTMLSink) AppendDoctype(name, publicID, systemID string) { panic("unimplemented") }

// TemplateContents returns a template element's contents fragment.
func (s *HTMLSink) TemplateContents(template *Node) *Node { panic("unimplemented") }

// Insert inserts child into parent before before (nil: append), moving
// child if it has a parent (adoption agency, foster parenting).
func (s *HTMLSink) Insert(parent, child, before *Node) { panic("unimplemented") }

// InsertText inserts text before before (nil: at the end), appending to
// the adjacent Text node when there is one, as "insert a character"
// does.
func (s *HTMLSink) InsertText(parent, before *Node, text string) { panic("unimplemented") }

// Remove removes child from its parent.
func (s *HTMLSink) Remove(child *Node) { panic("unimplemented") }

// ReparentChildren moves all children of from to the end of to.
func (s *HTMLSink) ReparentChildren(from, to *Node) { panic("unimplemented") }

// Parent returns n's parent; ok is false when it has none (foster
// parenting asks).
func (s *HTMLSink) Parent(n *Node) (parent *Node, ok bool) { panic("unimplemented") }

// AddAttributesIfMissing adds the attributes el lacks (a second <html>
// or <body> tag).
func (s *HTMLSink) AddAttributesIfMissing(el *Node, attrs []html.Attribute) { panic("unimplemented") }

// SetQuirksMode sets the document mode.
func (s *HTMLSink) SetQuirksMode(m html.QuirksMode) { panic("unimplemented") }

// AssociateWithForm records the parser's form element pointer as el's
// form owner candidate (form-associated elements), through the
// element's [FormControl] hook.
func (s *HTMLSink) AssociateWithForm(el, form *Node) { panic("unimplemented") }

// ElementPopped runs the children-parsed steps when el is popped off the
// stack of open elements: option and selectedcontent (as web/html does
// today), then [ElementHooks].ChildrenParsed.
func (s *HTMLSink) ElementPopped(el *Node) { panic("unimplemented") }

// PrepareScript is called at a script end tag. With scripting on, it
// runs the HTML "prepare the script element" through the element's
// hooks and reports whether the parser must pause (a parser-blocking
// script). With scripting off it returns false.
func (s *HTMLSink) PrepareScript(script *Node) (block bool) { panic("unimplemented") }

// Stopped reports whether the sink refuses more nodes (MaxNodes).
func (s *HTMLSink) Stopped() bool { panic("unimplemented") }

// Serialize writes n (and, for elements, its descendants) with the HTML
// fragment serialization algorithm, iteratively.
func Serialize(w io.Writer, n *Node) error { panic("unimplemented") }
