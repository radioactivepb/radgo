// Package a11y describes a user interface to assistive technologies such
// as screen readers, and serves that description to the platform's
// accessibility service: AT-SPI over D-Bus on Linux, NSAccessibility on
// macOS. Elsewhere Open returns ErrUnsupported.
//
// The toolkit describes each window as a Tree of Nodes and hands a new
// tree to the Adapter whenever it changes. The adapter answers the
// assistive technology's questions from the latest tree on its own
// goroutine, sends events for what changed between trees, and passes
// the assistive technology's requests (press this button, move the
// caret) back through a callback, which runs on the adapter's goroutine:
// forward them to the UI goroutine (with window.App.Post, say).
//
// On macOS the adapter works with AppKit objects, so Update, Remove,
// Active and Close must run on the main thread (the goroutine that
// called window.NewApp), and Options.Native must give each window's
// NSView (window.Window.Native). AppKit asks the elements the adapter
// makes for what they show without calling into Go; requests come back
// as calls recorded while the window package polls, and OnRequest runs
// there, on the main thread. Open itself may run on any goroutine.
// VoiceOver and Switch Control make Active true, as does the
// environment variable RADUI_A11Y set to a true value (for Accessibility
// Inspector). RADUI_A11Y is read when Open runs, on Linux and macOS, with
// strconv.ParseBool rules: 1, t, T, true, TRUE and True turn it on; 0, f,
// F, false, FALSE, False, an empty value and anything else leave it off.
// Known gaps on macOS: hit testing reaches only the top level of a
// window (VoiceOver's cursor and keyboard navigation reach everything),
// text has no per-line or per-character geometry, and assistive
// technologies cannot set values, text or focus directly; they press,
// increment and decrement.
package a11y

import (
	"errors"

	"git.radon.win/radon/radui-go/gfx"
)

// ErrUnsupported is returned by Open where there is no accessibility
// service to talk to.
var ErrUnsupported = errors.New("a11y: no accessibility service")

// Role is what kind of thing a node is.
type Role uint8

// Role values.
const (
	RoleNone         Role = iota // not exposed; its children take its place
	RoleWindow                   // a top-level window; the root of a Tree
	RoleGroup                    // a generic container worth exposing
	RoleLabel                    // static text
	RoleHeading                  // a heading (Level gives its level)
	RoleButton                   // a push button
	RoleToggleButton             // a button that stays pressed (switch)
	RoleCheckBox
	RoleRadioButton
	RoleTextField // single-line editable text
	RoleTextArea  // multi-line editable text
	RolePassword  // a password field; its text is never exposed
	RoleSlider
	RoleProgressBar
	RoleList
	RoleListItem
	RoleTree
	RoleTreeItem
	RoleTabList
	RoleTab
	RoleTabPanel
	RoleMenuBar
	RoleMenu
	RoleMenuItem
	RoleCheckMenuItem
	RoleSeparator
	RoleDialog
	RoleAlert
	RoleComboBox
	RoleScrollView
	RoleImage
	RoleTooltip
	RoleStatusBar
	RoleLink
	RoleTable        // rows of cells under column headers
	RoleTableRow     //
	RoleTableCell    //
	RoleColumnHeader // a table's column title
	RoleSpinButton   // a number field with step buttons
	RoleSplitPane    // the divider between two resizable panes
	RoleToolBar      //
)

// State is a set of state flags.
type State uint32

// State values.
const (
	Focusable State = 1 << iota
	Focused
	Disabled
	Checkable
	Checked
	Mixed // a checkbox that is neither checked nor unchecked
	Selectable
	Selected
	Expandable
	Expanded
	Pressed
	Editable
	ReadOnly
	Multiline
	Modal
	Default     // the default button of its window or dialog
	HasPopup    // opens a menu or list
	Busy        // an indeterminate progress bar
	Active      // the window is the active one
	Offscreen   // scrolled out of view
	Horizontal  // a slider or separator's orientation
	Vertical    //
	MultiSelect // a list where several items can be selected
)

