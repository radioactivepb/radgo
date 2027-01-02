// Package a11y describes a user interface to assistive technologies such
// as screen readers, and serves that description to the platform's
// accessibility service: AT-SPI over D-Bus on Linux, NSAccessibility on
// macOS, UI Automation on Windows. Elsewhere Open returns ErrUnsupported.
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
// makes for what they show without calling into Go, except for a part
// of a text field's text and what can be set on an element, which a
// goroutine answers from the latest tree while AppKit waits; requests come back as calls recorded while the
// window package polls, and OnRequest runs there, on the main thread. Open itself may run on any goroutine.
// VoiceOver and Switch Control make Active true, as does the
// environment variable RADUI_A11Y set to a true value (for Accessibility
// Inspector). RADUI_A11Y is read when Open runs, on Linux, macOS and Windows,
// with strconv.ParseBool rules: 1, t, T, true, TRUE and True turn it on; 0, f,
// F, false, FALSE, False, an empty value and anything else leave it off.
// Known gaps on macOS: hit testing reaches only the top level of a
// window (VoiceOver's cursor and keyboard navigation reach everything),
// and assistive technologies can set the keyboard focus and a text
// field's selection and text but not values; they press, increment and
// decrement. A
// password field gives none of its text, not even its length. A dialog's
// title and message are announced when it opens. Expand and Collapse have no NSAccessibility
// action of their own: a tree item that offers them takes VoiceOver's
// disclosure command (VO-\), which sets the row's disclosed attribute,
// and an expander's header is a disclosure triangle, which VoiceOver
// presses. Other nodes' Expand and Collapse are not offered on macOS.
// VoiceOver reads a row of a tree or table as one cell, whatever its
// columns, and only the rows in view.
//
// On Windows the adapter is a UI Automation provider, written in Go
// without cgo. It serves
// windows made by package window: Options.Native must give each
// window's HWND (window.Window.Native), and Open fails with an error
// wrapping ErrUnsupported without it. UI Automation calls the adapter
// mostly on the window's UI thread, so a program that stops polling
// leaves a screen reader waiting; answers come from the latest tree,
// and requests come back through OnRequest on a goroutine of the
// adapter's. Active is true once a UI Automation client asked for a
// window or listens for events, or when RADUI_A11Y forces it. Served:
// names, control types, states, bounds, hit testing and focus; Invoke,
// Toggle, Value, RangeValue, ExpandCollapse, Selection and
// SelectionItem; Scroll and ScrollItem; Grid, GridItem, Table and
// TableItem on tables; a Text pattern (document and selection ranges,
// reading by character, word, format, line and paragraph, and the
// attributes and links of Text.Runs); focus, property, structure,
// selection, text and alert events. Not served: row headers, and a
// cell of a row that is scrolled out of view (GetItem gives none;
// scroll to it first). A password field's value is never read. A menu,
// dropdown list or tooltip that package widget shows in a native popup
// window is served from that window, as a fragment root of its own
// whose element is the menu or list: pointing at an open menu finds
// its items, and its bounds follow the popup's monitor and scale. This
// is tested against the package's fake UI Automation, and with a real
// UI Automation client (TestWinUIAPopupE2E and the other RADUI_E2E=1
// tests) on the GitHub Windows runners (amd64, 386 and arm64) on every
// push. Those runners have no screen reader and no real user input. On a
// Windows 11 PC Narrator was heard reading a document and following
// typing in text fields, and a script checked what it says for plain
// controls and, in part, a terminal; menus, tables, the rest of
// NARRATOR_CHECKLIST.md, NVDA and Accessibility Insights have not been
// tried (issue #51).
//
// # Formatted text
//
// Text.Runs, which is Experimental, says how a text is formatted and where
// its links are, and each link is also a child node (RoleLink) of the
// text's node. Linux serves bold, italic, strikethrough, code and spelling
// errors as AT-SPI text attributes, and the links through Hypertext; it
// says nothing about headings, lists or quotes, for which AT-SPI has no
// attribute. Windows serves the same attributes, headings, lists and
// quotes as styles, and the links. macOS serves bold, italic, code,
// strikethrough, spelling errors and links in attributed strings, and
// nothing about headings, lists or quotes. With a screen reader only part
// of this has been checked: on Windows 11 Narrator reported a document's heading
// with its level and a link in a paragraph (saying "link" once too often);
// Orca 51 said "link" for a link in a Markdown list item in object
// navigation only, and VoiceOver did not say that one. The text attributes
// have not been checked with a screen reader. Package widget's RichEditor
// gives its text this way.
//
// VoiceOver does not look into static text, so the macOS adapter shows a
// label (RoleLabel) that has links as its stretches of plain text and its
// links, one after another. Those stretches take no SetSelection request.
// A label that also has the keyboard focus, or takes it, or has a
// Description, is a group named by the whole text around them.
//
// Experimental, new in 0.7: a run also says where a picture is in the
// text (TextRun.Image), and each such picture is a child node
// (RoleImage) of the text's node, tied to its place as a link is. Linux
// gives the place as the picture's Hyperlink, Windows gives it as a child of
// the ranges that hold it and as their enclosing element when they hold
// nothing else, and macOS puts it in attributed strings as the
// attachment of its characters. No screen reader check of this has run
// yet. Linux does not list pictures in the text's Hypertext, as Orca (46.1
// and 51.0, from its source) says "link" after every entry there; Orca says
// a picture's name when its node is reached, not when it reads the line.
//
// # Lists
//
// A RoleListItem's Pos and SetSize are its place in its list, from 1,
// and the list's size: Windows serves them as PositionInSet and SizeOfSet
// and Linux as the posinset and setsize attributes; the macOS adapter
// shows only a list to pick from by them, as a table (see below), and
// does not say a document's item's place. A list that takes no focus and
// has nothing to pick, such as a document's bulleted list, is AT-SPI's
// list, and others its list box. A list item may have a Text, which then
// begins with its marker, as a DocView's does. This was heard with Orca
// and VoiceOver, not with Narrator yet.
//
// On Linux a link's words stay in the text they are in, as in GTK. So
// that Orca reads them once in flat review, the link node is related to
// that text as its label (AT-SPI's label-for), unless the text is a
// RoleLabel with a name, which Orca does not look inside, or has the
// link as a picture (U+FFFC). A link's click action is named "jump" and
// every link in a text has it, also one that can't be followed, as Orca
// says a link without it as static text. A check box followed by a
// RoleLabel with the same name, or in a RoleListItem whose text is that
// name, is labelled by it, so that the name is not read twice; a link
// in such a list item is the label for the box. Orca
// releases before these rules (46, for one) still repeat the words in
// flat review.
//
// # Scrolling and tables
//
// Node.Scroll, Node.Grid and Node.Cell say how
// far a node is scrolled and where a cell is in its table, and the
// ScrollTo, ScrollBy and ScrollIntoView requests ask for a scroll. The
// Windows adapter serves them all. The macOS adapter counts rows and
// columns by them, says which column a cell of a row is in, and makes
// ScrollIntoView requests for the rows and cells it has. The Linux adapter
// ignores them and never makes those requests.
//
// Package widget adds nodes for table cells only while the Windows or the
// macOS adapter is attached, so a Linux tree has rows without cells. For
// the macOS adapter it also adds the rows of a list, tree or table that
// are up to a page out of view, with the state Offscreen: VoiceOver's
// cursor goes from row to row, and would stop at the last one in view. A
// tree, a table and a list also have their first and last row and the one
// the keyboard is on, where that cursor can jump to. A List whose rows are
// widgets then has a RoleListItem for each row, with the widgets under it
// while it is in view, and only its text (List.Text) or number else; on the
// other systems it has them for the rows in view, named by that text, else
// by what the row's widgets say.
//
// The macOS adapter shows a RoleList as a table of one column, called a
// list, if its items have Node.SetSize, because VoiceOver goes past the last
// child of a native list only where that is a table. A list whose items
// don't say how many they are, or have a Text, stays a list.
//
// # Opening and the context
//
// Open(ctx, opt) bounds only the opening with ctx, not the Adapter's
// life. On Linux, opening dials the session bus, asks it for the
// accessibility bus (which the desktop may take seconds to start),
// dials that and registers the application; on macOS it only loads the
// Objective-C runtime. If ctx is done before Open finishes, Open stops
// waiting, undoes what it did (unregisters and closes the connections
// it made) and returns an error wrapping ctx.Err(), so errors.Is(err,
// context.Canceled) or errors.Is(err, context.DeadlineExceeded) holds;
// that error never wraps ErrUnsupported, which keeps meaning "no
// service here". A ctx already done makes every platform's Open return
// that error at once, before doing anything. Once Open has returned an
// Adapter, ctx no longer matters: cancelling it later does not close
// the Adapter, which lives until Close.
//
// # When the service goes away
//
// Adapter.Done returns a channel that is
// closed when the adapter no longer serves. Close closes it on every
// platform. On Linux it is also closed when the accessibility bus goes
// away (at-spi's bus daemon crashes or is restarted). The adapter does
// not reconnect: a program that wants screen readers to find it again
// calls Close, waits for the service to be back and calls Open:
//
//	go func() {
//		<-ad.Done()
//		app.Post(accessibilityGone{ad}) // on the UI goroutine: Close, later Open
//	}()
//
// Such a goroutine also ends when the program itself calls Close, so it
// must tell the two apart (the event above is ignored for an adapter
// already closed). Package widget stops building trees for a lost bus
// and does not reconnect either.
//
// # Terminals
//
// The adapter works out what a terminal (RoleTerminal) printed from one
// tree to the next, and has the screen reader say it while the terminal is
// Tree.Focus in a window whose root is Active: an app does not Announce
// output. Output is what ends at Text.Caret, which must be at the cursor,
// with the prompt that follows it. Not said are:
//   - what the user typed, which the reader echoes itself; but on Windows,
//     with Text.Typed, a * that shows for a letter of a password is said, as
//     that stops the reader's echo of the letter;
//   - what is added to a row that has text, if the app does not fill in
//     Text.Typed, as nothing tells it from typed letters then. With it, a
//     name completed with Tab is said, a recalled command as far as it
//     differs from what was there, pasted text, and the "ok" that comes
//     after "Checking... ". Still not said are a single letter no key asked
//     for, what a key takes away, and a row that a program writes over
//     without a key, as progress bars and spinners do;
//   - what is not in the Text, such as a password typed without echo;
//   - what a full-screen program draws away from its cursor, and the
//     screen that comes back when it ends;
//   - what is at the caret again after the size or the scroll position
//     changed.
//
// On Linux the adapter sends text events and Orca decides. On Windows it
// raises the notification that Windows Terminal does (TerminalTextOutput),
// up to 50 ms after the output, and on macOS an announcement once the output
// has paused for 150 ms (or gone on for 2 seconds), since each cuts off the
// one before it. While output keeps coming, 100 rows are said, and the last
// 20 when it stops. On macOS the terminal does not tell of the value and
// caret that came with announced output: VoiceOver would read the caret's
// row over the announcement. A braille display may show the old row until
// the next change. Nor does it tell of what a shell draws in a blank
// terminal before its first prompt, which is announced after the window's
// name. What is said is tested, on Windows against the package's fake UI
// Automation; VoiceOver has read it on macOS 27, and Narrator on Windows 11
// and Windows Server 2025.
//
// VoiceOver reads a terminal that the focus comes to from the top, all of
// it. So on macOS the terminal shows only the caret's row, or the last one
// above it with text, for 1.5 seconds, counted
// anew when that row changes, and up to 6 if VoiceOver is slow to ask: VoiceOver says that row after the terminal's
// name and then stops. Its commands find the other rows once that time is
// over.
//
// # Announcements, invalid and busy states, and checking names
//
// Adapter.Announce asks the screen reader to say a status change that
// shows nowhere focusable ("3 files copied"), politely or assertively,
// as a web live region does. A node's Invalid state marks a value that
// failed validation and Busy one whose content a background task is
// still changing. Check walks a tree and reports controls without a
// name, for tests. Platform mapping: on Linux, Announce sends AT-SPI's
// object:announcement event (Orca 46 and later) and Invalid is the
// invalid-entry state; these are tested against a private D-Bus, not
// yet with Orca. On macOS, Announce posts an NSAccessibility
// announcement (Polite at medium priority, Assertive at high) and
// Invalid adds "invalid entry" to the help text, as NSAccessibility has
// no invalid property; Busy shows only on a progress bar (an
// indeterminate one). The macOS mapping of Invalid and Busy is untested
// with VoiceOver (it is built and vetted only). On Windows, Announce raises a UI
// Automation notification on the window (Polite as MostRecent,
// Assertive as ImportantMostRecent; nothing before Windows 10 1709),
// Invalid sets IsDataValidForForm to false, and Busy sets the
// AriaProperties string to "busy=true" (and hides a progress bar's
// value, as on macOS); this is tested against the package's fake UI
// Automation, and Announce was heard with Narrator, but not yet with NVDA.
// Elsewhere Announce does nothing.
//
// # When to use it
//
// Most apps never call Open: widget.Run, or widget.Access for an app's
// own loop, connects and keeps the trees current. Use a11y directly when the
// app draws its own interface with package window and gfx, and must
// describe that interface to screen readers itself. It does not draw or
// read input.
//
// # Quick start
//
//	ad, err := a11y.Open(ctx, &a11y.Options{AppName: "Sketch", OnRequest: func(r a11y.Request) {
//		app.Post(myRequest{r}) // handle it on the UI goroutine
//	},
//		Native: nativeOf, // macOS only: func(win uint32) uintptr giving the window's NSView
//	})
//	if err != nil {
//		return // ErrUnsupported, no accessibility bus, or ctx done: carry on without
//	}
//	defer ad.Close()
//	ad.Update(1, &a11y.Tree{Root: 1, Nodes: map[uint64]*a11y.Node{
//		1: {ID: 1, Role: a11y.RoleWindow, Name: "Sketch", Children: []uint64{2}},
//		2: {ID: 2, Role: a11y.RoleButton, Name: "Clear", Actions: []a11y.Action{a11y.Click},
//			Bounds: gfx.Rect{X: 10, Y: 10, W: 80, H: 30}},
//	}})
//
// Bounds and other geometry are logical pixels in the window's content
// area. Window numbers (win) are the app's own: any uint32 that names
// one window for the adapter's lifetime.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"), except for what this documentation or a
// symbol's documentation marks experimental.
package a11y

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radui/gfx"
)

