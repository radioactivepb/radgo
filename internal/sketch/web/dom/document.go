package dom

import (
	"git.radon.win/radon/radlib-go/v2/net/url"
	"git.radon.win/radon/radlib-go/v2/web/css"
	"git.radon.win/radon/radlib-go/v2/web/css/cascade"
)

// Agent is the HTML "similar-origin window agent" as far as the DOM
// needs it: the owner of the single goroutine its documents run on, the
// agent's mutation observers (the standard keeps them per agent, not
// per document) and the microtask hook. The event loop embeds or holds
// one Agent and never shares it with another goroutine.
//
// The zero Agent is valid: it has no microtask hook, so pending
// mutation records wait until [Agent.NotifyMutationObservers] is called
// (static pages and tests). Records are never dropped.
type Agent struct {
	// QueueMicrotask, if set, queues fn on the agent's microtask queue.
	// The DOM calls it for "queue a mutation observer microtask" (and for
	// slotchange later). It must not run fn synchronously.
	QueueMicrotask func(fn func())

	pending         []*MutationObserver // "pending mutation observers", in order of first record
	microtaskQueued bool                // "mutation observer microtask queued"
}

// NotifyMutationObservers runs "notify mutation observers": every
// pending observer with records gets its callback once, in the order
// they became pending; the pending set is then empty. The microtask queued through QueueMicrotask calls it; call it
// directly when QueueMicrotask is nil.
func (a *Agent) NotifyMutationObservers() { panic("unimplemented") }

// DocumentKind is "HTML document" or "XML document".
type DocumentKind uint8

// Document kinds. The zero kind is HTML, the browser default.
const (
	HTMLDocument DocumentKind = iota
	XMLDocument
)

// Mode is the document mode (quirks mode).
type Mode uint8

// Document modes (DOM Standard "document's mode"). The zero Mode is
// no-quirks.
const (
	NoQuirks Mode = iota
	LimitedQuirks
	Quirks
)

// ReadyState is document.readyState.
type ReadyState uint8

// Ready states. The zero value is "loading", the state a document is
// created in by a navigation.
const (
	Loading ReadyState = iota
	Interactive
	Complete
)

// DocumentConfig describes a new document. The zero value makes an
// empty HTML document for about:blank, no-quirks, with default limits,
// in a new zero Agent.
type DocumentConfig struct {
	// Agent owns the document. Nil means a new zero Agent of its own.
	// Documents that may exchange nodes (same-origin frames) must share
	// one Agent.
	Agent *Agent
	// Kind is HTML or XML.
	Kind DocumentKind
	// ContentType is the document's content type; "" means "text/html"
	// for HTML and "application/xml" for XML.
	ContentType string
	// URL is the document's URL; nil means about:blank.
	URL *url.URL
	// CharacterSet is the encoding name ("UTF-8" when empty).
	CharacterSet string
	// Mode is the initial quirks mode; the parser may change it.
	Mode Mode
	// Limits bound the document for untrusted input; zero fields mean the
	// defaults.
	Limits Limits
	// Hooks supply element behaviour (HTML elements, forms). Nil means no
	// element-specific behaviour, which is correct for a DOM-only test.
	Hooks *Hooks
	// Origin, when web/origin lands (sketch/fetch-origin), is an
	// origin.Origin. It is not in this skeleton because web/origin is not
	// on main yet; see DESIGN.md, open question 4.
}

// Document is a DOM document. Create one with [NewDocument]; a zero
// Document is invalid (see package doc). Document embeds its [Node]
// header, whose node document is the Document itself.
type Document struct {
	Node

	agent   *Agent
	kind    DocumentKind
	ctype   string
	url     *url.URL
	charset string
	mode    Mode
	ready   ReadyState
	limits  Limits
	hooks   *Hooks
	budget  *budget // shared with the template contents owner document

	ids       map[string]*idEntry // connected elements by id
	byNodeID  map[NodeID]*Node    // connected nodes by NodeID; built on first NodeByID
	version   uint64              // bumped on child-list changes and id/class/name changes
	templates *Document           // template contents owner document, lazily created

	state       elementStates // hovered chain, focused, active, target
	deps        StyleDependencies
	changeHooks []changeHook
	view        Target // defaultView's EventTarget, set by the HTML layer
}

