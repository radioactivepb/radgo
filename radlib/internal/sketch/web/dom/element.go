package dom

import (
	"git.radon.win/radon/radlib-go/v2/web/css"
	"git.radon.win/radon/radlib-go/v2/web/css/cascade"
)

// Namespace URIs.
const (
	HTMLNS   = "http://www.w3.org/1999/xhtml"
	SVGNS    = "http://www.w3.org/2000/svg"
	MathMLNS = "http://www.w3.org/1998/Math/MathML"
	XLinkNS  = "http://www.w3.org/1999/xlink"
	XMLNS    = "http://www.w3.org/XML/1998/namespace"
	XMLNSNS  = "http://www.w3.org/2000/xmlns/"
)

// Element is a DOM element. It embeds its [Node] header. Create one with
// [Document.CreateElement] or [Document.CreateElementNS]; a zero Element
// is invalid.
//
// Attributes are stored compactly (namespace, prefix, local name,
// value); [Attr] nodes are created only when script or the Go API asks
// for one, and then cached so the same Attr is returned each time.
type Element struct {
	Node

	ns, prefix, local string // interned for the HTML, SVG and MathML names
	attrs             []attribute

	// Cached from the attributes, kept current by attribute changes.
	idValue string
	classes []string // class attribute split on ASCII whitespace, interned

	states   StateFlags     // :hover, :focus, ...; see [Document.SetHovered]
	style    *cascade.Style // last computed style; nil before UpdateStyle or when disconnected
	inline   []css.Declaration
	inlineOK bool // inline is parsed from the current style attribute

	form  FormControl   // hook; nil unless [Hooks].NewFormControl made one
	hooks *ElementHooks // looked up once at creation; nil for none

	erare *elementRare
}

func (e *Element) node() *Node { return &e.Node }

type attribute struct {
	ns, prefix, local, value string
	node                     *Attr // cached Attr node, or nil
}

type elementRare struct {
	attrMap    *NamedNodeMap
	classList  *TokenList
	tokenLists []*TokenList      // relList, sandbox, ... registered by HTML hooks
	template   *DocumentFragment // template contents (HTML template only)
}

// NamespaceURI returns the namespace, or "" for null.
func (e *Element) NamespaceURI() string { return e.ns }

// Prefix returns the prefix, or "" for null.
func (e *Element) Prefix() string { return e.prefix }

// LocalName returns the local name.
func (e *Element) LocalName() string { return e.local }

// TagName returns tagName: the qualified name, ASCII-uppercased for HTML
// elements in HTML documents.
func (e *Element) TagName() string { panic("unimplemented") }

// IsHTML reports whether e is in the HTML namespace and, when names are
// given, has one of those local names.
func (e *Element) IsHTML(names ...string) bool { panic("unimplemented") }

// ---- attributes ----

// AttributeCount returns the number of attributes.
func (e *Element) AttributeCount() int { return len(e.attrs) }

// AttributeAt returns the i-th attribute in order (namespace, prefix,
// local name, value). It panics if i is out of range.
func (e *Element) AttributeAt(i int) (ns, prefix, local, value string) { panic("unimplemented") }

// GetAttribute implements getAttribute (by qualified name, lowercased
// for HTML elements in HTML documents); ok is false for null.
func (e *Element) GetAttribute(qualifiedName string) (value string, ok bool) {
	panic("unimplemented")
}

// GetAttributeNS implements getAttributeNS.
func (e *Element) GetAttributeNS(namespace, localName string) (value string, ok bool) {
	panic("unimplemented")
}

// HasAttribute implements hasAttribute.
func (e *Element) HasAttribute(qualifiedName string) bool { panic("unimplemented") }

// HasAttributes implements hasAttributes.
func (e *Element) HasAttributes() bool { return len(e.attrs) > 0 }

// SetAttribute implements setAttribute. Errors: [ErrInvalidCharacter]
// for an invalid name, [ErrQuotaExceeded] past Limits.MaxAttributes.
// Runs "change"/"append" with mutation records, attribute change steps,
// and invalidation (see [StyleDependencies]).
func (e *Element) SetAttribute(qualifiedName, value string) error { panic("unimplemented") }

// SetAttributeNS implements setAttributeNS ("validate and extract").
func (e *Element) SetAttributeNS(namespace, qualifiedName, value string) error {
	panic("unimplemented")
}

// RemoveAttribute implements removeAttribute; a no-op when absent.
func (e *Element) RemoveAttribute(qualifiedName string) { panic("unimplemented") }

// RemoveAttributeNS implements removeAttributeNS.
func (e *Element) RemoveAttributeNS(namespace, localName string) { panic("unimplemented") }

// ToggleAttribute implements toggleAttribute; force is nil when absent.
// Returns whether the attribute is now present.
func (e *Element) ToggleAttribute(qualifiedName string, force *bool) (bool, error) {
	panic("unimplemented")
}

