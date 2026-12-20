// Package selector parses and matches CSS selectors (Selectors Level 4,
// with CSS Nesting and CSS Namespaces), as browsers do for style rules
// and querySelectorAll.
//
// # Parsing
//
// [Parse] turns selector text into a [List] of [Complex] selectors, each
// a chain of [Compound] selectors made of [Simple] ones. The tree is
// plain data: inspect it, build or rewrite it, and serialize it back
// with String, which follows CSSOM's selectorText rules.
//
//	l, err := selector.Parse("nav > a:not(.active), :is(h1, h2)::before", nil)
//
// Supported: type, universal, class, ID and attribute selectors
// (all operators, i and s flags), the four combinators, :is(), :where(),
// :not() with selector lists, :has() with relative selectors,
// :nth-child(An+B of S) and the other structural pseudo-classes, :lang()
// with extended ranges, :dir(), :heading and :heading() (HTML heading
// levels, with headingoffset), :scope, "&", pseudo-elements, and the
// element-state pseudo-classes, which a [Context] or the element decides.
// [Options] declare namespace prefixes, the parent selector for nested
// rules, and extra pseudo-classes the caller wants to match itself.
// Parsing is bounded: nesting depth is capped and invalid input returns
// [ErrSyntax], [ErrUnknown] or [ErrPrefix] rather than panicking.
//
// # Matching
//
// Matching works on any tree that implements [Element]. [HTML] adapts a
// web/html node, and [QueryAll], [Query], [List.QueryAll] and
// [List.MatchNode] do the common HTML cases in one call, with the HTML
// Standard's rules for case sensitivity, quirks mode and form-control
// state (:checked, :disabled, :placeholder-shown, ...). A
// [Context.PseudoClass] hook supplies dynamic state such as :hover and
// :focus, and custom pseudo-classes; an [Element] can also implement
// [StateMatcher] to answer for itself.
//
// Matching runs right to left with WebKit-style early exits, so
// descendant chains stay linear in the tree depth. Selector lists nested
// in :is(), :where(), :not(), :nth-child(... of S) and "&" are memoized
// for the duration of one match, so nesting does not multiply the cost:
// matching one element costs at most about the selector's size times the
// tree depth plus the element's siblings. :has() and :nth-child(... of S)
// scan subtrees or siblings, so querying them over a whole document
// costs up to the square of its size.
//
// # Specificity
//
// [Complex.Specificity] computes specificity for the cascade, with the
// Selectors 4 rules for :is(), :not(), :has(), :where(), "&" and
// :nth-child(of S).
//
// The results were checked against Chrome 158 on WPT's selector test
// document (testdata/chrome.sh). Where Chrome departs from the
// specifications this package follows the specifications: it accepts
// the s attribute flag, :lang() lists and wildcard ranges, and it matches
// SVG element and attribute names case-sensitively in HTML documents.
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package selector