func (d *Document) node() *Node { return &d.Node }

// idEntry is one id of the id index. first is valid unless dirty; with
// more than one element the first in tree order is found lazily.
type idEntry struct {
	first *Element
	count int
	dirty bool
}

// budget counts connected nodes against Limits.MaxNodes, shared by a
// document and its template contents document.
type budget struct{ nodes int }

// NewDocument creates an empty document (no children). For a page,
// the HTML parser then fills it ([ParseHTML]).
func NewDocument(cfg DocumentConfig) *Document { panic("unimplemented") }

// CreateHTMLDocument implements DOMImplementation.createHTMLDocument:
// doctype, html, head, title (when title is non-nil) and body, in d's
// agent, with d's origin.
func (d *Document) CreateHTMLDocument(title *string) *Document { panic("unimplemented") }

// CreateDocument implements DOMImplementation.createDocument (an XML
// document). Errors as for [Document.CreateElementNS].
func (d *Document) CreateDocument(namespace, qualifiedName string, doctype *DocumentType) (*Document, error) {
	panic("unimplemented")
}

// CreateDocumentType implements DOMImplementation.createDocumentType.
// [ErrInvalidCharacter] for an invalid doctype name.
func (d *Document) CreateDocumentType(name, publicID, systemID string) (*DocumentType, error) {
	panic("unimplemented")
}

// Agent returns the owning agent.
func (d *Document) Agent() *Agent { return d.agent }

// Kind returns HTML or XML.
func (d *Document) Kind() DocumentKind { return d.kind }

// IsHTML reports whether d is an HTML document.
func (d *Document) IsHTML() bool { return d.kind == HTMLDocument }

// ContentType returns contentType.
func (d *Document) ContentType() string { return d.ctype }

// URL returns the document's URL (never nil for a valid document).
func (d *Document) URL() *url.URL { return d.url }

// SetURL changes the document URL (history.pushState, fragment
// navigation). The base URL cache is reset.
func (d *Document) SetURL(u *url.URL) { panic("unimplemented") }

// BaseURL returns the document base URL: the first <base href> in tree
// order resolved against the fallback base URL. Cached; recomputed when
// a base element is inserted, removed or its href changes.
func (d *Document) BaseURL() *url.URL { panic("unimplemented") }

// CharacterSet returns characterSet.
func (d *Document) CharacterSet() string { return d.charset }

// Mode returns the quirks mode.
func (d *Document) Mode() Mode { return d.mode }

// SetMode sets the quirks mode. The parser calls it from the initial
// insertion mode; changing it later invalidates all styles.
func (d *Document) SetMode(m Mode) { panic("unimplemented") }

// ReadyState returns readyState.
func (d *Document) ReadyState() ReadyState { return d.ready }

// SetReadyState updates readyState. The HTML layer fires
// readystatechange; this package does not.
func (d *Document) SetReadyState(s ReadyState) { d.ready = s }

// Limits returns the effective limits, with defaults filled in.
func (d *Document) Limits() Limits { return d.limits }

// Doctype returns the doctype child, or nil.
func (d *Document) Doctype() *DocumentType { panic("unimplemented") }

// DocumentElement returns the document element, or nil.
func (d *Document) DocumentElement() *Element { panic("unimplemented") }

// Head returns the HTML head element (first head child of the html
// document element), or nil.
func (d *Document) Head() *Element { panic("unimplemented") }

// Body returns the body element (first body or frameset child of the
// html document element), or nil.
func (d *Document) Body() *Element { panic("unimplemented") }

