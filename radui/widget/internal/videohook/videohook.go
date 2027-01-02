// Package videohook lets package widget/videoview do with its controls what
// has no exported API in widget. Package widget fills the variables in when it
// is initialised; nothing else may set them.
package videohook

import (
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// Fade sets how far w, a widget.Widget, and what is in it have faded: 0 is
// opaque, 1 isn't painted, though it is still in the tree and takes input.
var Fade func(w any, fade float64)

// Time writes a position in a film dur long as a SeekBar does to a screen
// reader, such as "1:05 / 9:00".
var Time func(pos, dur time.Duration) string

// Menu is widget.Root.PopupMenuAt, on owner's Root, for a menu that belongs to
// owner, a widget.Widget, and takes its theme. items is a []*widget.MenuItem.
var Menu func(owner, items any, anchor gfx.Rect, side window.PopupSide, onClose func()) (close func())
