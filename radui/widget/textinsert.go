package widget

import (
	"strings"
	"unicode/utf8"
)

// TextInserter is implemented by widgets that take text at the caret:
// TextField, TextArea, CodeEditor and RichEditor. Pickers, symbol
// palettes and snippet menus use it, usually through the InsertText
// function, which also reports whether the text went in.
//
// Experimental: new in 0.3; it may change in 0.4.
type TextInserter interface {
	// InsertText puts s at the caret, replacing the selection, and moves
	// the caret after it, as a paste does. Each widget's own method says
	// what it does with line breaks, its limits and read-only state.
	// Call it from the UI goroutine.
	InsertText(s string)
}

// Compile-time checks: the text widgets are TextInserters.
var (
	_ TextInserter = (*TextField)(nil)
	_ TextInserter = (*TextArea)(nil)
	_ TextInserter = (*CodeEditor)(nil)
	_ TextInserter = (*RichEditor)(nil)
)

// InsertText inserts s into w at its caret, as the user's own edit, and
// reports whether w took it.
//
// For this package's text widgets (TextField, TextArea, CodeEditor and
// RichEditor) it works as their InsertText method, and reports false
// when the text did not go in: s is empty (for a RichEditor also when
// it is only U+FFFC, which stands for a picture), the widget is
// read-only, s would pass the widget's max length, or its Filter rejects a rune of s.
// Nothing is changed then: s goes in whole or not at all. For another
// TextInserter (including a type that embeds one of these widgets) it
// calls InsertText and reports true, unless the widget
// has a ReadOnly() bool method that reports true. For any other widget
// it sends s as a TextEvent (typed text) and reports whether the widget
// used it; some widgets ignore typed text while they do not have the
// focus. A disabled widget, or one inside a disabled widget, takes no
// text and reports false.
//
// The widget does not need the keyboard focus, and the focus does not
// move. A nil w reports false. Call it from the UI goroutine.
//
// Experimental: new in 0.3; it may change in 0.4.
func InsertText(w Widget, s string) bool {
	if w == nil || s == "" || w.WidgetBase().Disabled() {
		return false
	}
	switch t := w.(type) {
	case *TextField:
		return t.insertText(s)
	case *TextArea:
		return t.insertText(s)
	case *CodeEditor:
		return t.insertText(s)
	case *RichEditor:
		return t.insertText(s)
	case TextInserter:
		if ro, ok := w.(interface{ ReadOnly() bool }); ok && ro.ReadOnly() {
			return false
		}
		t.InsertText(s)
		return true
	}
	return w.Event(&TextEvent{Text: s})
}

// insertWhole inserts s at the caret over the selection as one user
// edit with its own undo step, as a paste does, or changes nothing and
// reports false: when s is empty, the editor is read-only, the filter
// rejects a rune of s, or s would make the text longer than the max
// length. Line breaks become spaces in a single-line editor, and CR LF
// and CR become LF in a multi-line one. Invalid UTF-8 becomes U+FFFD.
func (ed *editor) insertWhole(s string) bool {
	if ed.readOnly || s == "" {
		return false
	}
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "\uFFFD")
	}
	if ed.multiline {
		s = strings.ReplaceAll(s, "\r\n", "\n")
		s = strings.ReplaceAll(s, "\r", "\n")
	} else {
		s = oneLine(s)
	}
	if ed.filter != nil && *ed.filter != nil {
		f := *ed.filter
		for _, r := range s {
			if !f(r) {
				return false
			}
		}
	}
	a, b := ed.selection()
	if !ed.fitsStrict(a, b, s) {
		return false
	}
	// A composition in progress is dropped, as typed text drops it.
	ed.preedit, ed.held = "", ""
	// The checks are done: replace must not cut s again.
	ed.programEdit = true
	ed.lastKind = kindNone
	return ed.replace(a, b, s, kindNone)
}

// InsertText puts s at the caret, replacing the selection, as one edit
// with its own undo step, and moves the caret after it, as a paste
// does. OnChange is called. Line breaks in s become spaces. Nothing
// changes when the field is read-only, when s would make the text
// longer than SetMaxLength allows, or when Filter rejects any rune of
// s: s goes in whole or not at all (the InsertText function reports
// which). The field does not need the keyboard focus. Call it from the
// UI goroutine.
//
// Experimental: new in 0.3; it may change in 0.4.
func (f *TextField) InsertText(s string) { f.insertText(s) }

func (f *TextField) insertText(s string) bool {
	if !f.ed.insertWhole(s) {
		return false
	}
	f.reveal()
	return true
}

// InsertText puts s at the caret, replacing the selection, as one edit
// with its own undo step, and moves the caret after it, as a paste
// does. OnChange is called. CR LF and CR in s become LF. Nothing
// changes when the area is read-only, when s would make the text
// longer than SetMaxLength allows, or when Filter rejects any rune of s
// (a line break is '\n'): s goes in whole or not at all (the InsertText
// function reports which). The area does not need the keyboard focus.
// Call it from the UI goroutine.
//
// Experimental: new in 0.3; it may change in 0.4.
func (a *TextArea) InsertText(s string) { a.insertText(s) }

func (a *TextArea) insertText(s string) bool {
	if !a.ed.insertWhole(s) {
		return false
	}
	a.sync(true)
	return true
}

// InsertText puts s at the caret, replacing the selection, as one edit
// with its own undo step, and moves the caret after it, as a paste
// does. OnChange is called. Line breaks in s become the document's own.
// Nothing changes when the editor is read-only (the InsertText function
// reports which). The editor does not need the keyboard focus. Call it
// from the UI goroutine.
//
// Experimental: new in 0.3; it may change in 0.4.
func (c *CodeEditor) InsertText(s string) { c.insertText(s) }

func (c *CodeEditor) insertText(s string) bool {
	if c.readOnly || s == "" {
		return false
	}
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "\uFFFD")
	}
	c.preedit, c.held = "", ""
	c.paste(s)
	c.sync(true)
	return true
}

// insertText is RichEditor.InsertText for the InsertText function: as a
// user's edit, refused whole when the editor is read-only or s would
// pass the max length. RichEditor.InsertText itself is a program's
// edit and takes neither into account.
func (e *RichEditor) insertText(s string) bool {
	if s == "" || e.ReadOnly() {
		return false
	}
	if s = cleanInput(s); s == "" {
		return false
	}
	a, b := e.Selection()
	if !e.area.ed.fitsStrict(a, b, s) {
		return false
	}
	e.area.ed.preedit, e.area.ed.held = "", ""
	return e.edit(a, b, s, nil, nil)
}

// fitsStrict reports whether replacing text[a:b] with s keeps the text
// within the max length, if there is one. Unlike fits it does not let
// an over-long text through.
func (ed *editor) fitsStrict(a, b int, s string) bool {
	if ed.maxLen <= 0 {
		return true
	}
	n := utf8.RuneCountInString(ed.text) - utf8.RuneCountInString(ed.text[a:b]) + utf8.RuneCountInString(s)
	return n <= ed.maxLen
}
