// Package yaml reads and writes YAML 1.2.
//
// Parse returns documents as Node trees that keep anchors, aliases, tags,
// styles and positions; Unmarshal and Marshal map documents to Go values
// with "yaml" struct tags, in the manner of encoding/json. Plain scalars
// resolve with the YAML 1.2 core schema: only true and false are
// booleans (yes, no, on and off are strings), integers are decimal, 0o
// octal or 0x hex, and there are no sexagesimal numbers or underscores.
// Anchors and aliases, merge keys (<<), %YAML and %TAG directives,
// multi-document streams and UTF-16 and UTF-32 input are supported.
//
// Hostile input is bounded: nesting deeper than 1000 levels, alias
// expansion ("billion laughs") and recursive aliases return errors
// instead of exhausting memory or the stack. The nodes visited through
// aliases and merge keys may total at most 25 times the document's own
// node count (at least 1.7 million, at most 5 million); documents with
// few or no aliases are not limited otherwise. The bound is per document,
// not per stream: callers decoding untrusted input should limit its size.
// Duplicate mapping keys are an error. Tags beginning with "!!" in the
// local namespace (a local tag written "!%21x") are not supported.
//
// The parser is a port of libyaml's scanner and parser state machines with
// YAML 1.2's rules; it passes all 402 cases of yaml-test-suite
// (testdata/yaml-test-suite.tar.gz) for events, values and errors, and every
// parsed document survives being written and parsed again.
//
// Known limits: comments are dropped; Marshal writes block style with no
// line folding; "k: a: b"-style nested implicit keys after an implicit
// empty key (": a: b") are accepted, as in libyaml.
//
// # Status
//
// Stable: inside the v1 compatibility promise (API.md, "Stability and
// experimental packages").
package yaml