// Action is something an assistive technology can ask a node to do.
type Action uint8

// Action values.
const (
	Click Action = iota + 1 // press a button, toggle a checkbox, pick an item
	Focus
	Increment
	Decrement
	Expand
	Collapse
	ShowMenu
)

// String returns the action's name, as AT-SPI uses it.
func (a Action) String() string {
	switch a {
	case Click:
		return "click"
	case Focus:
		return "focus"
	case Increment:
		return "increment"
	case Decrement:
		return "decrement"
	case Expand:
		return "expand"
	case Collapse:
		return "collapse"
	case ShowMenu:
		return "showmenu"
	}
	return ""
}

// Value is the numeric value of a slider or progress bar.
type Value struct {
	Min, Max, Step, Now float64
	Text                string // how the value reads, if not just the number
}

// Text is the content of a text field or area. Offsets are in bytes of
// Value; the adapter converts them to what the platform counts.
type Text struct {
	Value            string
	Caret            int
	SelStart, SelEnd int // equal when nothing is selected
	// Lines, if set, are the visual lines of the text as shown, soft
	// wraps included, for character extents, hit testing and line
	// navigation.
	Lines []TextLine
}

// TextLine is one visual line of a Text. Offsets are bytes of Value.
type TextLine struct {
	Start, End int      // the line's text, without its line break
	Bounds     gfx.Rect // in the window's content area, logical units
	// X holds the caret position (window coordinates) before each byte
	// offset from Start to End, NaN where an offset is inside a
	// grapheme cluster.
	X []float64
}

// Node is one element of the interface.
type Node struct {
	ID          uint64 // unique within the tree and stable across trees
	Role        Role
	Name        string
	Description string
	States      State
	// Bounds is the node's rectangle in the window's content area, in
	// logical units.
	Bounds   gfx.Rect
	Children []uint64
	Actions  []Action
	Value    *Value // sliders and progress bars
	Text     *Text  // editable text (never set for RolePassword's content)
	Level    int    // heading level, or tree item depth from 1
}

// Tree is one window's interface. Nodes holds every node by ID; Root is
// the window's node.
type Tree struct {
	Root  uint64
	Nodes map[uint64]*Node
	Focus uint64 // the focused node, or 0

	// Prev, if set, is the tree this one was made from: Changed lists
	// the nodes added or different since (any node not listed is the
	// same *Node in both trees) and Removed those gone. An adapter that
	// was given Prev for the same window then updates in proportion to
	// the change rather than to the tree.
	Prev    *Tree
	Changed []uint64
	Removed []uint64
}

// RequestKind says what a Request asks for.
type RequestKind uint8

const (
	DoAction     RequestKind = iota + 1 // perform Action
	SetValue                            // set a Value to Number
	SetText                             // replace the text with Str
	InsertText                          // insert Str at Start
	DeleteText                          // delete Start to End
	SetSelection                        // select Start to End (a caret when equal)
)

// Request is an assistive technology's request for a node. Text offsets
// are in bytes, as in Text.
type Request struct {
	Window     uint32
	Node       uint64
	Kind       RequestKind
	Action     Action
	Number     float64
	Str        string
	Start, End int
}

// Options configures Open.
type Options struct {
	AppName string
	Toolkit string // default "radui"
	Version string
	// OnRequest receives requests, on the adapter's goroutine.
	OnRequest func(Request)
	// OnActive, if set, is called (on the adapter's goroutine) when
	// assistive technologies start or stop listening.
	OnActive func(active bool)
	// Native returns the platform's handle for window win, as
	// window.Window.Native does, or 0 if there is none. macOS needs it
	// (the adapter attaches each window's elements to its NSView); it
	// is ignored elsewhere. Called from Update, on its goroutine.
	Native func(win uint32) uintptr
}