// ErrUnsupported is returned by Open where there is no accessibility
// service to talk to.
var ErrUnsupported error = unsupportedError("a11y: no accessibility service")

// unsupportedError is an error with fixed text (the v0.5.0 text of
// ErrUnsupported) that also matches errors.ErrUnsupported under errors.Is.
type unsupportedError string

func (e unsupportedError) Error() string { return string(e) }

// Is reports whether target is errors.ErrUnsupported.
func (e unsupportedError) Is(target error) bool { return target == errors.ErrUnsupported }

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
	RoleAlert // a passing message that is announced (a toast)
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
	// RoleTerminal is a terminal emulator's screen: one node whose Text
	// holds the text it shows (the visible rows, and scrollback if the
	// app exposes it), one line per row, with the caret at the cursor.
	// Set Focusable and Multiline, and Editable when typing goes to it.
	// The adapters have screen readers say what it prints: see
	// "Terminals" in the package documentation.
	// AT-SPI: terminal (60), as GNOME Terminal and other VTE terminals
	// expose. macOS: AXTextArea (NSAccessibility has no terminal role),
	// as Terminal.app exposes its screen. Windows (UIA): Edit with the
	// Value (read-only) and Text patterns, like RoleTextArea (UIA has no
	// terminal control type).
	RoleTerminal
)

