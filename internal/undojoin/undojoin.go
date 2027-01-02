// Package undojoin lets radui's editors shape the undo steps of a
// text/buffer without exported API in radlib/text/buffer. Package
// widget/lspedit adds an edit that comes late, such as the import a
// language server gives for a completion after it was inserted, to the
// step it belongs to (Last), and widget.CodeEditor types over a selection
// (Type) and at several cursors (Run, Tag). Package buffer fills the variables in when it is
// initialised; nothing else may set them.
package undojoin

// Last runs f and makes the first undo step that f adds to buf (a
// *buffer.Buffer) part of the step then on top of its history, so one
// undo takes both. The caller makes sure the step on top is the one f
// belongs to. f must not call Undo or Redo.
var Last func(buf any, f func())

// Type replaces n bytes at off in buf (a *buffer.Buffer) with text, as typing
// over a selection does: it begins an undo step, which a run of typing
// after it goes on in (MergeTyping) unless text has a line break.
var Type func(buf any, off, n int, text string)

// Kind says what the edits of Run are.
type Kind uint8

const (
	Other  Kind = iota // a step of its own
	Typing             // text typed at every cursor
	Delete             // Backspace or Delete at every cursor
)

// Run makes the edits f makes to buf (a *buffer.Buffer) one undo step that
// carries tag, and returns the tag of the step they are in. As a run of
// typing at one cursor does with MergeTyping, edits of kind Typing or
// Delete join the step on top when it was made by Run with the same kind
// and the buffer has not been sealed since; that step keeps its tag. It
// returns nil when f changed nothing or a group is open, whose step has no
// tag.
var Run func(buf any, kind Kind, tag any, f func()) any

// Tag returns the tag of the step that Undo, or with redo Redo, would take
// next, or nil.
var Tag func(buf any, redo bool) any
