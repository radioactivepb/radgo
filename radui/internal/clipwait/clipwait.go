// Package clipwait connects the widgets' pastes across packages without
// an exported API on either side (radgo #391): package widget learns from
// package window whether a clipboard read was answered at once, and
// package widget/terminal pastes through package widget.
package clipwait

// AtHand is set by package window. It returns the answer to the newest
// Window.RequestClipboard of w (a *window.Window) when the data was at
// hand, as a window.ClipboardEvent, and takes it out of the event queue.
// Otherwise it reports false and the answer comes as an event.
var AtHand func(w any) (answer any, ok bool)

// PasteText is set by package widget. It asks for the text of the
// clipboard, or of the primary selection, for w (a widget.Widget) and
// calls paste with it: before it returns when the text is at hand, else
// once it came, with the input after it held back until then
// (widget/pastewait.go). It does not call paste when there is no text, or
// when w can no longer be typed into.
var PasteText func(w any, primary bool, paste func(string))
