// Package property knows the CSS properties: their value grammars,
// initial values, inheritance and shorthand longhands, and checks
// declarations against them.
//
// [Standard] is generated from the W3C's machine-readable
// specification data (webref, via gen.sh) for about 770 properties and
// the value types they use, with shorthand longhands taken from
// Chrome. Grammars are kept as CSS value definition syntax
// ("<length-percentage>{1,4}", "<line-width> || <line-style> || <color>")
// and matched by a backtracking matcher that implements the full
// syntax: juxtaposition, &&, ||, |, the * + ? {A,B} # ! multipliers,
// omissible commas, functional notations, blocks, numeric ranges, and
// math functions wherever a numeric type is allowed.
//
//	r := property.Standard()
//	r.Valid("margin", css.ParseComponentValues("1px auto")) // true
//
// A [Registry] can be layered over Standard with [NewRegistry] to add
// properties (for @property registrations or vendor properties) and
// value types, so that applications can define their own CSS
// vocabularies with the same machinery. [ParseSyntax] and
// [Registry.Match] work on any value definition.
//
// Validation is parse-time validation: rules that the specifications
// state only in prose (no negative blur radius, keywords excluded from
// one property's <custom-ident>) are not enforced, and values that use
// var() are accepted until substitution. Against WPT's css/*/parsing
// tests, 7,308 of 7,614 cases for known properties agree; most of the
// rest are such prose rules or features of drafts newer than webref.
package property