// State is a set of state flags.
type State uint64

// dialogWindow reports whether n is a window root served as a dialog:
// RoleWindow with the Modal state (a modal dialog in a window of its
// own).
func dialogWindow(n *Node) bool {
	return n != nil && n.Role == RoleWindow && n.States&Modal != 0
}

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
	Modal       // on a RoleWindow root: a modal dialog window, served as a dialog (AT-SPI dialog, UIA IsDialog, AXDialog)
	Default     // the default button of its window or dialog
	HasPopup    // opens a menu or list
	Busy        // an indeterminate progress bar, or content a background task is still changing
	Active      // the window is the active one
	Offscreen   // scrolled out of view
	Horizontal  // a slider or separator's orientation
	Vertical    //
	MultiSelect // a list where several items can be selected
	// Invalid says the node's value fails validation (a form field
	// whose entry was refused). AT-SPI: invalid-entry. macOS: "invalid
	// entry" is added to the node's help text (untested with VoiceOver).
	Invalid
)

// Politeness says how urgently an announcement is read (Adapter.Announce),
// as a live region's politeness does on the web.
type Politeness uint8

// Politeness values.
const (
	// Polite waits until the screen reader has finished what it is
	// saying: "3 files copied", "Saved".
	Polite Politeness = iota
	// Assertive interrupts it: errors and warnings that need attention
	// now.
	Assertive
)