// Attributes returns the live NamedNodeMap ([SameObject]).
func (e *Element) Attributes() *NamedNodeMap { panic("unimplemented") }

// GetAttributeNode implements getAttributeNode (creating and caching
// the Attr on first request).
func (e *Element) GetAttributeNode(qualifiedName string) *Attr { panic("unimplemented") }

// GetAttributeNodeNS implements getAttributeNodeNS.
func (e *Element) GetAttributeNodeNS(namespace, localName string) *Attr { panic("unimplemented") }

// SetAttributeNode implements setAttributeNode / setAttributeNodeNS:
// [ErrInUseAttribute] when attr belongs to another element. Returns the
// replaced Attr, or nil.
func (e *Element) SetAttributeNode(attr *Attr) (*Attr, error) { panic("unimplemented") }

// RemoveAttributeNode implements removeAttributeNode: [ErrNotFound]
// when attr is not one of e's attributes.
func (e *Element) RemoveAttributeNode(attr *Attr) (*Attr, error) { panic("unimplemented") }

// ID returns the id attribute's value ("" if none). O(1).
func (e *Element) ID() string { return e.idValue }

// ClassNames returns the class attribute's tokens in order, without
// duplicates. The slice is shared: do not modify it. O(1).
func (e *Element) ClassNames() []string { return e.classes }

// HasClass reports whether e has the class, comparing ASCII
// case-insensitively when the document is in quirks mode, as
// getElementsByClassName and class selectors do.
func (e *Element) HasClass(name string) bool { panic("unimplemented") }

// ClassList returns the live DOMTokenList for the class attribute
// ([SameObject]).
func (e *Element) ClassList() *TokenList { panic("unimplemented") }

// ---- tree helpers ----

// ChildElements returns the live HTMLCollection of child elements (children)
// ([SameObject]).
func (e *Element) ChildElements() *HTMLCollection { panic("unimplemented") }

// FirstElementChild returns the first child element, or nil.
func (e *Element) FirstElementChild() *Element { panic("unimplemented") }

// LastElementChild returns the last child element, or nil.
func (e *Element) LastElementChild() *Element { panic("unimplemented") }

// PreviousElementSibling returns the previous sibling element, or nil.
func (e *Element) PreviousElementSibling() *Element { panic("unimplemented") }

// NextElementSibling returns the next sibling element, or nil.
func (e *Element) NextElementSibling() *Element { panic("unimplemented") }

// ChildElementCount returns childElementCount (O(children)).
func (e *Element) ChildElementCount() int { panic("unimplemented") }

// GetElementsByTagName implements getElementsByTagName on an element.
func (e *Element) GetElementsByTagName(qualifiedName string) *HTMLCollection {
	panic("unimplemented")
}

// GetElementsByTagNameNS implements getElementsByTagNameNS on an element.
func (e *Element) GetElementsByTagNameNS(namespace, localName string) *HTMLCollection {
	panic("unimplemented")
}

// GetElementsByClassName implements getElementsByClassName on an element.
func (e *Element) GetElementsByClassName(classes string) *HTMLCollection {
	panic("unimplemented")
}

// QuerySelector implements querySelector ([ErrSyntax] for an invalid
// selector).
func (e *Element) QuerySelector(selectors string) (*Element, error) { panic("unimplemented") }

// QuerySelectorAll implements querySelectorAll (a static NodeList).
func (e *Element) QuerySelectorAll(selectors string) (*NodeList, error) { panic("unimplemented") }

// Matches implements matches / webkitMatchesSelector.
func (e *Element) Matches(selectors string) (bool, error) { panic("unimplemented") }

// Closest implements closest.
func (e *Element) Closest(selectors string) (*Element, error) { panic("unimplemented") }

// TemplateContent returns an HTML template element's contents fragment
// (owned by the template contents owner document), or nil for other
// elements.
func (e *Element) TemplateContent() *DocumentFragment { panic("unimplemented") }

// InnerHTML serializes e's children with the HTML fragment
// serialization algorithm (the XML one in XML documents later).
func (e *Element) InnerHTML() string { panic("unimplemented") }

// SetInnerHTML implements the innerHTML setter: fragment parsing with e
// as context, then "replace all". Errors: [ErrQuotaExceeded].
func (e *Element) SetInnerHTML(markup string) error { panic("unimplemented") }

// OuterHTML serializes e itself.
func (e *Element) OuterHTML() string { panic("unimplemented") }

// ---- style and state ----

// Style returns the style computed by the last [Document.UpdateStyle],
// or nil if e has none (not connected, or not yet styled). It may be
// stale while e has style bits set.
func (e *Element) Style() *cascade.Style { return e.style }

