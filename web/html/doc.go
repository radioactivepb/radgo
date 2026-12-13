// Package html parses HTML the way browsers do. It implements the WHATWG
// HTML Standard's parsing section: encoding sniffing (13.2.3), the
// tokenizer (13.2.5), tree construction with every insertion mode,
// foreign content (SVG and MathML), template contents and the fragment
// parsing algorithm (13.2.6), and the serialization algorithm (13.3).
//
// It tracks the living standard as of late 2026, including processing
// instructions (<?target data?>) and the select element's relaxed content
// model (<button>, <selectedcontent> and arbitrary markup inside
// <select>).
//
// Conformance: the tokenizer passes all 7,042 html5lib-tests tokenizer
// cases (lone surrogates excepted, which Go strings cannot hold) and the
// tree builder passes all 1,967 tree-construction cases that
// web-platform-tests maintains, except the scripted_*.dat files that need
// a JavaScript engine. Parse errors are not reported.
//
// # Parsing
//
// Parse reads bytes and sniffs the encoding; ParseString takes decoded
// text:
//
//	doc, err := html.Parse(resp.Body)
//	doc := html.ParseString("<p>Hello <b>world")
//
// A Parser carries options (scripting, a transport-layer charset, iframe
// srcdoc). ParseFragment parses markup as the children of a context
// element, as innerHTML does.
//
// # The tree
//
// The result is a tree of *Node values linked through Parent, FirstChild,
// LastChild, PrevSibling and NextSibling. Elements have Data (the local
// name), Namespace (HTMLNS, SVGNS or MathMLNS) and Attr. A template's
// children are in its Content fragment. The tree is plain data: walk it
// (Node.Descendants, the Node.All iterator, or Node.Find for the first
// match), edit it, and serialize it again with Render, OuterHTML or
// InnerHTML. Walking, Text, Clone and serialization do not recurse, so
// they work on trees of any depth.
//
// This package does not implement the DOM API, CSS selectors or scripts;
// it is the parsing layer for those. web/css matches selectors against
// these nodes.
//
// # Not implemented
//
// Declarative shadow roots (<template shadowrootmode>), template content
// patching (<template for>), the parser sanitizer configuration, and
// document.write. A template with shadowrootmode is parsed as an
// ordinary template, which is what browsers do when declarative shadow
// roots are not allowed.
//
// # Status
//
// Stable: inside the v1 compatibility promise (API.md, "Stability and
// experimental packages").
package html