// maxAnnounce is the most bytes of an announcement passed on: more is
// cut at a character boundary, so that a runaway message (a whole log)
// cannot flood the bus or the screen reader.
const maxAnnounce = 1024

// announceText returns the text an announcement passes on: s without
// leading and trailing space, cut to maxAnnounce bytes at a character
// boundary. It is "" when there is nothing to say.
func announceText(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > maxAnnounce {
		i := maxAnnounce
		for i > 0 && !utf8.RuneStart(s[i]) {
			i--
		}
		s = strings.TrimSpace(s[:i])
	}
	return s
}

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
	// Min and Max bound the value, Step is its increment (0 for any),
	// Now the current value.
	Min, Max, Step, Now float64
	Text                string // how the value reads, if not just the number
	// Quiet says that Now changed by itself, as the position of a film
	// that plays does. The screen reader is not told, which would have
	// it speak all the time the node has the focus. It reads the value
	// as it is when it asks.
	//
	// Experimental: new in 1.5.
	Quiet bool
}

// Text is the content of a text field or area, a terminal, or a label or
// heading whose text can be read piece by piece. Offsets are in bytes of
// Value; the adapter converts them to what the platform counts.
type Text struct {
	// Value is the whole text and Caret the caret's byte offset in it.
	Value            string
	Caret            int
	SelStart, SelEnd int // equal when nothing is selected
	// Lines, if set, are the visual lines of the text as shown, soft
	// wraps included, for character extents, hit testing and line
	// navigation. They are in text order (by Start) and may be only
	// the lines on screen.
	Lines []TextLine
	// Runs are the stretches of Value that look or act differently from
	// plain text: in order, not overlapping, and plain between them.
	// Adapters clamp offsets that are out of range. Leave it nil for a
	// text that has no formatting at all; an empty slice that is not nil
	// says the text can have it and has none now.
	//
	// Experimental: how it tells of pictures in the text may change (#436).
	Runs []TextRun
	// Typed, for a terminal (RoleTerminal) that takes keys, tells how
	// much of its text the user may have typed. With it, readers also say
	// what a program adds to a row that has text, such as a completed
	// name: see "Terminals" in the package documentation.
	//
	// Experimental: new in v0.7.
	Typed TypedKeys
}

