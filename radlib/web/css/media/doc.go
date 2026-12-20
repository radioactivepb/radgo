// Package media parses, evaluates and serializes CSS media queries
// (Media Queries Level 4, with the Level 5 features), as used by @media,
// @import, <link media>, <source media> and matchMedia().
//
// [Parse] never fails: as in browsers, each query that does not parse
// becomes "not all" and the rest of the list still works. The result is
// a plain tree of [Query], [Condition] and [Feature] values that String
// serializes the way CSSOM's mediaText does.
//
// Evaluation takes an [Env] describing the viewport, the device and the
// user's preferences; [Screen] gives a typical desktop window. Range
// syntax ("400px < width <= 800px"), min-/max- prefixes, calc() and
// relative units in values, and three-valued logic for unknown
// features all follow the specification. [Env.Custom] lets an
// application answer features of its own, or override built-in ones.
//
//	l := media.Parse("screen and (min-width: 40em), print")
//	if l.Match(media.Screen(1280, 800)) { ... }
//
// The results were checked against matchMedia() in Chrome 158
// (testdata/chrome.sh). Chrome differs in a few places where this
// package follows the specification: negative values such as
// (resolution: -300dpi) are valid and false rather than unknown.
// Features Chrome does not implement (scan, inverted-colors,
// prefers-reduced-transparency, prefers-reduced-data,
// video-dynamic-range, environment-blending, nav-controls) are
// supported here.
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package media
