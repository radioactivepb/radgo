// Package cascade applies CSS style sheets to a document tree: it
// finds the declarations that apply to each element, resolves which
// one wins for every property, and produces the element's values.
//
// It implements the CSS Cascading and Inheritance Level 5 model:
//
//   - origins (user agent, user, author) and !important, plus element
//     attached styles (the style attribute), presentational hints, and
//     animation and transition origins for values supplied by the caller;
//   - cascade layers (@layer blocks and statements, nested and anonymous
//     layers, @import ... layer()), with important declarations in
//     reverse layer order;
//   - specificity and order of appearance;
//   - the CSS-wide keywords initial, inherit, unset, revert and
//     revert-layer, the all shorthand, and inheritance;
//   - custom properties with var() substitution, fallbacks, cycle
//     detection and a bound on substituted size; env(); registered
//     custom properties (@property and [Cascade.RegisterProperty]);
//   - shorthand expansion, including shorthands whose value uses var()
//     (pending substitution);
//   - logical properties (margin-inline-start, inline-size,
//     border-start-end-radius ...), mapped to physical ones by the
//     element's writing-mode and direction and cascaded together with
//     them;
//   - @media, @supports (declarations, selector(), at-rule()), @import
//     through a [Loader] or [LoaderContext], @namespace, and CSS Nesting;
//   - pseudo-elements.
//
// Selectors come from web/css/selector, media queries from
// web/css/media, and property grammars and shorthands from
// web/css/property, so a [Cascade] works on any tree that implements
// [selector.Element], not only HTML.
//
// # Use
//
// Create a Cascade, add sheets, and compute styles from the root down,
// passing each element's parent style:
//
//	c := cascade.New(nil)
//	c.Add(cascade.NewSheet(css, cascade.Author))
//	root := c.Style(rootElement, cascade.Options{})
//	child := c.Style(childElement, cascade.Options{Parent: root})
//	child.Value("color")
//
// For HTML documents, [UserAgentSheets] supplies the HTML Standard's
// default styles (with the presentational hints CSS can express, and
// the quirks mode sheet), [DocumentSheets] collects a document's <style>
// and <link> sheets, and [Cascade.StyleDocument] styles every element.
//
// When sheets come from the network, use the cancellable forms:
// [DocumentSheetsContext], and [Cascade.ImportLoader] with
// [Cascade.Load] after Add, so that @import fetches honour a deadline
// and Style never waits on them:
//
//	c.ImportLoader = fetchSheet // func(ctx, url) (*cascade.Sheet, error)
//	c.Add(sheets...)
//	if err := c.Load(ctx); err != nil { ... }
//
// # Computed values
//
// A [Style] gives each property's value after the cascade, var()
// substitution and defaulting: the specified value. Turning specified
// values into computed values (em to px, colors to absolute colors) is
// left to a [ComputeFunc], since it depends on the layout engine's
// fonts and units; with one set, [Style.Value] returns computed values
// and inheritance passes them on. [Style.Declarations] tells where each
// value came from, as a developer tools styles pane does.
//
// # Conformance
//
// The tests compare computed styles with Chrome's getComputedStyle()
// for scenarios covering each feature above (testdata/cases.txt,
// regenerated with testdata/chrome.sh), including HTML elements styled
// by [UserAgentSheets]. An important revert-layer follows the
// specification where Chrome differs, and the default sheets follow the
// HTML Standard where Chrome's own differ.
//
// Not implemented yet: @container, @scope and @starting-style rules
// (they are reported by [Cascade.AtRules] but not applied), shadow DOM
// scoping (:host, ::slotted), and revert or revert-layer produced by
// var() substitution, which act as unset.
//
// # Status
//
// Stable: inside the v1 compatibility promise (API.md, "Stability and
// experimental packages").
package cascade