// TextAttr is the set of attributes of a TextRun.
//
// Experimental: see Text.Runs.
type TextAttr uint16

// TextAttr values.
const (
	TextBold TextAttr = 1 << iota
	TextItalic
	TextStrikethrough
	TextCode       // a monospace font
	TextMisspelled // marked as misspelled or wrong
)

// TextBlock is the kind of block a TextRun is part of.
//
// Experimental: see Text.Runs.
type TextBlock uint8

// TextBlock values.
const (
	TextBlockNone TextBlock = iota
	TextBlockBulleted
	TextBlockNumbered
	TextBlockQuote
	TextBlockCode
)

// TextRun is a stretch of a Text's Value with the same attributes. Start
// and End are byte offsets.
//
// Experimental: see Text.Runs.
type TextRun struct {
	Start, End int
	Attrs      TextAttr
	// Heading is the heading level, 1 to 6, or 0.
	Heading int
	Block   TextBlock
	// Link is the ID of the RoleLink node, a child of the text's node,
	// that the run is part of, or 0.
	Link uint64
	// Image is the ID of the RoleImage node, a child of the text's
	// node, for the picture that the run stands for, or 0. The run is
	// what holds the picture's place in Value, such as U+FFFC, and the
	// node's name says what the picture shows. A run has a Link or an
	// Image: with both, only the Link counts.
	//
	// Experimental: new in 0.7.
	Image uint64
}

