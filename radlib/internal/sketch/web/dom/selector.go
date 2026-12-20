package dom

import "git.radon.win/radon/radlib-go/v2/web/css/selector"

// SelectorElement adapts an element to [selector.Element], for the
// cascade and for querySelector. It is a one-pointer struct, so storing
// it in an interface does not allocate, and two adapters of the same
// element are ==, as the selector package requires. Get one with
// [Element.Selector].
//
// Navigation follows the selector rules: Parent is nil when the parent
// is a Document or DocumentFragment (so :root needs a Document parent);
// child and sibling methods skip non-elements; template contents are
// not children.
type SelectorElement struct{ e *Element }

// Selector returns e's adapter.
func (e *Element) Selector() SelectorElement { return SelectorElement{e} }

// ElementOf returns the element behind a [selector.Element] produced by
// this package, or nil for any other implementation.
func ElementOf(s selector.Element) *Element {
	if a, ok := s.(SelectorElement); ok {
		return a.e
	}
	return nil
}

// Element returns the adapted element.
func (s SelectorElement) Element() *Element { return s.e }

// Parent implements selector.Element.
func (s SelectorElement) Parent() selector.Element { panic("unimplemented") }

// FirstChild implements selector.Element.
func (s SelectorElement) FirstChild() selector.Element { panic("unimplemented") }

// PrevSibling implements selector.Element.
func (s SelectorElement) PrevSibling() selector.Element { panic("unimplemented") }

// NextSibling implements selector.Element.
func (s SelectorElement) NextSibling() selector.Element { panic("unimplemented") }

// LocalName implements selector.Element.
func (s SelectorElement) LocalName() string { return s.e.local }

// Namespace implements selector.Element.
func (s SelectorElement) Namespace() string { return s.e.ns }

// EachAttr implements selector.Element, in attribute order.
func (s SelectorElement) EachAttr(fn func(namespace, name, value string) bool) {
	for i := range s.e.attrs {
		a := &s.e.attrs[i]
		if !fn(a.ns, a.local, a.value) {
			return
		}
	}
}

// IsEmpty implements selector.Element (:empty): no element children and
// no Text children with data; comments and processing instructions are
// ignored.
func (s SelectorElement) IsEmpty() bool { panic("unimplemented") }

// MatchPseudoClass implements [selector.StateMatcher]:
//   - :hover, :active, :focus, :focus-visible, :focus-within, :target
//     from [StateFlags];
//   - form pseudo-classes from the element's [FormControl], falling back
//     to the attribute rules of selector.HTMLElement when it has none;
//   - :root (parent is a Document), :link and :any-link (a, area with
//     href), :visited and :local-link (always false, for privacy),
//     :defined (custom elements later: true unless the local name has a
//     hyphen in the HTML namespace), :dir() from the dir attribute and
//     the auto rules, :open (details, dialog);
//   - known false for the rest, so the selector package's own rules
//     apply (:lang, :empty, structural pseudo-classes).
func (s SelectorElement) MatchPseudoClass(p *selector.Simple, ctx *selector.Context) (match, known bool) {
	panic("unimplemented")
}

// MatchContext returns the selector context for elements of d: HTML
// rules for HTML documents and quirks from the mode. PseudoClass is nil,
// because the adapter answers states itself.
func (d *Document) MatchContext() *selector.Context { panic("unimplemented") }

// Compile-time checks.
var (
	_ selector.Element      = SelectorElement{}
	_ selector.StateMatcher = SelectorElement{}
)
