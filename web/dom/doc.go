// Package dom is the document object model for the niton browser: the
// node tree of the WHATWG DOM Standard (Node, Document, Element, Attr,
// CharacterData, Text, Comment, ProcessingInstruction, DocumentType,
// DocumentFragment), tree mutation with the standard's validity checks,
// events (EventTarget, dispatch with capture, target and bubble phases),
// mutation records and MutationObserver, live collections, and the hooks
// that style, layout and the JavaScript bindings hang off.
//
// EXPERIMENTAL, WORK IN PROGRESS: unimplemented API sketch; function bodies panic or return an error until built, so do not use it in applications.
//
// # Status
//
// Experimental: API sketch. Every constructor, tree operation, parser
// entry point and event dispatch panics with "unimplemented", so no
// Document can be built yet; only trivial methods work (field getters
// such as Node.ParentNode and Event.Type, Limits.WithDefaults, Error.Is
// and ListenerFunc). The exported types and doc comments are the
// proposal under review. See DESIGN.md in this directory.
//
// # Model in brief
//
// A [Document] owns its nodes. Nodes are created by the document's
// factory methods ([Document.CreateElement], [Document.CreateTextNode],
// ...) or by the HTML parser ([ParseHTML], [HTMLSink]). All node kinds
// share the [Node] header (tree links, node document, [NodeID], JS
// wrapper slot); the kind-specific types ([Element], [Text], ...) embed
// it and are reached from a *Node with [Node.AsElement] and friends.
//
// Strings are DOMStrings stored as WTF-8 Go strings: valid UTF-8 plus
// encoded lone surrogates, so values written by JavaScript round-trip.
// Offsets and lengths in the API (CharacterData, Range later) count
// UTF-16 code units, as the standard says.
//
// # Ownership and concurrency
//
// A document is single-threaded. Every document belongs to one [Agent]
// (the HTML "similar-origin window agent"), and every node, event,
// collection and observer of every document of that agent must be used
// only from the goroutine that runs the agent's event loop. Nothing in
// this package locks. The one exception is [NodeID] allocation, which is
// process-wide and atomic. Values returned to callers (strings,
// [NodeID]) are immutable and may be sent to other goroutines; nodes may
// not.
//
// # Zero values
//
// Zero values fail closed. A zero [Document], [Element] or [Node] (one
// not made by a factory) is invalid: getters return zero values and
// every mutator returns an [*Error] with code [InvalidState]. A zero
// [Limits] means the defaults; only a negative field means no limit. A
// zero [Agent] is a valid agent with no microtask hook.
package dom