// TextLine is one visual line of a Text. Offsets are bytes of Value.
type TextLine struct {
	Start, End int      // the line's text, without its line break
	Bounds     gfx.Rect // in the window's content area, logical units
	// X holds the caret position (window coordinates) before each byte
	// offset from Start to End, NaN where an offset is inside a
	// grapheme cluster.
	X []float64
	// XStart, when greater than Start, is the byte offset X[0] is for:
	// X then covers only offsets XStart to XStart+len(X)-1, such as the
	// part in view of a very long line, while Start and End still give
	// the whole line, so line reading stays whole. Offsets outside X
	// have no position of their own: the adapter places one before X at
	// Bounds.X and one after X at X's last position. Bounds is then the
	// box of the part X covers. Zero (or Start) means X starts at
	// Start.
	XStart int
}

// Scroll is the scroll state of a node whose content can be larger than
// what shows. All in logical pixels. An axis scrolls only when the
// content is larger than the view on it.
//
// Only the Windows adapter serves it; the Linux and macOS adapters
// ignore it for now.
type Scroll struct {
	// X and Y are how far the content is scrolled, from its left and top
	// edge, also when RightToLeft is set.
	X, Y float64
	// ViewW and ViewH are what shows, ContentW and ContentH all there is
	// to scroll through.
	ViewW, ViewH, ContentW, ContentH float64
	// Step is one line; 0 for a default.
	Step float64
	// RightToLeft says that the content starts at its right edge, so a
	// client is told 0 percent there and 100 percent at the left edge.
	RightToLeft bool
}

// Grid makes a node with rows and columns known by number. Rows counts
// every row, also those with no node because they are out of view.
//
// The Windows and macOS adapters serve it; the Linux adapter ignores it
// for now.
type Grid struct{ Rows, Cols int }

// Cell places a table cell or column header in its Grid. Row and Col
// count from 0; Row is -1 for a column header. Spans of 0 mean 1.
//
// The Windows adapter serves it, and the macOS adapter for the cells of a
// row; the Linux adapter ignores it for now.
type Cell struct{ Row, Col, RowSpan, ColSpan int }