// Title returns document.title (the title element's text, with ASCII
// whitespace stripped and collapsed; the SVG title for SVG documents).
func (d *Document) Title() string { panic("unimplemented") }

// TemplateContentsOwner returns the inert document that owns template
// contents for d (HTML "appropriate template contents owner document"),
// creating it on first use. It shares d's agent and node budget.
func (d *Document) TemplateContentsOwner() *Document { panic("unimplemented") }

// ---- factories ----

// CreateElement implements createElement: localName is validated and,
// in an HTML document, ASCII-lowercased; the namespace is HTML for HTML
// documents and application/xhtml+xml, else null. Errors:
// [ErrInvalidCharacter], [ErrQuotaExceeded].
func (d *Document) CreateElement(localName string) (*Element, error) { panic("unimplemented") }

// CreateElementNS implements createElementNS ("validate and extract").
// Errors: [ErrInvalidCharacter], [ErrNamespace], [ErrQuotaExceeded].
func (d *Document) CreateElementNS(namespace, qualifiedName string) (*Element, error) {
	panic("unimplemented")
}

// CreateTextNode implements createTextNode. data is WTF-8.
func (d *Document) CreateTextNode(data string) *Text { panic("unimplemented") }

// CreateCDATASection implements createCDATASection: [ErrNotSupported] in
// an HTML document, [ErrInvalidCharacter] when data contains "]]>".
func (d *Document) CreateCDATASection(data string) (*Text, error) { panic("unimplemented") }

// CreateComment implements createComment.
func (d *Document) CreateComment(data string) *Comment { panic("unimplemented") }

// CreateProcessingInstruction implements createProcessingInstruction:
// [ErrInvalidCharacter] for a bad target or data containing "?>".
func (d *Document) CreateProcessingInstruction(target, data string) (*ProcessingInstruction, error) {
	panic("unimplemented")
}

// CreateDocumentFragment implements createDocumentFragment.
func (d *Document) CreateDocumentFragment() *DocumentFragment { panic("unimplemented") }

// CreateAttribute implements createAttribute (lowercased in HTML
// documents). [ErrInvalidCharacter] for a bad name.
func (d *Document) CreateAttribute(localName string) (*Attr, error) { panic("unimplemented") }

// CreateAttributeNS implements createAttributeNS.
func (d *Document) CreateAttributeNS(namespace, qualifiedName string) (*Attr, error) {
	panic("unimplemented")
}

// CreateEvent implements the legacy createEvent for the interfaces this
// package defines ("event", "events", "customevent", "htmlevents",
// "svgevents"; UI events register through [Hooks]). [ErrNotSupported]
// otherwise.
func (d *Document) CreateEvent(iface string) (Eventer, error) { panic("unimplemented") }

// ImportNode implements importNode: a clone of n in d. [ErrNotSupported]
// for a Document or a node of another agent.
func (d *Document) ImportNode(n *Node, deep bool) (*Node, error) { panic("unimplemented") }

// AdoptNode implements adoptNode (adopt): n is removed from its parent
// and it and its shadow-including descendants get d as node document;
// adopting steps run ([ElementHooks].Adopted). The node keeps its
// [NodeID], its JS wrapper and its event listeners; its render data is
// cleared. Errors: [ErrNotSupported] for a Document,
// [ErrHierarchyRequest] for a shadow root (later), [ErrWrongAgent] for a
// node of another agent. Returns n.
func (d *Document) AdoptNode(n *Node) (*Node, error) { panic("unimplemented") }

// ---- lookup ----

// GetElementByID implements getElementById: the first connected element
// in tree order whose id is id, or nil. O(1) for unique ids; with
// duplicates, the first is found once by a tree walk and cached until
// that id's set changes. "" never matches.
func (d *Document) GetElementByID(id string) *Element { panic("unimplemented") }

