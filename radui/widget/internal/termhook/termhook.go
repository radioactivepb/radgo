// Package termhook lets package widget/terminal reach parts of package
// widget that are not exported API: the FindBar's target list, the
// scroll bar every scrolling widget shares, the scale a Root paints at,
// and repainting less than a whole widget. Package widget fills
// NewScrollBar, Scale, Invalidate and Scrolled when it is initialised;
// package terminal appends to FindTargets and Touch in its own init. Nothing else
// may set them.
//
// The hooks exist because package widget is Stable and package terminal
// is Experimental (API.md): widget must not import terminal, and new
// exported API in widget would be inside the compatibility promise.
package termhook

import (
	"regexp"

	"git.radon.win/radon/radgo/radui/gfx"
)

// FindTarget is what a FindBar searches when its target is not one of
// package widget's own types. Its text is a sequence of lines joined by
// '\n'; offsets are byte offsets into that text. The methods mirror
// the FindBar's unexported target type. A FindTarget is read only: the
// FindBar shows no replacement field for it.
type FindTarget interface {
	// Lines calls f with each line from the one holding from to the
	// end, without its line break, and the offset where it starts,
	// until f returns false. f must not keep line.
	Lines(from int, f func(ls int, line []byte) bool)
	// Length is the length of the whole text in bytes.
	Length() int
	// Text returns bytes [a, b) of the text.
	Text(a, b int) string
	// Selection returns the selected bytes; start == end for none.
	Selection() (start, end int)
	// Show selects [start, end) and scrolls it into view.
	Show(start, end int)
	// Mark highlights every match of re, and the match cur more
	// strongly; nil clears.
	Mark(re *regexp.Regexp, cur [2]int)
	// Watch calls f after each change to the text until cancelled.
	Watch(f func()) (cancel func())
	// Widget is the widget.Widget the FindBar was given.
	Widget() any
	// SendsPrimaryF reports whether the widget passes Primary+F on to
	// a program (a terminal running one). The FindBar then also opens
	// on Primary+Shift+F, which such a widget must leave unhandled so
	// that the key reaches the bar.
	SendsPrimaryF() bool
}

// FindTargets are tried, in order, by widget.NewFindBar for a target
// that is not one of package widget's types. Each returns the target
// for w and true, or false when w is not its type.
var FindTargets []func(w any) (FindTarget, bool)

// TouchTarget is a widget outside package widget that a finger scrolls.
type TouchTarget interface {
	// Scrolls reports whether it has anywhere to scroll up or down.
	Scrolls() bool
	// OnBar reports whether (x, y), in the widget's coordinates, is on
	// its scroll bar.
	OnBar(x, y float64) bool
}

// Touch are tried, in order, by package widget for a finger on a widget
// that is not one of its own types. Each returns the target for w and
// true, or false when w is not its type.
var Touch []func(w any) (TouchTarget, bool)

// ScrollBar is the vertical overlay scroll bar of package widget (the
// one ScrollView, List and TextArea draw), driven by an owner that
// lays its content out itself. Sizes and offsets are logical pixels.
type ScrollBar interface {
	// SetSizes sets the content's height and the view's height, and
	// clamps the offset.
	SetSizes(content, view float64)
	// Offset is how far the content is scrolled up, from 0 to Max.
	Offset() float64
	// View is the view's height, as given to SetSizes.
	View() float64
	// Max is the largest offset.
	Max() float64
	// SetOffset moves to y (clamped, on a whole device pixel) and
	// reports whether it moved. It repaints the owner and ends a wheel
	// glide there.
	SetOffset(y float64) bool
	// Move moves to y like SetOffset, but leaves a running wheel glide
	// heading where it was: for an owner keeping its view in step with
	// its content.
	Move(y float64) bool
	// ScrollBy scrolls by dy, gliding when smooth.
	ScrollBy(dy float64, smooth bool) bool
	// Event handles a *widget.PointerEvent in the owner's coordinates:
	// the wheel, and hovering and dragging the bar. It reports whether
	// it used the event.
	Event(e any) bool
	// Over reports whether the owner's point (x, y) is on the bar.
	Over(x, y float64) bool
	// Dragging reports whether the pointer is dragging the bar.
	Dragging() bool
	// Paint draws the bar with a *widget.Painter over the owner.
	Paint(p any)
	// OnScroll sets the function called after the offset changes.
	OnScroll(f func())
	// OnRepaint sets a function called, instead of invalidating the
	// owner, when the offset or the bar's look changed. The owner must
	// then repaint what changed, the bar included (see Look).
	OnRepaint(f func())
	// Look returns what Paint draws, in the owner's coordinates: the
	// strip the bar always stays in, the thumb, whether the bar is hot
	// (hovered or dragged), and ok false when there is no bar to show.
	Look() (strip, thumb gfx.Rect, hot, ok bool)
}

// NewScrollBar returns a ScrollBar for owner, a *widget.Base (the
// owner's WidgetBase).
var NewScrollBar func(owner any) ScrollBar

// Scale returns the device pixels per logical pixel that root (a
// *widget.Root) paints its tree at: its host's scale times its UI scale
// (Root.SetUIScale, ZoomKeys, FollowTextScale). It is 1 for a Root with
// no host.
var Scale func(root any) float64

// Invalidate asks for the part r (its coordinates) of the widget with
// the given *widget.Base to be painted again. The widget must paint the
// rest of itself as before.
var Invalidate func(base any, r gfx.Rect)

// Scrolled tells the Root that the pixels in area (the coordinates of
// the widget with the given *widget.Base) moved by -d, so that it copies
// them and repaints only the strip scrolled into view. It returns false
// when they can't be copied; the widget must then be repainted whole.
var Scrolled func(base any, area gfx.Rect, d gfx.Point) bool