// Node is one element of the interface.
type Node struct {
	ID   uint64 // unique within the tree and stable across trees
	Role Role
	Name string
	// Description says more about the node, such as a setting's value or
	// a command's keys. Screen readers say it with the name, or after it.
	// On macOS and Windows a new one of the node with the focus is said too,
	// a text field's once the typing pauses, and a row with no children
	// has it in its name, which those screen readers read.
	Description string
	States      State
	// Bounds is the node's rectangle in the window's content area, in
	// logical units.
	Bounds   gfx.Rect
	Children []uint64
	Actions  []Action
	Value    *Value // sliders and progress bars
	Text     *Text  // text to go through (never set for RolePassword's content)
	Level    int    // heading level, or tree item depth from 1
	// Pos is the node's place in its list, tree or table, from 1, and
	// SetSize how many there are, also counting those with no node
	// because they are out of view; 0 when not known. The macOS adapter
	// uses them for trees, tables and lists (see "Scrolling and tables"),
	// and the Windows and Linux adapters give a list item's as its
	// position in the list.
	Pos, SetSize int

	// Refuses are the requests this node can't carry out although its
	// role, states and content suggest them. A client that asks is told
	// no, as far as the platform can say it, and OnRequest is not called.
	// The zero value refuses nothing. The adapters refuse by themselves
	// what is ruled out by the Disabled and ReadOnly states, by a text
	// without Editable and by a progress bar's value.
	//
	// It is for these nodes above all:
	//   - RoleTerminal: SetText, InsertText, DeleteText and SetSelection,
	//     unless the app can type and select for a client. On macOS an
	//     Editable terminal still says that its selection can be set, as
	//     VoiceOver reads no letter at the caret otherwise; the request is
	//     dropped.
	//   - RolePassword: InsertText, DeleteText and SetSelection. Keep
	//     SetText, which password managers use.
	//   - A slider, spin button or splitter whose value only its own keys
	//     change: SetValue.
	//
	// It has no say in DoAction: leave an action out of Actions, or the
	// Focusable state out of States, instead.
	Refuses RequestKinds
	// Not every adapter serves Scroll, Grid and Cell: see their types.
	Scroll *Scroll // set on a node that scrolls
	Grid   *Grid   // set on a table
	Cell   *Cell   // set on a table's cells and column headers
}

// placeInList is a list item's place in its list, from 1, and the
// list's size, if Pos and SetSize give them.
func placeInList(n *Node) (pos, size int, ok bool) {
	return n.Pos, n.SetSize, n.Role == RoleListItem && n.Pos > 0 && n.SetSize >= n.Pos
}

// Tree is one window's interface. Nodes holds every node by ID; Root is
// the window's node.
//
// The adapter keeps a Tree given to Update and reads it from its own
// goroutine, so a tree must not change once handed over: build a new
// one (reusing unchanged *Nodes) for the next update.
type Tree struct {
	// Root is the window's node ID, Nodes every node by ID.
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
	// ScrollTo scrolls a node that has Scroll to the offsets X and Y,
	// which the receiver clamps. NaN leaves that axis where it is.
	// Only the Windows adapter sends it.
	ScrollTo
	// ScrollBy scrolls a node that has Scroll by X to the right and Y
	// down (negative: to the left and up) from where it is when the
	// request arrives; the receiver clamps.
	// Only the Windows adapter sends it.
	ScrollBy
	// ScrollIntoView scrolls whatever holds the node until it shows,
	// without moving focus or selection. The
	// Windows adapter sends it, and the macOS one for the rows and cells
	// it has.
	ScrollIntoView

	endKinds // after the last kind
)

// Request is an assistive technology's request for a node. Text offsets
// are in bytes, as in Text.
type Request struct {
	// Window and Node name the node, Kind what is asked. Action is set
	// for DoAction, Number for SetValue, Str for SetText and InsertText,
	// Start and End for InsertText (Start), DeleteText and SetSelection.
	Window     uint32
	Node       uint64
	Kind       RequestKind
	Action     Action
	Number     float64
	Str        string
	Start, End int
	// X and Y are the new scroll offsets for ScrollTo and the distances
	// for ScrollBy, in logical pixels.
	X, Y float64
}