// NodeByID returns the connected node of d with the given [NodeID], or
// nil. The index is built on the first call (O(n)) and maintained after
// that; documents that never call it pay nothing. Hit testing maps
// display-list HitTags back to nodes with it.
func (d *Document) NodeByID(id NodeID) *Node { panic("unimplemented") }

// GetElementsByTagName implements getElementsByTagName on the document.
func (d *Document) GetElementsByTagName(qualifiedName string) *HTMLCollection {
	panic("unimplemented")
}

// GetElementsByTagNameNS implements getElementsByTagNameNS ("*" is a
// wildcard for either argument).
func (d *Document) GetElementsByTagNameNS(namespace, localName string) *HTMLCollection {
	panic("unimplemented")
}

// GetElementsByClassName implements getElementsByClassName on the
// document (classes is an ordered set string; quirks mode compares ASCII
// case-insensitively).
func (d *Document) GetElementsByClassName(classes string) *HTMLCollection {
	panic("unimplemented")
}

// GetElementsByName implements the HTML getElementsByName (a live
// NodeList of HTML elements whose name attribute is name).
func (d *Document) GetElementsByName(name string) *NodeList { panic("unimplemented") }

// QuerySelector implements querySelector on the document; [ErrSyntax]
// for an invalid selector. A plain "#id" uses the id index.
func (d *Document) QuerySelector(selectors string) (*Element, error) { panic("unimplemented") }

// QuerySelectorAll implements querySelectorAll (a static NodeList).
func (d *Document) QuerySelectorAll(selectors string) (*NodeList, error) { panic("unimplemented") }

// ---- events ----

// SetDefaultView sets the Target that the document's "get the parent"
// returns (the Window). The HTML layer calls it; nil for a document
// without a browsing context.
func (d *Document) SetDefaultView(w Target) { d.view = w }

// ParentForEvent is the Document "get the parent": nil for a "load"
// event, else the default view set with SetDefaultView.
func (d *Document) ParentForEvent(ev *Event) Target { panic("unimplemented") }

// ---- style ----

// UpdateStyleOptions configure [Document.UpdateStyle].
type UpdateStyleOptions struct {
	// Hints, if set, returns an element's presentational hints
	// (cascade.Options.Hints). The HTML layer supplies it.
	Hints func(e *Element) []css.Declaration
	// Changed, if set, is called for every element whose style was
	// recomputed, with the old style (nil when it had none), after the
	// new one is stored. Layout uses it to decide what to relayout.
	Changed func(e *Element, old *cascade.Style)
}

// UpdateStyle recomputes the styles of the connected elements whose
// style bits are set ([DirtyStyle], [DirtyStyleSubtree] and the
// [DirtyChildStyle] paths that lead to them), top down, with c, the
// document's quirks mode and the HTML matching rules, and clears those
// bits. Each element's inline style declarations are parsed once per
// change of its style attribute. Stage 1 recomputes the whole subtree
// below any recomputed element (cascade.Style keeps a pointer to its
// parent style; see DESIGN.md "Style invalidation"). Template contents
// are not styled. Pseudo-element styles are left to layout, which calls
// c.Style with the element's style as parent.
func (d *Document) UpdateStyle(c *cascade.Cascade, o UpdateStyleOptions) { panic("unimplemented") }

// NeedsStyleUpdate reports whether any connected element has style bits
// set (the document node's [DirtyChildStyle]).
func (d *Document) NeedsStyleUpdate() bool { panic("unimplemented") }

// SetStyleDependencies installs the selector-dependency oracle that
// narrows invalidation (see [StyleDependencies]). Nil (the default)
// means conservative invalidation. Changing it does not restyle.
func (d *Document) SetStyleDependencies(s StyleDependencies) { d.deps = s }

// InvalidateAllStyles marks every connected element for restyle (style
// sheets added or removed, media environment changed, quirks change).
func (d *Document) InvalidateAllStyles() { panic("unimplemented") }
