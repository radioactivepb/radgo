// Package undojoin lets package widget/lspedit add an edit that comes
// late, such as the import a language server gives for a completion
// after it was inserted, to the undo step it belongs to, without
// exported API in radlib/text/buffer. That package fills the variable
// in when it is initialised; nothing else may set it.
package undojoin

// Last runs f and makes the first undo step that f adds to buf (a
// *buffer.Buffer) part of the step then on top of its history, so one
// undo takes both. The caller makes sure the step on top is the one f
// belongs to. f must not call Undo or Redo.
var Last func(buf any, f func())
