package dom

// Dirty holds a node's invalidation bits. The DOM sets them inside the
// mutation algorithms; [Document.UpdateStyle] clears the style bits and
// layout clears the content bits. Setting a bit on a node also sets the
// matching Child bit on every ancestor up to the document, so a restyle
// or relayout walk visits only dirty paths. Bits are set only on
// connected nodes; disconnected subtrees are restyled in full when they
// are connected again.
type Dirty uint8

// Invalidation bits.
const (
	// DirtyStyle: the element's own style must be recomputed (and, in
	// Stage 1, its subtree's; see UpdateStyle).
	DirtyStyle Dirty = 1 << iota
	// DirtyStyleSubtree: the element and every descendant must be
	// recomputed.
	DirtyStyleSubtree
	// DirtyChildStyle: some descendant has a style bit.
	DirtyChildStyle
	// DirtyContent: the node's child list changed, or (Text) its data
	// changed: layout must rebuild the boxes of its children or text.
	DirtyContent
	// DirtyChildContent: some descendant has DirtyContent.
	DirtyChildContent
)

// StateFlags are an element's dynamic states that selectors read
// (:hover, :active, :focus, :focus-visible, :focus-within, :target).
// Form-control states (:checked, ...) come from [FormControl] instead.
type StateFlags uint16

// Element states.
const (
	StateHover StateFlags = 1 << iota
	StateActive
	StateFocus
	StateFocusVisible
	StateFocusWithin
	StateTarget
)

// elementStates is the document's state owners: the hovered and active
// chains are kept as their deepest element; ancestors get the flag too.
type elementStates struct {
	hover, active, focus, target *Element
}

// SetHovered makes e (and its flat-tree ancestors) :hover, and clears it
// on the previous chain; nil clears it. Only elements whose flag
// changed are invalidated, each per [StyleDependencies].State. The HTML
// layer calls it from hit testing; it fires no events.
func (d *Document) SetHovered(e *Element) { panic("unimplemented") }

// SetActive is SetHovered for :active.
func (d *Document) SetActive(e *Element) { panic("unimplemented") }

// SetFocused sets the focused element for :focus, :focus-within (its
// ancestors) and, when visible is true, :focus-visible. nil clears
// focus. Focus events and the focusing steps are the HTML layer's.
func (d *Document) SetFocused(e *Element, visible bool) { panic("unimplemented") }

// SetTarget sets the :target element (the indicated part); nil clears.
func (d *Document) SetTarget(e *Element) { panic("unimplemented") }

// Hovered returns the deepest :hover element, or nil.
func (d *Document) Hovered() *Element { return d.state.hover }

// Focused returns the focused element, or nil.
func (d *Document) Focused() *Element { return d.state.focus }

// InvalidateFormState is called by a [FormControl] when its state that
// selectors read (checkedness, value emptiness, validity, disabled)
// changed without an attribute change.
func (e *Element) InvalidateFormState() { panic("unimplemented") }

// Scope says which elements a change can restyle.
type Scope uint8

// Scopes, combinable. The zero Scope means "no rule depends on it".
const (
	// ScopeSelf: the element's own style (rules whose subject compound
	// mentions the feature). Its subtree follows through inheritance.
	ScopeSelf Scope = 1 << iota
	// ScopeDescendants: descendants' styles (the feature appears left of
	// a descendant or child combinator).
	ScopeDescendants
	// ScopeSiblings: following siblings and their subtrees (left of + or ~).
	ScopeSiblings
	// ScopeAncestors: ancestors and their sibling subtrees (inside
	// :has()); the DOM restyles the whole document for it in Stage 1.
	ScopeAncestors

	ScopeAll = ScopeSelf | ScopeDescendants | ScopeSiblings | ScopeAncestors
)

// StyleDependencies tells the DOM which elements a change can affect,
// from the selectors in the document's style sheets. The cascade
// computes it (proposal: cascade.(*Cascade).Dependencies, DESIGN.md);
// the DOM only asks. With none installed every answer is ScopeAll: the
// whole document is restyled for any attribute or state change and for
// any child-list change, which is correct but slow.
//
// Names are as stored: attribute names lowercased for HTML elements,
// classes and ids case-sensitive (the oracle folds for quirks mode).
type StyleDependencies interface {
	// Attribute is for a change of attribute name (no namespace, or the
	// given one). id, class and style are asked through ID, Class and the
	// inline style path, not here.
	Attribute(namespace, name string) Scope
	// Class is for a class token added or removed.
	Class(name string) Scope
	// ID is for an id value gained or lost.
	ID(name string) Scope
	// State is for a dynamic state flag, or a form state (:checked) when
	// pseudo is not "".
	State(flag StateFlags, pseudo string) Scope
	// Structure is for a child-list change of a parent: structural
	// pseudo-classes (:first-child, :nth-*, :empty, :only-child) and
	// sibling combinators.
	Structure() Scope
}