// InlineStyle returns the parsed declarations of the style attribute,
// parsed on first use after each change.
func (e *Element) InlineStyle() []css.Declaration { panic("unimplemented") }

// States returns the element's dynamic state flags.
func (e *Element) States() StateFlags { return e.states }

// FormControl returns the form-control state hook, or nil. See
// [FormControl].
func (e *Element) FormControl() FormControl { return e.form }

// Attr is an attribute node. Attr objects are created on demand from
// an element's compact attribute storage (or by
// [Document.CreateAttribute]) and cached, so identity is stable. A
// zero Attr is invalid.
type Attr struct {
	Node

	ns, prefix, local string
	value             string // used only while owner is nil
	owner             *Element
}

func (a *Attr) node() *Node { return &a.Node }

// NamespaceURI returns the namespace, or "" for null.
func (a *Attr) NamespaceURI() string { return a.ns }

// Prefix returns the prefix, or "" for null.
func (a *Attr) Prefix() string { return a.prefix }

// LocalName returns the local name.
func (a *Attr) LocalName() string { return a.local }

// Name returns the qualified name.
func (a *Attr) Name() string { panic("unimplemented") }

// Value returns the value, read through to the owner element when
// there is one.
func (a *Attr) Value() string { panic("unimplemented") }

// SetValue implements the value setter ("set an existing attribute
// value": a change on the owner element, with records and invalidation).
func (a *Attr) SetValue(v string) error { panic("unimplemented") }

// OwnerElement returns the owner element, or nil.
func (a *Attr) OwnerElement() *Element { return a.owner }

// NamedNodeMap is the live attribute list of an element (attributes).
type NamedNodeMap struct {
	scriptSlot
	el *Element
}

// Len returns the number of attributes.
func (m *NamedNodeMap) Len() int { panic("unimplemented") }

// Item returns the i-th Attr, or nil.
func (m *NamedNodeMap) Item(i int) *Attr { panic("unimplemented") }

// GetNamedItem implements getNamedItem.
func (m *NamedNodeMap) GetNamedItem(qualifiedName string) *Attr { panic("unimplemented") }

// GetNamedItemNS implements getNamedItemNS.
func (m *NamedNodeMap) GetNamedItemNS(namespace, localName string) *Attr { panic("unimplemented") }

// SetNamedItem implements setNamedItem / setNamedItemNS.
func (m *NamedNodeMap) SetNamedItem(a *Attr) (*Attr, error) { panic("unimplemented") }

// RemoveNamedItem implements removeNamedItem: [ErrNotFound] if absent.
func (m *NamedNodeMap) RemoveNamedItem(qualifiedName string) (*Attr, error) {
	panic("unimplemented")
}

// RemoveNamedItemNS implements removeNamedItemNS.
func (m *NamedNodeMap) RemoveNamedItemNS(namespace, localName string) (*Attr, error) {
	panic("unimplemented")
}

// TokenList is a DOMTokenList bound to one attribute of one element
// (classList; relList and others through [Hooks]). It parses the
// attribute lazily and reparses when the attribute changes.
type TokenList struct {
	scriptSlot
	el        *Element
	attrLocal string
	supported func(token string) bool // nil: no supported tokens defined
}

// NewTokenList returns the DOMTokenList for attribute local of e (no
// namespace). supported is the attribute's supported-token check, or nil.
// The HTML layer uses it for relList, sandbox and similar; it should
// cache the result on the element for [SameObject].
func NewTokenList(e *Element, local string, supported func(token string) bool) *TokenList {
	panic("unimplemented")
}

// Len returns length.
func (l *TokenList) Len() int { panic("unimplemented") }

// Item returns the i-th token, ok false when out of range.
func (l *TokenList) Item(i int) (string, bool) { panic("unimplemented") }

// Contains implements contains.
func (l *TokenList) Contains(token string) bool { panic("unimplemented") }

// Add implements add: [ErrSyntax] for "", [ErrInvalidCharacter] for a
// token with ASCII whitespace.
func (l *TokenList) Add(tokens ...string) error { panic("unimplemented") }

// RemoveTokens implements remove.
func (l *TokenList) RemoveTokens(tokens ...string) error { panic("unimplemented") }

// Toggle implements toggle; force nil when absent.
func (l *TokenList) Toggle(token string, force *bool) (bool, error) { panic("unimplemented") }

// Replace implements replace.
func (l *TokenList) Replace(token, newToken string) (bool, error) { panic("unimplemented") }

// Supports implements supports: [ErrNotSupported] (a TypeError in JS)
// when the attribute defines no supported tokens.
func (l *TokenList) Supports(token string) (bool, error) { panic("unimplemented") }

// Value returns the attribute value (value getter).
func (l *TokenList) Value() string { panic("unimplemented") }

// SetValue sets the attribute.
func (l *TokenList) SetValue(v string) error { panic("unimplemented") }