// Options configures Open. A nil *Options means the zero Options; Open
// copies *Options, so the caller may change or reuse it afterwards.
//
// On Linux the zero Options work, with requests dropped. On macOS and
// Windows Open fails with an error wrapping ErrUnsupported unless Native
// is set.
type Options struct {
	// AppName is the application's name as assistive technologies show
	// it. Empty means the base name of os.Args[0].
	AppName string
	// Toolkit and Version describe the toolkit. Empty Toolkit means
	// "radui"; empty Version means the radui-go module version from
	// debug.ReadBuildInfo, or "" when unknown.
	Toolkit string
	Version string
	// OnRequest receives requests (press, set text, focus...). It runs
	// on the adapter's goroutine on Linux and Windows and on the main
	// thread on macOS; forward to the UI goroutine (window.App.Post).
	// Nil drops requests; on Linux, clients are then told that a request
	// to move the caret, select, edit, focus, act or set a value failed.
	// Requests that a node refuses (Node.Refuses) do not arrive.
	//
	// On every platform, OnRequest and OnActive must not call the
	// adapter's Close or Remove, and must not block waiting for the
	// goroutine that calls Close or Remove: on some platforms those
	// wait for a callback that is running, so either would deadlock.
	// This is a portability rule; the Linux adapter tolerates Remove
	// from a callback today, but a portable app must not rely on it.
	// Hand the request to the UI goroutine and return, for example
	// with window.App.Post, which does not block.
	OnRequest func(Request)
	// OnActive, if set, is called when assistive technologies start or
	// stop listening. On Linux it runs on one of the adapter's
	// goroutines, which may not be the one OnRequest runs on, and may
	// run at the same time as OnRequest; on macOS it runs on the main
	// thread, from inside Active or while the window package polls, also
	// when the app waits for events: Poll returns only for an event, so
	// post one (window.App.Post) to be woken. On Windows it runs on the
	// goroutine OnRequest runs on, once, when a client first asks for a
	// window. The rule for OnRequest applies: do not call Close or Remove
	// from it, and do not block waiting for the goroutine that calls them.
	OnActive func(active bool)
	// Native returns the platform's handle for window win, as
	// window.Window.Native does, or 0 if there is none. macOS and
	// Windows need it (the adapter attaches each window's elements to
	// its NSView, or serves them from its HWND); it is ignored on
	// Linux. It is called from Update (and on macOS from Remove and
	// Close too), on the goroutine that calls them.
	Native func(win uint32) uintptr
}

// resolve returns a copy of *opt (the zero Options when opt is nil) with
// the empty fields that have defaults filled in.
func resolve(opt *Options) Options {
	var o Options
	if opt != nil {
		o = *opt
	}
	if o.AppName == "" && len(os.Args) > 0 {
		o.AppName = filepath.Base(os.Args[0])
	}
	if o.Toolkit == "" {
		o.Toolkit = "radui"
	}
	if o.Version == "" {
		o.Version = moduleVersion()
	}
	return o
}

// modulePath is the module whose version Options.Version defaults to.
const modulePath = "git.radon.win/radon/radgo/radui"

// moduleVersion returns radui-go's version from the build information,
// or "" when it is unknown (a development build, or no build info).
func moduleVersion() string {
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	v := ""
	if bi.Main.Path == modulePath {
		v = bi.Main.Version
	}
	for _, d := range bi.Deps {
		if d.Path == modulePath {
			v = d.Version
			if d.Replace != nil {
				v = d.Replace.Version
			}
		}
	}
	if v == "(devel)" {
		return ""
	}
	return v
}

// cancelled is Open's error when ctx is done before it finishes. It
// wraps ctx.Err(), never ErrUnsupported.
func cancelled(ctx context.Context) error {
	return fmt.Errorf("a11y: open: %w", ctx.Err())
}
