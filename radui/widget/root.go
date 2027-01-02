package widget

import (
	"image"
	"math"
	"runtime"
	"slices"
	"sync"
	"time"
	"weak"

	"git.radon.win/radon/radgo/radlib/intl/locale"
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/a11ypopup"
	"git.radon.win/radon/radgo/radui/internal/lostkey"
	"git.radon.win/radon/radgo/radui/internal/render"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/window"
)

// Host is what a Root draws into and reads its size from.
// *window.Window implements it; tests and package widget/pdfexport use
// offscreen ones. The Root also looks for the optional interfaces below
// (Clipboarder, TextInputHost, AgedHost, ...) with type assertions.
type Host interface {
	// Size returns the content size in logical pixels.
	Size() (w, h int)
	// Scale returns the device pixels per logical pixel.
	Scale() float64
	// Framebuffer returns the surface to draw the next frame into, Size
	// times Scale in device pixels.
	Framebuffer() *gfx.Surface
	// Present shows what was drawn into the Framebuffer. Root.Frame
	// returns its error.
	Present() error
	// FramePending reports whether a presented frame is not yet on the
	// screen; the Root waits for it before it draws another.
	FramePending() bool
	// SetCursor sets the pointer's shape over the content.
	SetCursor(window.Cursor)
}

// Clipboarder is implemented by hosts with a system clipboard.
type Clipboarder interface {
	// SetClipboard puts text on the clipboard.
	SetClipboard(s string)
	// Clipboard returns the clipboard's text and whether it holds any.
	Clipboard() (string, bool)
}

// PrimarySelector is implemented by hosts with a primary selection (the
// middle-click paste of Linux desktops).
type PrimarySelector interface {
	// SetPrimarySelection sets the primary selection's text.
	SetPrimarySelection(s string)
	// PrimarySelection returns the primary selection's text and whether
	// there is any.
	PrimarySelection() (string, bool)
}

// TextInputHost is implemented by hosts that talk to input methods.
type TextInputHost interface {
	// EnableTextInput turns the input method on for a field, or updates
	// where the field is.
	EnableTextInput(window.TextInputSpec)
	// DisableTextInput turns the input method off.
	DisableTextInput()
}

// TextInputClient is implemented by widgets that edit text with an input
// method: the Root enables the host's text input while one has focus.
type TextInputClient interface {
	// TextInputSpec describes the field; the caret is in window
	// coordinates.
	TextInputSpec() window.TextInputSpec
	// IME applies an input method update.
	IME(e window.IMEEvent)
}

// Dragger is implemented by hosts that take part in drag and drop.
type Dragger interface {
	// AcceptDrop tells the desktop which type a drop over the window
	// would take ("" for none).
	AcceptDrop(mime string)
	// StartDrag starts dragging data (MIME type to contents) out of the
	// window and reports whether the drag began. Each drag that began
	// ends with one window.DragEndEvent, and in the order they began:
	// one still open when the next begins ends first.
	StartDrag(data map[string][]byte) bool
}

// ShortcutCapturer is implemented by hosts whose system takes some key
// presses before the app sees them, as the macOS menu bar does. A
// ShortcutEditor turns the capture on while it records.
type ShortcutCapturer interface {
	// SetShortcutCapture, while on, has every key press reach the app;
	// it reports whether the system takes any otherwise.
	SetShortcutCapture(on bool) bool
}

// DropTarget is implemented by widgets that take dropped data.
type DropTarget interface {
	// AcceptDrop returns which of the offered types the widget would
	// take at pos (its own coordinates), or "".
	AcceptDrop(mimes []string, pos gfx.Point) string
	// Drop delivers the data.
	Drop(mime string, data []byte, pos gfx.Point)
}

// Layer is a widget shown above the content: a menu, a tooltip or a
// dialog. Layers that are neither modal nor centered get a popup window
// of their own when the host is a window.Window (see Root.NativePopups),
// so they may extend past the window's edges.
//
// Push shows a layer and Pop removes it. Layers are usually made by
// Root.ShowDialog, PopupMenu, ShowPopover and ShowToast; a Layer made by
// hand needs only Widget, and its other zero fields mean a layer at the
// window's top left that nothing dismisses.
type Layer struct {
	// Widget is what the layer shows, at its measured size.
	Widget Widget
	// Anchor is the rectangle the layer attaches to, in window
	// coordinates, such as the button that opened it; Side says which
	// side of it the layer goes. Where there is no room the layer flips
	// to the other side, then slides to stay on screen (or inside the
	// window, without a popup). A zero Anchor means the point Pos.
	// In a right-to-left layer (its Widget's Direction, which it
	// inherits from Owner) Side is mirrored (window.PopupSide.Mirror):
	// PopupRight opens to the left, so submenus open toward the end of
	// the row, and PopupBelow lines up right edges, so a menu bar's menu
	// hangs from the right of its title.
	Anchor gfx.Rect
	Side   window.PopupSide
	// Pos is the layer's top left in window coordinates when Anchor is
	// zero. Ignored when Center is set.
	Pos    gfx.Point
	Center bool
	// Modal layers dim what is below and keep input from it.
	Modal bool
	// Dismiss, if set, is called when a pointer press lands outside the
	// layer (and outside any layer above it) or Escape is pressed while
	// it is the topmost layer with a Dismiss that takes the keyboard
	// (Escape never calls an Overlay's). A press outside a Modal layer
	// dismisses nothing. Dismiss usually pops the layer.
	//
	// A press that calls Dismiss is used up, also by an Overlay layer and
	// whether or not Dismiss pops the layer: there is no click-through.
	// What is under the pointer, such as another button or the text
	// field the layer belongs to, does not get the press or the focus,
	// so it takes a second click.
	Dismiss func()
	// Owner, if set, is the widget the layer belongs to, such as the
	// button that opened it: the layer inherits its theme (Base.Theme).
	// A layer with a Dismiss is dismissed when an Owner that was shown
	// at Push has left the tree or been hidden, so a context menu or a
	// popover does not outlive its dialog or page. It stays when the
	// Owner is hidden as the pointer or the focus leaves it (a button
	// that shows on hover), or was in a row that a List or GridView
	// scrolls away or builds anew.
	Owner Widget
	// Place, if set, positions the layer instead of Anchor, Pos and
	// Center: it gets the layer's measured size and the window's size
	// and returns the top left, in window coordinates. It runs on every
	// layout, so the layer follows window resizes. Such a layer is
	// always drawn inside the window, never in a popup window.
	Place func(layer, window Size) gfx.Point
	// Overlay layers take pointer input but leave the keyboard where it
	// is: Tab and Escape keep working on the layers below. Toasts and
	// floating tool panels use it. They are drawn inside the window.
	// Pushing one leaves an open tooltip open. A press outside one with
	// a Dismiss is used up, as for any layer (see Dismiss).
	Overlay bool

	// passive layers (tooltips) never take input
	passive bool
	// follow, if set, gives the Anchor again each frame, so the layer
	// moves with the widget it hangs from (a scrolled text field).
	follow func() gfx.Rect
	// anchored marks a follow set by Root.reanchor, and moved that what
	// the layer hangs from was moved with it open: it follows for good.
	anchored, moved bool

	// Shown in a popup window:
	native   bool             // asked for one
	win      popupWindow      // the popup, once open
	textLook textLook         // popupTextLook at the last Frame
	grab     bool             // it grabbed the pointer and keyboard
	origin   gfx.Point        // its top left, margin included, in window coordinates
	pw, ph   int              // its requested content size
	pside    window.PopupSide // the side it was placed on
	pdirty   bool             // its content needs painting
	focused  bool             // it has the keyboard

	// prevFocus is the focused widget when the layer was pushed; Pop
	// gives the keyboard back to it if the layer took it. Popping a
	// layer below this one hands this one that layer's prevFocus when
	// this one's points into it (or is nil).
	prevFocus Widget
	// ownerShown says Owner was shown in this Root's tree at Push: the
	// layer is dismissed once it no longer is (closeOrphans).
	ownerShown bool
	// heir, if set, stands in for an Owner that is gone (Root.heir).
	heir Widget
	// from is the layers that the input that pushed this one went to.
	from []*Layer
	// cleared is set when SetFocus(nil) was called while this was the
	// top layer taking the keyboard, and reset by focusing a widget: the
	// focus was cleared on purpose, so Pop does not restore it.
	cleared bool
	// popped, if set, runs once when Pop has removed the layer
	// (menuTookFocus).
	popped func()
}

// Root binds a widget tree to a window. Make one with NewRoot; the zero
// Root is not usable. It is not safe for concurrent use: call it from
// the goroutine that polls the window (Post hands work to it).
//
// The root owns keyboard focus: Tab order, layers taking and giving
// back the focus, and Escape. The package doc's "Keyboard focus"
// paragraph is the whole set of rules.
type Root struct {
	// FollowSystem makes the root switch between the built-in light and
	// dark palettes, and take the desktop's accent colour and text size
	// (as part of the UI scale, see SetUIScale), as the desktop's
	// appearance settings say (window.AppearanceEvent). It is
	// on by default; turn it off to choose the theme yourself. Turning
	// it back on applies the desktop's current settings at the next
	// Frame, not only at the desktop's next change; SetFollowSystem
	// applies them at once.
	//
	// While it is on, the desktop wins over the app: whenever the
	// desktop states a light or dark preference, it replaces the scheme
	// of the theme given to NewRoot or SetTheme (the Scheme passed to
	// NewTheme is then only the look until the desktop answers, and
	// where it states no preference). To show a scheme of the app's or
	// the user's choosing, turn FollowSystem off and SetTheme;
	// turning it off keeps the theme as it is.
	FollowSystem bool
	// KeepAccent keeps the theme's own accent colour while following the
	// system: only light and dark follow the desktop. Set it when the
	// accent is part of the app's brand or the user chose it.
	KeepAccent bool
	// FollowTextScale makes the desktop's text size setting
	// (window.AppearanceEvent.TextScale) part of the UI scale while
	// FollowSystem is on: the whole interface zooms with it. It is off
	// by default, as GTK and Windows apps scale their text, not their
	// whole UI, with that setting; only the user's SetUIScale counts
	// then. See SetUIScale.
	FollowTextScale bool
	// ZoomKeys makes Primary+Plus (also Primary+= and the keypad plus),
	// Primary+Minus and Primary+0 call ZoomIn, ZoomOut and ResetZoom,
	// when no widget, OnKey or menu shortcut took the key first. It is
	// off by default, so the keys stay free for apps that use them;
	// apps with a View menu can instead give its Zoom items these
	// shortcuts.
	ZoomKeys bool
	// OnUIScaleChange, if set, is called after the user's UI scale
	// changed, by SetUIScale, ZoomIn, ZoomOut, ResetZoom or ZoomKeys,
	// with the new value: the place to remember it for the next run.
	// A change of the desktop's text size does not call it.
	OnUIScaleChange func(f float64)
	uiScale         float64                // SetUIScale's; 0 means 1
	deskScale       float64                // the desktop's text scale followed; 0 means 1
	sysAccent       bool                   // the theme's accent is the desktop's
	following       bool                   // FollowSystem as the root last acted on it
	look            window.AppearanceEvent // the latest the root was handed
	hasLook         bool
	sysColor        gfx.Color // the desktop accent the root applied
	ownAccent       gfx.Color // the app's accent token from before
	// OnThemeChange, if set, is called after the theme changed, by
	// SetTheme or by following the desktop: the place to switch colours
	// the widgets do not take from the theme (a syntax theme, a chart's
	// palette).
	OnThemeChange func(t *Theme)
	// NativePopups shows menus, dropdown lists and tooltips in popup
	// windows that may extend past the window, where the host supports
	// them. It is on by default; turn it off to draw them inside the
	// window.
	NativePopups bool
	// DialogWindows makes ShowDialog, and so Alert, Confirm, Prompt,
	// wizards, DocumentController and updateprompt, show dialogs in
	// windows of their own (ShowDialogWindow) where it can, and as a
	// layer in the window where it cannot: the host is not a window,
	// the window is fullscreen, or the dialog's window does not open.
	// The zero value keeps in-window dialogs.
	DialogWindows bool
	// DialogSheets shows the Root's dialog windows (ShowDialogWindow,
	// and so every ShowDialog while DialogWindows is on) as macOS
	// sheets, attached under the window's title bar
	// (window.Options.Sheet). A sheet has no title bar and no close
	// button: give the dialog a Cancel button or OnCancel, which Escape
	// runs. With it, ShowDialog uses a sheet in a fullscreen window too.
	// It has no effect on other platforms, and none on dialogs drawn
	// inside the window. Dialogs shown from a sheet are sheets on it.
	// Off by default.
	//
	// Experimental: new in 0.6, as is window.Options.Sheet, which it sets.
	DialogSheets bool
	// Dialog windows (dialogwindow.go): the factory that opens them (nil
	// where the host cannot), whether they can be sheets there, the Roots
	// of the ones open, oldest first, and for a dialog window's own Root,
	// its owner and dialog.
	newDialogHost dialogWinFactory
	canSheet      bool
	dialogRoots   []*Root
	dlg           *dialogRoot
	// Tool windows (toolwindow.go): the factory, the Roots of the open
	// ones, oldest first, and for a tool window's own Root, its owner.
	newToolHost toolWinFactory
	toolRoots   []*Root
	tool        *toolRoot
	retiring    []*Root // closed dialogs' Roots, retired at the next Step(nil)
	// Transitions plays the built-in transitions: Tabs fade between
	// pages, an Expander slides open and closed, and toasts slide in.
	// It is off by default, so a change shows in the next frame as
	// before; the state they report (Tabs.Selected, Expander.Expanded)
	// changes at once either way. Root.Tween is the helper for an app's
	// own animations.
	Transitions bool
	// ReduceMotion keeps animation to a minimum whatever the desktop
	// says: an app's own "Reduce motion" setting. The desktop's request
	// (window.AppearanceEvent.ReduceMotion) applies whether or not this
	// is set, and whether or not FollowSystem is on. See ReducedMotion.
	ReduceMotion bool
	reducedLast  bool       // ReducedMotion at the last Frame
	textLook     textLook   // hostTextLook at the last Frame
	screen       gfx.Canvas // the framebuffer or canvas being painted, in Frame only

	host      Host
	toasts    *toastStack
	postMu    sync.Mutex
	posted    []func()
	tasks     []*Task      // started by Go, not finished; UI goroutine
	tasksOff  bool         // the window closed: Go starts tasks cancelled
	newPopup  popupFactory // nil where the host has no popups
	ptrWin    *window.Window
	mainFocus bool
	theme     *Theme
	kept      map[weak.Pointer[editor]]struct{} // removed, with their layouts (keepText)
	text      *text.Renderer
	content   Widget
	layers    []*Layer
	// actingIn is the layers that the input being handled went to.
	actingIn []*Layer
	// leaving is set while the pointer or the focus moves, for
	// Base.hidByLeave; pointing for the pointer only.
	leaving, pointing bool
	// titleBar is the TitleBar that last gave the window its title bar
	// areas; it adds the layers over it after each layout and Pop.
	titleBar *TitleBar

	needLayout bool
	dirty      bool
	damaged    region
	// backdrop is the window below the top modal layer, blurred, while
	// Theme.ScrimBlur is set; backdropOK says it is current.
	// A canvas that can (render.BackdropCanvas) keeps it itself, and
	// backdropKept says that that one is current.
	backdrop     *gfx.Surface
	backdropOK   bool
	backdropKept bool
	// hist holds the damage of the last frames, newest first, for
	// redrawing framebuffers that are older than the last frame.
	hist      [3]region
	shadows   shadowCache
	histN     int
	lastW     int
	lastH     int
	lastScale float64
	lastZoom  float64

	hoverMoved bool // something scrolled since the last updateHover

	focus      Widget
	hover      []Widget // pointer chain, outermost first
	hoverGen   int      // counts updateHover runs, so one can tell it was overtaken
	capture    Widget
	scrollTook Widget    // took the latest finger scroll (scrollEnd)
	buttons    buttonSet // held, as far as the window's events say
	heldMsgs   []heldMsg // blurCheck
	pointer    gfx.Point
	inWindow   bool
	winFocus   bool
	keyLost    bool // the key release being handled is not the user's
	mods       window.Mods
	cursor     window.Cursor
	lastClick  struct {
		at      time.Time
		pos     gfx.Point
		button  window.Button
		count   int
		presses uint64 // every press so far, to tell whether one came since
	}

	pressLayers int // layers open when the buttons went down
	// pressWin is the popup the buttons went down on, nil for the
	// window itself. A popup that closes while they are held never
	// gets their release (issue #88), so closing it ends the press.
	pressWin popupWindow
	shifts   []shift
	touch    rootTouch // touch pans, pinches and long presses (touch.go)

	timers  []*timer
	timerID int
	anims   []*animator
	unseen  uint64    // changes that needed no paint, for accessStamp
	animAt  time.Time // when Deadline asks for them; zero: once the host is ready
	// clock gives the time for timers, animations and Deadline; nil
	// means time.Now. Tests set it to step frames at a fixed rate, so
	// what they count does not depend on how fast the machine runs.
	clock func() time.Time

	// pressing is set while a press of a button or finger is handled.
	pressing bool
	// unshown is the focused widget when a press gave it the focus
	// without scrolling to it, until the user types (showTyping).
	unshown Widget

	// focusWatched are the FocusWithinWatchers that have had the focus,
	// and focusLost says the focused widget left the tree since the
	// focus last moved (focuswithin.go).
	focusWatched []focusWatch
	focusLost    bool

	tipTimer func()
	tipLayer *Layer
	tipFor   Widget
	// tipMute gets no tooltip until the pointer has left it (muteTip).
	tipMute Widget

	clipboard string // used when the host has no clipboard
	// clipData is SetClipboardData's data when the host has no
	// clipboard (clipboard holds its text); nil after SetClipboard.
	clipData map[string][]byte
	primary  string

	tiSent    bool
	tiLast    window.TextInputSpec
	tiPreedit string // the preedit last sent to the focused client

	// commits holds the commits of compositions ended by a focus move or
	// by the focused client leaving the tree, delivered when the
	// outermost hold ends (see endComposition); batch counts the holds.
	commits []func()
	batch   int

	dialogs map[int]func(window.FileDialogEvent)
	// clipReads are RequestClipboard's callbacks by ID.
	clipReads map[int]func(window.ClipboardEvent)
	// pastes are the widgets' pastes on their way, held the input that
	// waits for them, and heldDue when that has waited long enough, with
	// heldWake cancelling the timer for it (pastewait.go).
	pastes    []*pasteWait
	held      []heldInput
	heldDue   time.Time
	pasteCame time.Time // when a paste that was waited for came
	heldWake  func()
	// focusMoves counts the focus moves, less those that held input made
	// when it was played.
	focusMoves int

	accessWidgets map[uint32]Widget
	// The last accessibility tree and its build's bookkeeping.
	accTree     *a11y.Tree
	accTops     []Widget // the top-level widgets it walked
	accEpoch    uint64   // bumped to rebuild everything
	accBuild    uint64
	accWinFocus bool
	accZoom     float64 // the UI scale the last tree was built at
	accList     *List   // whose highlighted row had the focus in it
	accChanged  []uint64
	accRemoved  []uint64
	accVanished []Widget
	accDetached []uint64 // nodes of widgets that left since the last build

	// Tables' cells (accessscroll.go).
	accCells      bool              // make nodes for them (every system)
	accMore       bool              // make nodes for rows just out of view (macOS)
	accCellTables map[uint32]*Table // the high half of a cell's ID to its table

	accPopups  []a11ypopup.Popup // the native popups of the last tree
	accPopSent []a11ypopup.Popup // the popups last given to a11ypopup.Set
	paints     uint64            // frames painted, so Run knows when to refresh the accessibility tree
	acc        *Access           // the Access the root was added to, or nil
	accessWin  uint32            // this root's window number in acc
	accSent    uint64            // accessStamp of the tree last sent to acc, 0 for none
	stepped    bool              // Step(nil) has run
	lastRegion gfx.Rect          // box around what the last frame repainted, for tests
	lastRects  region            // what the last frame repainted

	// announced holds the Announce calls that the next Step(nil) passes
	// to acc.
	announced []announcement

	dropMimes  []string
	dropTarget Widget
	dropMime   string
	drag       *Drag   // the drag running inside the window (BeginDrag)
	handed     []*Drag // drags the host has not ended yet, oldest first; nil for one of StartDrag
	over       *Drag   // a drag through the desktop over the window
	// refused are the widgets that did not take over when they were last
	// asked (dropareas.go).
	refused map[Widget]bool
	// A drop let go whose data is still to come (DropEvent.Released),
	// and what it was let go on: apart from dropTarget and over, which
	// the drags that run meanwhile use.
	late       *Drag
	lateTarget Widget

	closeHooks []*closeHook // AfterClose's, until the window closes
	// navKeys holds the keypad keys down whose press was sent again as a
	// navigation key, and that key, for their release.
	navKeys map[window.Key]window.Key

	menus nativeMenuState // the MenuBar shown in the system menu bar (nativemenu.go)
	acts  actionState     // registered actions and the buttons showing actions (action.go)

	// OnKey sees key events no widget consumed. Return true to stop
	// the default handling (menu bar shortcuts, then the shortcuts of
	// actions registered with AddActions, then Tab moves focus, the
	// Menu key and Shift+F10 open the focused widget's context menu,
	// Escape dismisses a layer).
	//
	// A press that types a character into the focused text widget (a
	// TextInputClient that is not read-only) runs no shortcut: a menu
	// item or action bound to "N" or "Space" waits until the keyboard is
	// elsewhere. OnKey still sees it.
	//
	// A keypad key keeps its own Key (KeyKP7) here and in every widget
	// and shortcut first. When none of them used a press that navigates
	// (KeyEvent.NavKey, such as Home with Num Lock off), it is sent again
	// with the navigation key: to the focused widget and its ancestors,
	// then OnKey and the shortcuts. So OnKey can see one press twice, and
	// widgets get the release under both names too. macOS's keypad has no
	// Num Lock, so there this never happens.
	OnKey func(e *KeyEvent) bool
	// OnClose is called when the user asks to close the window; return
	// false to keep it open. Nil closes.
	OnClose func() bool
	// OnEvent receives the events the root has no use for, such as the
	// app's own events sent with window.App.Post. radui's own internal
	// events (the loop's wake-ups and the accessibility events an
	// Access posts) never reach it.
	OnEvent func(window.Event)
	// OnFrame, if set, is told of each frame Frame paints in the window,
	// after presenting it: for profilers and debugging tools such as
	// widget/inspect. A tool that sets it keeps the old value and calls
	// it too. Frames of popup windows are not reported.
	OnFrame func(FrameInfo)

	// keepWindow, if set, is told of each resize and state change of the
	// host window (StateKeeper.Window).
	keepWindow func(resize bool)

	locale *locale.Tag // nil until asked: the environment's
	// localeSet is true once SetLocale (or the App's) gave the locale:
	// built-in text then follows it rather than LC_MESSAGES.
	localeSet bool
	textTag   *locale.Tag // the environment's LC_MESSAGES locale; nil until asked
	app       *App        // the App that serves the root, nil for NewRoot's
	set       *rootSet    // the set of the loop that last served it (Run, RunWith, an App), or nil
	retired   bool        // its App's loop has let go of it; guarded by postMu
	strings   *Strings    // SetStrings as given; nil means none
	strTab    *Strings    // Strings' result: strings over the locale's table; nil until asked
	// stringsHooks run after SetStrings (a DocumentController's title).
	stringsHooks []stringsHook
	dir          Direction // SetDirection; DirInherit means DirLTR

	wizards []*Wizard // attached, for syncWizards
}

// NewRoot returns a Root drawing into h with theme t; neither may be
// nil. FollowSystem and NativePopups start on, so t's Scheme holds only
// until the desktop states a light or dark preference (see
// FollowSystem); call SetFollowSystem(false) to keep it.
func NewRoot(h Host, t *Theme) *Root {
	r := &Root{host: h, theme: t, text: text.NewRenderer(), needLayout: true, dirty: true, winFocus: true, mainFocus: true,
		FollowSystem: true, following: true, NativePopups: true}
	if _, ok := h.(*window.Window); ok {
		r.newPopup = windowPopups
		r.newDialogHost = windowDialogs
		r.canSheet = runtime.GOOS == "darwin"
		r.newToolHost = windowTools
	}
	r.seedDeskScale()
	return r
}

// SetFollowSystem turns FollowSystem on or off. Turning it on applies
// the desktop's current appearance at once (the latest
// window.AppearanceEvent the Root was handed, else the window App's
// Appearance), so Theme returns the desktop's look when it returns and
// OnThemeChange has been called if the theme changed. This holds when
// FollowSystem was on already, too: a theme set with SetTheme since
// gives way to the desktop's. Turning it off keeps the current theme;
// call SetTheme after it to choose one. See FollowSystem for how the
// desktop's scheme and the theme's combine.
func (r *Root) SetFollowSystem(on bool) {
	r.FollowSystem = on
	if on {
		r.following = false // apply again even if already on
	}
	r.syncFollow()
}

// Window returns the window the Root draws into, or nil when its Host
// is not a *window.Window (an offscreen host). Window().App() is the
// app it belongs to.
func (r *Root) Window() *window.Window {
	w, _ := r.host.(*window.Window)
	return w
}

// Close asks to close the Root's window, as the window's close button
// does: OnClose is asked first, and when it is nil or returns true the
// window closes and the Root leaves its Access. Run returns once the
// last window has closed, so in a one-window app Close is Quit. To
// close without asking OnClose, call Window().Close(): a "Discard"
// button in a dialog that OnClose shows to confirm must do that, as
// Close would ask OnClose, and show the dialog, again:
//
//	root.OnClose = func() bool {
//		if !unsaved {
//			return true
//		}
//		d := widget.NewDialog("Unsaved changes", widget.NewLabel("Discard them?"))
//		d.AddCancelButton("", nil)
//		d.AddButton("Discard", widget.ButtonDanger, func() bool {
//			root.Window().Close() // not root.Close
//			return true
//		})
//		root.ShowDialog(d)
//		return false // the dialog decides
//	}
//
// On a Host that is not a *window.Window, Close calls the Host's Close
// method, if it has one, when OnClose allows, and asks OnClose on every
// call. On a window, Close does nothing once the window is closed.
// Call it on the UI goroutine, from a callback such as a button's or a
// menu item's.
func (r *Root) Close() {
	if w := r.Window(); w != nil && w.Closed() {
		return
	}
	if r.OnClose != nil && !r.OnClose() {
		r.closeRefused()
		return
	}
	r.closeHost()
}

// closeRefused notes that OnClose kept the window open: a quit
// (window.QuitEvent) still waiting for the windows to close is called
// off, as AppKit does when a window refuses.
func (r *Root) closeRefused() {
	if r.app != nil {
		r.app.set.quitAsked = false
		r.app.set.refused = true
	}
}

// closeHost closes the Root's window (or a Host with a Close method)
// and takes the Root out of its Access.
func (r *Root) closeHost() {
	r.closeDialogRoots() // before the window that owns them
	if c, ok := r.host.(interface{ Close() }); ok {
		r.cancelTasks()
		c.Close()
		r.endDragClosed()
		if !r.hostClosed() {
			r.runAfterClose() // the Root cannot see that such a Host closed
		}
	}
	// A Root without a window stays, for the dialogs it shows later.
	if r.acc != nil && !r.windowless() {
		r.acc.remove(r)
	}
}

// Host returns the Host the Root was made with: the window, or an
// offscreen host for tests and printing.
func (r *Root) Host() Host { return r.host }

// Theme returns the Root's current theme. It changes with SetTheme, and
// with the desktop when FollowSystem is on.
func (r *Root) Theme() *Theme { return r.theme }

// SetTheme switches themes and repaints everything.
func (r *Root) SetTheme(t *Theme) {
	r.theme = t
	r.dropKept()
	r.relayoutAll()
	if r.OnThemeChange != nil {
		r.OnThemeChange(t)
	}
}

func (r *Root) relayoutAll() {
	r.accEpoch++ // the theme's names and states may differ
	all := []Widget{}
	if r.content != nil {
		all = append(all, r.content)
	}
	for _, l := range r.layers {
		all = append(all, l.Widget)
	}
	for _, w := range all {
		themeChanged(w)
	}
	r.needLayout, r.dirty = true, true
	r.damageAll()
}

// Locale returns the locale widgets use for dates, numbers and names,
// such as the month names and week layout of a Calendar. It defaults to
// the environment's (LC_ALL, LC_TIME or LANG, see locale.FromEnv).
//
// Built-in text (Strings) has its own default: the environment's
// messages locale (the LANGUAGE list, then LC_ALL, LC_MESSAGES or LANG,
// as gettext reads them), so a desktop set to English messages with
// another language's dates keeps English text. Once SetLocale is called
// both follow its locale. On Windows and macOS these variables are
// usually unset, so both default to en-US there: an app that wants the
// user's language calls SetLocale for now.
func (r *Root) Locale() locale.Tag {
	if r.locale == nil {
		t := locale.FromEnv("LC_TIME")
		r.locale = &t
	}
	return *r.locale
}

// SetLocale changes the locale, for dates and numbers and for built-in
// text (see Strings), and lays everything out again.
func (r *Root) SetLocale(t locale.Tag) {
	r.locale, r.localeSet = &t, true
	r.strTab = nil
	r.notifyStrings()
}

// textLocale is the locale of built-in text: SetLocale's once it was
// called, else the environment's messages locale (see Locale).
func (r *Root) textLocale() locale.Tag {
	if r.localeSet {
		return r.Locale()
	}
	if r.textTag == nil {
		t := locale.FromEnv("LC_MESSAGES")
		r.textTag = &t
	}
	return *r.textTag
}

// Content returns the widget tree set by SetContent, or nil.
func (r *Root) Content() Widget { return r.content }

// SetContent makes w the root of the widget tree, detaching the old one
// (which the caller may reuse), and relayouts. A nil w leaves the window
// empty.
func (r *Root) SetContent(w Widget) {
	r.hold()
	defer r.release()
	if r.content != nil {
		detach(r.content, r)
	}
	r.content = w
	if w != nil {
		w.WidgetBase().parent = nil
		attach(w, r)
	}
	r.needLayout, r.dirty = true, true
	r.damageAll()
}

// windowRect is the window's content area in the Root's logical pixels:
// the host's size divided by the UI scale.
func (r *Root) windowRect() gfx.Rect {
	w, h := r.host.Size()
	z := r.zoom()
	return gfx.Rect{W: float64(w) / z, H: float64(h) / z}
}

// fullRect is windowRect grown to whole device pixels: what a frame
// paints. Under a UI scale the window's logical size times the scale
// can fall a rounding error short of the framebuffer's last row or
// column, which must still be painted.
func (r *Root) fullRect() gfx.Rect { return alignOut(r.windowRect(), r.scale()) }

func (r *Root) damage(rect gfx.Rect) {
	if r.blurModal() >= 0 {
		// Behind a blurred scrim, a change spreads as far as the blur.
		rect = rect.Inset(-math.Ceil(3*r.theme.ScrimBlur + 2))
	}
	if !r.shows(rect) {
		return
	}
	r.damaged = r.damaged.add(rect)
	r.dirty = true
	r.backdropOK, r.backdropKept = false, false
}

// shows reports whether a change in rect needs a frame: not when it is
// outside the window. When something scrolled since the last frame, what is
// outside now may have been in view in that frame, whose pixels are copied:
// shiftDamage must hear of it.
func (r *Root) shows(rect gfx.Rect) bool {
	if len(r.shifts) > 0 || !rect.Intersect(r.fullRect()).Empty() {
		return true
	}
	r.unseen++
	return false
}

// damageAll repaints the whole window.
func (r *Root) damageAll() {
	r.damaged = region{r.fullRect()}
	r.dirty = true
	r.backdropOK, r.backdropKept = false, false
}

// damageFrom records damage from a widget under top, a tree's root.
// Damage within a layer above a blurred scrim leaves the blurred
// backdrop as it is.
func (r *Root) damageFrom(top Widget, rect gfx.Rect) {
	if m := r.blurModal(); m >= 0 {
		for _, l := range r.layers[m:] {
			if l.Widget == top {
				if r.shows(rect) {
					r.damaged = r.damaged.add(rect)
					r.dirty = true
				}
				return
			}
		}
	}
	r.damage(rect)
}

// Invalidate repaints the whole window.
func (r *Root) Invalidate() { r.damage(r.fullRect()) }

// --- layers ---

// Push shows l above the content and every layer already shown. The Root
// takes l.Widget into its tree, and on a platform with popups opens it as
// one when Root.NativePopups allows (see Layer). Pop removes it.
//
// A layer that takes the keyboard (not an Overlay, not a tooltip)
// remembers the focused widget for Pop. A Modal layer also clears the
// focus when it is on a widget below the layer, so keys cannot reach
// what the layer covers; Tab then moves into the layer. It closes the
// menus that are open, which would lie over it or be stuck below it, and
// dismisses the popovers, except those that the user's input opened it
// from: a button in a popover that asks "Delete?", also once a task
// (Go) or file dialog that the button started is done, but not from a
// goroutine's Post. Push
// does not focus anything in the layer itself: call Focus on one of its
// widgets, or let the user press Tab.
func (r *Root) Push(l *Layer) {
	if l.Modal {
		r.closeMenus(func(*Layer) bool { return true })
		r.dismissUnderModal()
	}
	o := l.Owner
	l.ownerShown = o != nil && o.WidgetBase().root == r && shownInTree(o)
	// Only those still shown, so that a chain of dialogs holds none back.
	l.from = slices.DeleteFunc(slices.Clone(r.actingIn), func(x *Layer) bool { return !r.hasLayer(x) })
	if !l.passive && !l.Overlay {
		l.prevFocus = r.focus
	}
	r.layers = append(r.layers, l)
	lb := l.Widget.WidgetBase()
	lb.parent, lb.owner = nil, l.Owner
	attach(l.Widget, r)
	l.native = r.wantsPopup(l)
	l.pdirty = true
	r.needLayout = true
	if l.Modal {
		r.damageAll() // the scrim
		// Keys must not reach a widget below a modal layer.
		if r.focus != nil && !r.inLayers(r.focus, len(r.layers)-1) {
			r.setFocus(nil)
		}
	} else {
		// A layer shown again at its old place keeps its rect, so
		// SetRect would not damage it.
		l.Widget.WidgetBase().Invalidate()
	}
	if !l.passive {
		// An overlay layer (a toast, the inspector) leaves an open
		// tooltip alone: it does not take the keyboard, and a pointer
		// it now covers is handled by updateHover like any move.
		if !l.Overlay {
			r.muteTip(r.hover)
			r.hideTooltip()
		}
		r.updateHover()
	}
}

// closeMenus closes the open menus, submenus included, whose layer which
// picks.
func (r *Root) closeMenus(which func(*Layer) bool) {
	for _, l := range slices.Clone(r.layers) {
		if m, ok := l.Widget.(*menu); ok && m.parent == nil && r.hasLayer(l) && which(l) {
			m.onDone()
		}
	}
}

// Pop removes l and detaches its widget.
//
// The focus goes back to the widget that had it when l was pushed if
// the focus was inside l, or is nil and was not cleared on purpose
// (SetFocus(nil)) while l was the top layer taking the keyboard. That
// widget must still be in the tree, visible, enabled and not below
// another modal layer; otherwise the focus stays cleared. A focus
// elsewhere, such as in a layer above l, is left alone.
//
// When l is not the top layer, the next keyboard-taking layer above it
// takes over l's saved focus if its own pointed into l or was nil, so
// closing layers out of order still ends on a widget that can have the
// keyboard. Popping a layer that is not shown does nothing.
func (r *Root) Pop(l *Layer) {
	if !slices.Contains(r.layers, l) {
		return
	}
	r.hold()
	defer r.release()
	if l.win != nil {
		// This may cancel a press, whose handler can pop layers itself,
		// l included.
		r.closePopup(l)
	} else {
		r.damage(l.Widget.WidgetBase().WindowRect().Inset(-overflowMargin))
	}
	if l.Modal {
		r.damageAll()
	}
	i := slices.Index(r.layers, l)
	if i < 0 {
		return
	}
	// Ask before l leaves r.layers and its widgets leave the tree.
	inL := func(w Widget) bool { return w != nil && r.inLayers(w, i) && !r.inLayers(w, i+1) }
	focusIn := inL(r.focus)
	for _, up := range r.layers[i+1:] {
		if up.passive || up.Overlay {
			continue
		}
		if up.prevFocus == nil || inL(up.prevFocus) {
			up.prevFocus = l.prevFocus
		}
		break
	}
	// A new slice: a handler that runs in a loop over the layers may pop
	// one, and slices.Delete would leave a nil at the loop's end.
	r.layers = slices.Concat(r.layers[:i], r.layers[i+1:])
	detach(l.Widget, r)
	r.dirty = true
	if p := l.prevFocus; p != nil && (focusIn || (r.focus == nil && !l.cleared)) &&
		canFocus(p, r) && r.inScope(p) {
		// A press outside a popup closes it: that must not scroll.
		r.setFocusReveal(p, !r.pressing)
	}
	l.prevFocus, l.cleared = nil, false
	r.publishTitleBar()
	if !l.passive { // a tooltip is never under the pointer
		r.updateHover()
	}
	if done := l.popped; done != nil {
		l.popped = nil
		done()
	}
}

// Layers returns the layers, bottom first.
func (r *Root) Layers() []*Layer { return r.layers }

// --- focus ---

// Focus returns the focused widget, or nil.
func (r *Root) Focus() Widget { return r.focus }

// SetFocus moves keyboard focus to w (nil clears it). If the field that
// had the focus was composing with an input method, the composed text is
// committed into it and its OnChange is called before SetFocus returns;
// inside an event handler (see Handle) that happens when the handler
// returns instead. Clearing the focus while a layer has the keyboard is
// on purpose: Pop of that layer then leaves the focus cleared.
//
// Every ScrollView around w scrolls to show it. A press of a pointer
// button or finger moves the focus without scrolling.
//
// A w that is hidden or disabled, itself or through an ancestor, gets no
// input, so the focus stays where it is: show or enable it first.
func (r *Root) SetFocus(w Widget) { r.userFocus(w, true) }

// pressFocus is SetFocus for the moves a press makes, by the Root or by
// a widget's own handling of it. Scrolling then would move the content
// under the pointer before the release, which would miss what was
// pressed (#168). Outside a press it scrolls as SetFocus does, so a
// method reached both ways (an editor opened by a double click or F2)
// can call it.
func (r *Root) pressFocus(w Widget) { r.userFocus(w, !r.pressing) }

// userFocus is SetFocus; reveal as for setFocusReveal.
func (r *Root) userFocus(w Widget, reveal bool) {
	if w != nil && !takesInput(w) {
		return
	}
	if !reveal && w != nil && w != r.focus {
		defer func() {
			if r.focus == w {
				r.unshown = w
			}
		}()
	}
	if c := r.dialogRootOf(w); c != nil {
		c.userFocus(w, reveal) // a widget in one of r's dialog windows
		return
	}
	if l := r.keyLayer(); l != nil {
		l.cleared = w == nil
	}
	r.setFocusReveal(w, reveal)
}

// keyLayer returns the top layer that takes the keyboard, or nil.
func (r *Root) keyLayer() *Layer {
	for i := len(r.layers) - 1; i >= 0; i-- {
		if l := r.layers[i]; !l.passive && !l.Overlay {
			return l
		}
	}
	return nil
}

// setFocus is SetFocus for the Root's own moves, which say nothing about
// what the user wants.
func (r *Root) setFocus(w Widget) { r.setFocusReveal(w, true) }

// editState is what typing changes in a text widget: the selection (its
// fixed end and the caret), the text (or the version of its buffer) and
// the text that an input method composes.
type editState struct {
	anchor, caret int
	text          string
	version       uint64
	preedit       string
}

// showTyping returns a function to call once the focused widget has
// handled a key or typed text: if that edited a text widget or moved its
// caret, and a press had focused it without scrolling, the ScrollViews
// around it scroll to the caret, so that nobody types out of sight. That
// happens once, as the user may scroll away afterwards. Other keys
// (Ctrl+C) and empty input method updates change nothing in the widget.
func (r *Root) showTyping() func() {
	w := r.unshown
	c, ok := w.(interface{ CaretRect() gfx.Rect })
	if !ok || w != r.focus {
		return func() {}
	}
	// Not the caret's place alone: that stays the same while a long line
	// scrolls under it, or while an input method composes.
	state := func() any {
		if e, ok := w.(interface{ editState() editState }); ok {
			return e.editState()
		}
		cr, wr := c.CaretRect(), w.WidgetBase().WindowRect()
		return gfx.Point{X: cr.X - wr.X, Y: cr.Y - wr.Y}
	}
	was := state()
	return func() {
		if r.unshown != w || w != r.focus || state() == was {
			return
		}
		r.unshown = nil
		for p := w.WidgetBase().parent; p != nil; p = p.WidgetBase().parent {
			if sv, ok := p.(*ScrollView); ok {
				sv.showRect(c.CaretRect())
			}
		}
	}
}

// setFocusReveal is setFocus; reveal says whether the scrolling ancestors
// scroll to show w. A press (see pressFocus) and a focus move the user
// did not ask for (a List taking it from a row that scrolled away) pass
// false.
func (r *Root) setFocusReveal(w Widget, reveal bool) {
	r.focusLost = false
	if w == r.focus {
		return
	}
	r.focusMoves++
	// The commit of old's composition runs user code (OnChange), so it
	// is queued and delivered by release: once the focus has fully
	// moved, and after the event or tree change this move is part of. A
	// Focus call from OnChange is then an ordinary focus move. The
	// deferred release also delivers it when a FocusEvent handler
	// panics, so the text the user saw is not lost.
	r.hold()
	defer r.release()
	defer r.leave(r.pointing)()
	if old := r.focus; old != nil {
		r.endComposition(old)
		r.focus = nil
		old.WidgetBase().focused = false
		old.Event(&FocusEvent{false})
		old.WidgetBase().Invalidate()
		// The focus-out handler ran user code (a SpinBox commits and
		// calls OnChange) that may have moved the focus itself. That
		// later, nested move wins: going on would leave two widgets
		// focused (#210).
		if r.focus != nil {
			return
		}
	}
	r.unshown = nil
	if w != nil && w.WidgetBase().root == r {
		r.focus = w
		w.WidgetBase().focused = true
		r.noteFocus(w)
		w.Event(&FocusEvent{true})
		w.WidgetBase().Invalidate()
		// A focus-in handler that moved the focus on has unfocused w
		// through the nested move; w is then not revealed.
		reveal = reveal && r.focus == w
		// Every scrolling ancestor, innermost first, so a field in a
		// view nested in another shows.
		for p := w.WidgetBase().parent; reveal && p != nil; p = p.WidgetBase().parent {
			if s, ok := p.(scroller); ok {
				s.ScrollIntoView(w)
			}
		}
	}
}

// canFocus reports whether w can take the keyboard now: focusable,
// in r's tree, and neither it nor an ancestor hidden or disabled.
func canFocus(w Widget, r *Root) bool {
	b := w.WidgetBase()
	if !b.focusable || b.root != r || r == nil {
		return false
	}
	return takesInput(w)
}

// takesInput reports whether neither w nor an ancestor is hidden or
// disabled.
func takesInput(w Widget) bool {
	for ; w != nil; w = w.WidgetBase().parent {
		if b := w.WidgetBase(); b.hidden || b.disabled {
			return false
		}
	}
	return true
}

// focusKeeper is a widget a click on which leaves the keyboard focus
// where it is (a TextField's suggestion list).
type focusKeeper interface{ keepsFocus() bool }

// keepsFocus reports whether w or an ancestor is a focusKeeper that
// keeps the focus.
func keepsFocus(w Widget) bool {
	for ; w != nil; w = w.WidgetBase().parent {
		if k, ok := w.(focusKeeper); ok && k.keepsFocus() {
			return true
		}
	}
	return false
}

// inMenuBar reports whether w is a menu bar or inside one.
func inMenuBar(w Widget) bool {
	for ; w != nil; w = w.WidgetBase().parent {
		if _, ok := w.(*MenuBar); ok {
			return true
		}
	}
	return false
}

// commandMods reports whether e has Control, Alt or Super held. Widgets
// whose keys take no such modifier leave those presses to the
// application and the widgets around them (Ctrl+Page Down for Tabs).
func commandMods(e *KeyEvent) bool {
	return e.Mods&(window.ModCtrl|window.ModAlt|window.ModSuper) != 0
}

// inLayers reports whether w is in layers[from:].
func (r *Root) inLayers(w Widget, from int) bool {
	c := chain(w)
	if len(c) == 0 {
		return false
	}
	for _, l := range r.layers[max(from, 0):] {
		if l.Widget == c[0] {
			return true
		}
	}
	return false
}

// inScope reports whether w is at or above the top modal layer, where
// keys may reach it.
func (r *Root) inScope(w Widget) bool {
	for i := len(r.layers) - 1; i >= 0; i-- {
		if r.layers[i].Modal {
			return r.inLayers(w, i)
		}
	}
	return true
}

// WindowFocused reports whether the window has keyboard focus; a focused
// widget draws its caret or ring only then. It is already false while a
// widget gets the release of a key that was down when the window lost the
// keyboard: that release ends the press, and a widget that acts on a
// release (a button) should not act on it.
func (r *Root) WindowFocused() bool { return r.winFocus && !r.keyLost }

func (r *Root) focusScope() Widget {
	for i := len(r.layers) - 1; i >= 0; i-- {
		if l := r.layers[i]; !l.passive && !l.Overlay {
			return l.Widget
		}
	}
	return r.content
}

// FocusOrder returns the widgets Tab moves the keyboard focus through,
// in order: the focusable widgets of the top layer that takes the
// keyboard (or of the content) in tree order (the windows of a Desk in
// the order they were opened), skipping hidden, disabled and empty ones, with each radio group one stop (its checked radio, or
// the focused one, or its first). Debugging tools such as
// widget/inspect show it.
func (r *Root) FocusOrder() []Widget {
	scope := r.focusScope()
	if scope == nil {
		return nil
	}
	if r.needLayout {
		r.Layout() // a layer pushed just now has no size yet
	}
	var order []Widget
	var walk func(w Widget)
	walk = func(w Widget) {
		b := w.WidgetBase()
		if b.hidden || b.Disabled() || b.rect.Empty() {
			return
		}
		if b.focusable {
			order = append(order, w)
		}
		children := b.children
		if o, ok := w.(focusOrderer); ok {
			children = o.focusOrder()
		}
		for _, c := range children {
			walk(c)
		}
	}
	walk(scope)
	return radioStops(order, r.focus)
}

// focusOrderer is a widget whose children Tab goes through in another
// order than that of the tree, which is the order they are painted in.
type focusOrderer interface{ focusOrder() []Widget }

// moveFocus moves focus to the next (or previous) focusable widget in
// tree order within the top layer. Widgets with no area (a collapsed
// split pane) are skipped, and a radio group is one stop: its checked
// radio, or its first when none is checked. Arrow keys move inside it.
func (r *Root) moveFocus(back bool) bool {
	scope := r.focusScope()
	if scope == nil {
		return false
	}
	order := r.FocusOrder()
	if len(order) == 0 {
		return false
	}
	i := -1
	for k, w := range order {
		if w == r.focus {
			i = k
		}
	}
	switch {
	case i < 0 && back:
		i = len(order) - 1
	case i < 0:
		i = 0
	case back:
		i = (i - 1 + len(order)) % len(order)
	default:
		i = (i + 1) % len(order)
	}
	r.SetFocus(order[i])
	return true
}

// radioStops keeps one radio of each group in order: the focused one,
// else the checked one, else the group's first.
func radioStops(order []Widget, focus Widget) []Widget {
	stop := map[*RadioGroup]*Radio{}
	for _, w := range order {
		rd, ok := w.(*Radio)
		if !ok {
			continue
		}
		cur, seen := stop[rd.group]
		switch {
		case !seen:
			stop[rd.group] = rd
		case Widget(cur) == focus:
		case Widget(rd) == focus || (rd.checked && !cur.checked):
			stop[rd.group] = rd
		}
	}
	if len(stop) == 0 {
		return order
	}
	out := order[:0:0]
	for _, w := range order {
		if rd, ok := w.(*Radio); ok && stop[rd.group] != rd {
			continue
		}
		out = append(out, w)
	}
	return out
}

// focusWithin reports whether the focused widget is w or one of its
// descendants. A nil Root has no focus.
func (r *Root) focusWithin(w Widget) bool {
	if r == nil {
		return false
	}
	for x := r.focus; x != nil; x = x.WidgetBase().parent {
		if x == w {
			return true
		}
	}
	return false
}

// forget drops references to a widget leaving the tree.
func (r *Root) forget(w Widget) {
	r.forgetMessage(w)
	if r.pointing {
		// The row takes its button away as the pointer goes to the menu.
		for _, l := range r.layers {
			if l.Owner == w {
				l.ownerShown = false
			}
		}
	}
	if r.focus == w {
		r.endComposition(w)
		r.focus = nil
		r.focusMoves++
		r.focusLost = true
	}
	if r.capture == w {
		// Tell it, as hiddenChanged does, so it drops a drag or a
		// repeat of its own (#202). Under hold: a commit its handler
		// queues is delivered after the tree change.
		r.capture, r.buttons = nil, 0
		r.hold()
		w.Event(&PointerEvent{Kind: PointerCancel})
		r.release()
	}
	if r.tipFor == w {
		r.hideTooltip()
	}
	if r.scrollTook == w {
		r.scrollTook = nil
	}
	if r.unshown == w {
		r.unshown = nil
	}
	if r.tipMute == w {
		r.tipMute = nil
	}
	if r.dropTarget == w {
		r.dropTarget = nil // gone: nothing to tell it
	}
	if dt, ok := w.(DragTarget); ok && r.lateTarget == w {
		// Its drop still waits: it shows nothing now, and gets it if
		// it is back by then, as a widget moved within the tree is.
		dt.DragLeave(r.late)
	}
	r.touchForget(w)
	for i, h := range r.hover {
		if h == w {
			r.hover = r.hover[:i]
			break
		}
	}
	if b, ok := w.(*MenuBar); ok {
		r.removeMenuBar(b)
	}
}

func (r *Root) hiddenChanged(w Widget) {
	r.hold()
	defer r.release()
	Walk(w, func(x Widget) bool {
		if r.focus == x {
			// To the nearest ancestor that can take it (the Tabs whose
			// page was hidden), so the keyboard keeps working.
			var to Widget
			for p := w.WidgetBase().parent; p != nil; p = p.WidgetBase().parent {
				if canFocus(p, r) {
					to = p
					break
				}
			}
			r.setFocus(to)
		}
		if r.capture == x {
			x.Event(&PointerEvent{Kind: PointerCancel})
			x.WidgetBase().pressed = false
			r.capture, r.buttons = nil, 0
		}
		return true
	})
	r.updateHover()
}

// --- clipboard ---

// SetClipboard puts text on the clipboard (the Root's own clipboard
// when the host has none).
func (r *Root) SetClipboard(s string) {
	if c, ok := r.host.(Clipboarder); ok {
		c.SetClipboard(s)
		return
	}
	r.clipboard, r.clipData = s, nil
}

// Clipboard returns the clipboard's text, or "" when it holds none.
// Without a Clipboarder host the Root keeps a clipboard of its own.
func (r *Root) Clipboard() string {
	if c, ok := r.host.(Clipboarder); ok {
		s, _ := c.Clipboard()
		return s
	}
	return r.clipboard
}

// SetPrimarySelection sets the primary selection (selected text, pasted
// with the middle button on Linux).
func (r *Root) SetPrimarySelection(s string) {
	if c, ok := r.host.(PrimarySelector); ok {
		c.SetPrimarySelection(s)
		return
	}
	r.primary = s
}

// PrimarySelection returns the primary selection.
func (r *Root) PrimarySelection() string {
	if c, ok := r.host.(PrimarySelector); ok {
		s, _ := c.PrimarySelection()
		return s
	}
	return r.primary
}

// StartDrag starts dragging data, MIME type to contents, out of the
// window; call it from a PointerMove while a button is held. It reports
// whether the drag began: false when the host takes no part in drag and
// drop (not a Dragger, or a platform without it).
func (r *Root) StartDrag(data map[string][]byte) bool {
	d, ok := r.host.(Dragger)
	if !ok || !d.StartDrag(data) {
		return false
	}
	r.handed = append(r.handed, nil)
	// The compositor now owns the pointer: end the capture.
	if c := r.capture; c != nil {
		c.Event(&PointerEvent{Kind: PointerCancel})
		c.WidgetBase().pressed = false
		c.WidgetBase().Invalidate()
		r.capture, r.buttons = nil, 0
	}
	return true
}

// DropTarget returns the widget a drag is over that would take it, or
// nil; widgets can use it to highlight themselves. While a drop waits
// for its data (window.DropEvent.Released) and no drag runs, it is the
// widget that was dropped on.
func (r *Root) DropTarget() Widget {
	if t := r.lateTarget; t != nil && r.dropTarget == nil && r.Dragging() == nil && t.WidgetBase().root == r {
		return t
	}
	return r.dropTarget
}

func (r *Root) drop(e window.DropEvent) {
	p := r.fromHost(e.X, e.Y, gfx.Point{})
	if e.Kind != window.DropEnter && r.over == nil {
		r.lateDrop(e, p) // not where the pointer is now
		return
	}
	r.pointer = p
	switch e.Kind {
	case window.DropEnter:
		// The window takes no other drag while a drop waits, so this
		// one ends the wait.
		r.endLate()()
		// No DropTarget is offered a private type, ours or another
		// program's: a drag that has nothing else is only for the
		// DragTargets of its own process (#313).
		r.dropMimes = slices.DeleteFunc(slices.Clone(e.Mimes), isDragMime)
		r.over, r.refused = nil, nil
		if slices.Contains(e.Mimes, ownDragMime) {
			r.over = sessionDrag(nil) // ours, back from the desktop
		}
		if r.over == nil {
			r.over = &Drag{id: nextDragID(), mimes: r.dropMimes, mime: pickDropMime(r.dropMimes)}
		}
		if r.over.Source != nil {
			r.over.overOwn = true
		}
		r.noteDropMods(r.over, e)
		r.dropMove(p)
	case window.DropMove:
		if r.over != nil && r.over.Source != nil {
			r.over.overOwn = true
		}
		r.noteDropMods(r.over, e)
		if e.Released {
			// Its target stays as it is, but no longer scrolls or opens
			// under it. The host takes no AcceptDrop for it any more.
			r.late, r.lateTarget = r.over, r.dropTarget
			r.late.waiting = true
			if h, ok := r.lateTarget.(dropHolder); ok {
				d := r.late
				h.holdDrop(d, r.lateTarget.WidgetBase().ToLocal(p))
				if r.late != d {
					h.freeDrop(d) // OnDragOver closed the window
				}
			}
			r.over, r.dropTarget, r.dropMimes, r.dropMime, r.refused = nil, nil, nil, "", nil
			return
		}
		r.dropMove(p)
	case window.DropLeave:
		if r.over != nil && r.over.Source != nil {
			r.over.overOwn, r.over.leftAt = false, r.now()
		}
		r.setDropTarget(nil, "")
		r.dropMimes, r.over, r.refused = nil, nil, nil
	case window.DropDrop:
		t, d := r.dropTarget, r.over
		copied := d.copyKey
		r.noteDropMods(d, e)
		if dt, ok := t.(DragTarget); ok && d.Source == nil && d.copyKey != copied && t.WidgetBase().root == r {
			// The key changed since the last move: the target says again
			// what it would do. (deliverDrop asks for a drag of ours.) The
			// data is here already, so a refusal comes too late.
			if a := dt.DragOver(d, t.WidgetBase().ToLocal(p)); a != window.DragNone {
				d.action = a
			}
		}
		r.setDropTarget(nil, "")
		r.dropMimes, r.over, r.refused = nil, nil, nil
		r.deliverDrop(t, d, e, p)
	}
}

// noteDropMods takes the copy key for d, a drag through the desktop, from
// e. Where the system does not say what is held, the Root goes by its own
// keys; but another window of this process has none for a drag that came
// to it, which then keeps what it left its own window with.
func (r *Root) noteDropMods(d *Drag, e window.DropEvent) {
	switch {
	case e.ModsKnown:
		d.copyKey = e.Mods.Has(dragCopyMod)
	case d.Source == nil || d.root == r && r.winFocus:
		d.copyKey = r.mods.Has(dragCopyMod)
	}
}

// deliverDrop gives t the drop e of the drag d, at p in window
// coordinates.
func (r *Root) deliverDrop(t Widget, d *Drag, e window.DropEvent, p gfx.Point) {
	if t == nil || t.WidgetBase().root != r || t.WidgetBase().Disabled() {
		if d.Source != nil && (e.Mime != ownDragMime || d.isSession(e.Data)) {
			d.dropped, d.done = true, window.DragNone // whatever the desktop says
		}
		return
	}
	if dt, ok := t.(DragTarget); ok {
		if d.Source != nil {
			// Ours: the data names its session. The desktop may have
			// reported the drag's end already.
			if e.Mime != ownDragMime || !d.isSession(e.Data) {
				return
			}
			// Asked again, as for a drop inside the window: the rows may
			// have changed while the pointer rested, and the source of a
			// move that was refused must keep its own (#341).
			d.action = dt.DragOver(d, t.WidgetBase().ToLocal(p))
			d.dropped, d.done = true, d.action
			if d.action == window.DragNone {
				return
			}
			dt.DragLeave(d)
		} else {
			if isDragMime(e.Mime) {
				return // not the type it was offered in
			}
			d.fill(e.Mime, e.Data)
		}
		dt.DragDrop(d, t.WidgetBase().ToLocal(p), d.action)
		if d.reordered {
			d.done = window.DragNone
		}
		return
	}
	if dt, ok := t.(DropTarget); ok {
		// It only takes the data in, so our own drag was copied
		// (#304), whatever the desktop goes on to say. The data may be
		// the drag's text or files, which do not name a session.
		if d.Source != nil && (e.Mime != ownDragMime || d.isSession(e.Data)) {
			d.dropped, d.done = true, window.DragCopy
		}
		dt.Drop(e.Mime, e.Data, t.WidgetBase().ToLocal(p))
	}
}

// lateDrop handles an event that comes with no drag over the window: the
// data of a drop let go earlier, or the word that it does not come.
func (r *Root) lateDrop(e window.DropEvent, p gfx.Point) {
	d, t := r.late, r.lateTarget
	if d == nil || e.Kind == window.DropMove {
		return
	}
	free := r.endLate()
	if e.Kind == window.DropDrop {
		r.deliverDrop(t, d, e, p)
	}
	free()
	r.refreshDrag() // a drag running meanwhile shows its place again
}

// endLate ends the wait of a drop that was let go, telling its target.
// The target keeps the drop's place until the returned func is called,
// after the drop.
func (r *Root) endLate() (free func()) {
	d, t := r.late, r.lateTarget
	r.late, r.lateTarget = nil, nil
	if d != nil {
		d.waiting = false
	}
	free = func() {
		if h, ok := t.(dropHolder); ok {
			h.freeDrop(d)
		}
	}
	if t == nil || t.WidgetBase().root != r {
		return free
	}
	if dt, ok := t.(DragTarget); ok {
		dt.DragLeave(d)
	}
	t.WidgetBase().Invalidate()
	return free
}

// dropMove finds the target under p, in window coordinates, of a drag
// through the desktop.
func (r *Root) dropMove(p gfx.Point) {
	var target Widget
	mime := ""
	if r.over != nil {
		r.over.pos = p
	}
	for w := r.hitTest(p); w != nil; w = w.WidgetBase().parent {
		if w.WidgetBase().Disabled() {
			continue
		}
		if dt, ok := w.(DropTarget); ok {
			m := dt.AcceptDrop(r.dropMimes, w.WidgetBase().ToLocal(p))
			r.noteDropAnswer(w, m != "")
			if m != "" {
				target, mime = w, m
				break
			}
		}
		if dt, ok := w.(DragTarget); ok && r.over != nil && (r.over.Source != nil || r.over.mime != "") {
			a := dt.DragOver(r.over, w.WidgetBase().ToLocal(p))
			r.noteDropAnswer(w, a != window.DragNone)
			if a != window.DragNone {
				target, mime, r.over.action = w, r.over.mime, a
				if r.over.Source != nil {
					mime = ownDragMime
				}
				break
			}
		}
	}
	r.setDropTarget(target, mime)
	r.sendDropAreas()
}

func (r *Root) setDropTarget(w Widget, mime string) {
	if w != r.dropTarget {
		if dt, ok := r.dropTarget.(DragTarget); ok && r.over != nil && r.dropTarget.WidgetBase().root == r {
			dt.DragLeave(r.over)
		}
		if r.dropTarget != nil {
			r.dropTarget.WidgetBase().Invalidate()
		}
		r.dropTarget = w
		if w != nil {
			w.WidgetBase().Invalidate()
		}
	}
	if mime != r.dropMime {
		r.dropMime = mime
		if d, ok := r.host.(Dragger); ok {
			d.AcceptDrop(mime)
		}
	}
}

// preediter is implemented by the package's text fields, which know the
// preedit they show. holdPreedit returns it and marks it as held;
// commitHeld(pre) commits it into the field unless the field's text was
// replaced since. endComposition falls back to the preedit the Root last
// sent for other TextInputClients.
type preediter interface {
	holdPreedit() string
	commitHeld(pre string)
}

// endComposition runs when w, the focused widget, loses the focus or
// leaves the tree (#62), or the window loses the focus. As a native edit control does, the composition
// the field shows is committed into it, and the host is told to turn
// text input off at once, which cancels the input method's composition
// (macOS discardMarkedText, IMM32 CPS_CANCEL, text-input-v3 disable), so
// the input method can't commit it again into the next field. The next
// Frame enables text input for the new field.
//
// The commit runs user code (OnChange), which may move the focus or
// change the tree, so it never runs here, where the Root is half
// updated: endComposition only reads the preedit, turns text input off
// and queues the commit. release delivers the queue when the outermost
// hold ends: after the event being handled, the tree change, the layout
// pass or the focus move.
//
// A queued commit is for the text the field showed when the composition
// ended. If the field's text is replaced before delivery (SetText: a
// recycled List row bound to another row inside the same event), the
// commit is dropped rather than inserted into text it does not belong
// to; TextField and TextArea check that in commitHeld. An outside
// TextInputClient gets IME(IMEEvent{Commit: preedit}) unchecked.
//
// The window losing the focus ends a composition too, as input methods
// drop theirs then: the field would go on showing text that the next key
// makes vanish.
func (r *Root) endComposition(w Widget) {
	c, ok := w.(TextInputClient)
	if !ok {
		return
	}
	pre := r.tiPreedit
	p, held := w.(preediter)
	if held {
		pre = p.holdPreedit()
	}
	r.stopTextInput()
	if pre == "" {
		return
	}
	if held {
		r.commits = append(r.commits, func() { p.commitHeld(pre) })
	} else {
		r.commits = append(r.commits, func() { c.IME(window.IMEEvent{Commit: pre, CursorBegin: -1, CursorEnd: -1}) })
	}
	// Every caller holds. Should one not, Deadline asks for a Frame
	// while the queue is not empty, and Frame delivers it.
}

// stopTextInput turns text input off, which cancels the input method's
// composition. The next Frame turns it on again for the field that has the
// focus then.
func (r *Root) stopTextInput() {
	r.tiPreedit = ""
	if h, ok := r.host.(TextInputHost); ok && r.tiSent {
		h.DisableTextInput()
		r.tiSent = false
	}
}

// cancelComposition is stopTextInput for the text field b, which has taken
// what was composed in it as its text: what the input method still says of
// that composition is dropped. It does nothing without the focus.
func (r *Root) cancelComposition(b *Base) {
	if r != nil && r.focus != nil && r.focus.WidgetBase() == b {
		r.stopTextInput()
	}
}

// hold marks the start of something during which user code must not run
// from a composition commit: an event dispatch (Handle), a tree change
// (SetContent, Pop, Add, Remove, a List swapping its rows), a layout
// pass or a focus move. release marks its end, and delivers the commits
// queued meanwhile when the outermost one ends. They nest, and release
// is always deferred, so a panic leaves the count right. A nil Root (a
// subtree not in a window) does nothing.
func (r *Root) hold() {
	if r != nil {
		r.batch++
	}
}

func (r *Root) release() {
	if r == nil {
		return
	}
	r.batch--
	r.flushCommits()
}

// flushCommits delivers the queued commits, oldest first, unless a hold
// is in progress. Each is removed before it runs, so a panic in OnChange
// can't deliver it twice. Frame calls it too, as a safety net.
func (r *Root) flushCommits() {
	for r.batch == 0 && len(r.commits) > 0 {
		deliver := r.commits[0]
		r.commits = r.commits[1:]
		if len(r.commits) == 0 {
			r.commits = nil
		}
		deliver()
	}
}

// syncTextInput tells the host about the focused text field, if any.
func (r *Root) syncTextInput() {
	h, ok := r.host.(TextInputHost)
	if !ok {
		return
	}
	c, ok := r.focus.(TextInputClient)
	if !ok || !r.winFocus {
		if r.tiSent {
			h.DisableTextInput()
			r.tiSent = false
		}
		return
	}
	spec := c.TextInputSpec()
	if z := r.zoom(); z != 1 {
		spec.CaretX, spec.CaretY, spec.CaretW, spec.CaretH = spec.CaretX*z, spec.CaretY*z, spec.CaretW*z, spec.CaretH*z
	}
	if r.tiSent && spec == r.tiLast {
		return
	}
	r.tiSent, r.tiLast = true, spec
	h.EnableTextInput(spec)
}

// --- work from other goroutines ---

// Post runs fn on the root's goroutine at its next Frame. Unlike the
// Root's other methods it may be called from any goroutine, so file
// watchers, network replies and tray or notification callbacks report
// back through it; when the host is a window, Post wakes the loop.
//
// A goroutine cannot know that the user has just closed the window, so
// fn still runs once the Root's window has closed, at the next Step(nil)
// (Run's loop, while the app has another window open): fn can release
// what the goroutine held and update what other windows share. Nothing
// is drawn for a closed window, and timers and animations fn starts on
// its Root are dropped. Nothing runs fn once the loop has ended, so
// after the app's last window closes, functions posted and not yet run
// never are.
func (r *Root) Post(fn func()) {
	r.postMu.Lock()
	r.posted = append(r.posted, fn)
	retired := r.retired
	host := r.host // a dialog window's Root gets its host late (dialogwindow.go)
	if _, sizing := host.(sizingHost); sizing && (r.dlg != nil || r.tool != nil) {
		host = r.ownerRoot().host // its window never opened: wake the owner's loop
	}
	r.postMu.Unlock()
	var wake func(window.Event)
	switch h := host.(type) {
	case *window.Window:
		wake = h.App().Post
	case loopHost:
		wake = h.postLoop
	}
	if wake != nil {
		if retired {
			wake(retiredWake{r}) // the loop runs fn without Step
		} else {
			wake(wakeEvent{})
		}
	}
}

// loopHost is a Host, other than a *window.Window, that a loop serves:
// the host of a Root without a window (dialogroot.go), and the tests'
// stand-in for a window, so that the paths for a closed window's Root
// run without a display.
type loopHost interface {
	Host
	hostClosed() bool
	postLoop(window.Event)
}

// wakeEvent only wakes the event loop; Step(nil), or Run, then runs the
// frame.
type wakeEvent struct{}

// Target returns nil: a wake event belongs to no window.
func (wakeEvent) Target() *window.Window { return nil }

func (r *Root) runPosted() {
	r.postMu.Lock()
	fns := r.posted
	r.posted = nil
	r.postMu.Unlock()
	for _, fn := range fns {
		fn()
	}
}

// --- timers and animation ---

type timer struct {
	at   time.Time
	fn   func()
	dead bool
}

// animPause is the time to the next call of the animations after one that
// changed nothing on the screen, so that no frame sets their pace.
const animPause = 16 * time.Millisecond

type animator struct {
	fn   func(now time.Time) bool
	dead bool
}

// After runs fn on the Root's goroutine once d has passed (from Frame,
// or Run's loop). It returns a function that cancels it. A timer does
// not outlive the Root's window: those still waiting when the window
// has closed are dropped and never run.
func (r *Root) After(d time.Duration, fn func()) (cancel func()) {
	t := &timer{at: r.now().Add(d), fn: fn}
	r.timers = append(r.timers, t)
	return func() { t.dead = true }
}

// Animate calls fn once per displayed frame, with the frame time, until
// it returns false. fn should Invalidate what it changes. It returns a
// function that stops the animation. A closed window displays no
// frames, so an animation ends, without another call, when the Root's
// window closes.
func (r *Root) Animate(fn func(now time.Time) bool) (stop func()) {
	a := &animator{fn: fn}
	r.anims = append(r.anims, a) // Deadline asks for a frame
	r.animAt = time.Time{}
	return func() { a.dead = true }
}

// Now returns the time that After counts from and that Animate's callbacks
// get: the clock's, or in a test the one that the test moves on.
//
// Experimental: new in 1.4.
func (r *Root) Now() time.Time { return r.now() }

// Deadline returns how long the loop may sleep before the Root needs
// Frame again: 0 when there is work now, -1 when only input can create
// work. It is -1 once the Root's window has closed: no Frame runs for
// it any more, and Post wakes the loop itself.
func (r *Root) Deadline() time.Duration {
	if r.hostClosed() {
		return -1
	}
	d := r.ownDeadline()
	if len(r.dialogRoots) > 0 {
		if x := r.dialogDeadline(); x >= 0 && (d < 0 || x < d) {
			d = x
		}
	}
	if len(r.toolRoots) > 0 {
		if x := r.toolDeadline(); x >= 0 && (d < 0 || x < d) {
			d = x
		}
	}
	return d
}

// animating reports whether animations run in the Root or a window of its.
func (r *Root) animating() bool {
	if len(r.anims) > 0 {
		return true
	}
	return slices.ContainsFunc(r.dialogRoots, (*Root).animating) || slices.ContainsFunc(r.toolRoots, (*Root).animating)
}

// ownDeadline is Deadline for r's own window, without its dialog
// windows.
func (r *Root) ownDeadline() time.Duration {
	ready := !r.host.FramePending()
	if (r.dirty || r.needLayout || len(r.commits) > 0 || len(r.heldMsgs) > 0 && r.buttons == 0) && ready || r.popupWork() {
		return 0
	}
	d := time.Duration(-1)
	now := r.now()
	if len(r.anims) > 0 && ready {
		if d = r.animAt.Sub(now); d <= 0 {
			return 0
		}
	}
	for _, t := range r.timers {
		if t.dead {
			continue
		}
		if u := max(t.at.Sub(now), 0); d < 0 || u < d {
			d = u
		}
	}
	return d
}

// hostClosed reports whether the Root's host is a window that has
// closed. Any other host has no closed state the Root can see.
func (r *Root) hostClosed() bool {
	switch h := r.host.(type) {
	case *window.Window:
		return h != nil && h.Closed()
	case loopHost:
		return h.hostClosed()
	}
	return false
}

// frameClosed is the frame of a Root whose window has closed, however
// it closed (Root.Close, Window.Close, App.Close): it ends the Root's
// drag (endDragClosed), delivers what was already handed over (queued
// commits and posted functions) and drops
// the work that only a frame serves (timers, animations, layout and
// paint), so the Root asks the loop for nothing more and lets go of the
// closures. Issue #261: without this a closed Root kept Deadline at 0
// for good, and Run spun.
func (r *Root) frameClosed() {
	if rec, ok := r.focus.(*shortcutRecorder); ok {
		rec.ed.stopRecording(false)
	}
	r.endDragClosed()
	r.dropPastes()
	r.flushCommits()
	r.runPosted()
	r.flushCommits() // what a posted function queued
	r.runAfterClose()
	r.flushCommits() // and what those queued, such as widgets moved out
	clear(r.timers)
	clear(r.anims)
	r.timers, r.anims = nil, nil
	r.dirty, r.needLayout, r.damaged = false, false, nil
	r.dropKept()
}

// now is the time for timers and animations: the clock tests set, or
// time.Now.
func (r *Root) now() time.Time {
	if r.clock != nil {
		return r.clock()
	}
	return time.Now()
}

func (r *Root) runTimers(now time.Time) {
	if len(r.timers) == 0 {
		return
	}
	due := []*timer{}
	keep := r.timers[:0]
	for _, t := range r.timers {
		switch {
		case t.dead:
		case !now.Before(t.at):
			due = append(due, t)
		default:
			keep = append(keep, t)
		}
	}
	for i := len(keep); i < len(r.timers); i++ {
		r.timers[i] = nil
	}
	r.timers = keep
	for _, t := range due {
		if !t.dead {
			t.fn()
		}
	}
}

func (r *Root) runAnims(now time.Time) {
	// Detach the list first: a callback may call Animate, and those
	// animations must survive the pass.
	list := r.anims
	r.anims = nil
	keep := list[:0]
	for _, a := range list {
		if !a.dead && a.fn(now) {
			keep = append(keep, a)
		}
	}
	for i := len(keep); i < len(list); i++ {
		list[i] = nil
	}
	r.anims = append(keep, r.anims...)
}

// --- layout and paint ---

// Layout measures and arranges the tree now if anything asked for it.
// Frame calls it; call it yourself to read sizes before painting.
func (r *Root) Layout() {
	// A List that drops its focused row while arranging ends that row's
	// composition; the commit (OnChange) waits until the pass is over.
	r.hold()
	defer r.release()
	r.closeOrphans()
	r.releaseMessages()
	w, h := r.host.Size()
	if w != r.lastW || h != r.lastH {
		r.lastW, r.lastH = w, h
		r.needLayout = true
		r.damageAll()
		r.dirty = true
	}
	if r.lastZoom == 0 {
		r.seedDeskScale()
	}
	if z := r.zoom(); z != r.lastZoom {
		// The UI scale changed: the window holds a different logical
		// size, popups a different size in their window's units, and
		// every accessibility node has other bounds.
		if r.lastZoom > 0 {
			// The pointer stays where it is on screen.
			k := r.lastZoom / z
			r.pointer = gfx.Point{X: r.pointer.X * k, Y: r.pointer.Y * k}
		}
		r.lastZoom = z
		r.needLayout = true
		r.accEpoch++
		for _, l := range r.layers {
			if l.win != nil {
				l.pw, l.pdirty = -1, true
			}
		}
	}
	if s := r.scale(); s != r.lastScale {
		r.lastScale = s
		r.damageAll()
		r.dirty = true
	}
	if !r.needLayout {
		return
	}
	// Widgets that move or resize damage their old and new areas in
	// SetRect, and Relayout damages the widget that asked, so a
	// relayout needs no full repaint.
	wr := r.windowRect()
	full := Size{wr.W, wr.H}
	// Arrange may ask for another pass (a list added rows): do one
	// more, and leave what is asked after that to the next Frame.
	for pass := 0; pass < 2 && r.needLayout; pass++ {
		r.needLayout = false
		if c := r.content; c != nil {
			MeasureChild(c, Tight(full))
			c.WidgetBase().SetRect(gfx.Rect{W: full.W, H: full.H})
			arrangeTree(c)
		}
		for _, l := range r.layers {
			lw := l.Widget
			if l.native {
				s := MeasureChild(lw, Loose(Size{max(full.W, maxPopup), max(full.H, maxPopup)}))
				if r.layoutPopup(l, s) {
					arrangeTree(lw)
					continue
				}
			}
			s := MeasureChild(lw, Loose(full))
			var pos gfx.Point
			if l.Place != nil {
				pos = l.Place(s, full)
			} else if l.Center {
				pos = gfx.Point{X: (full.W - s.W) / 2, Y: (full.H - s.H) / 3}
			} else {
				pos.X, pos.Y = window.PlacePopup(l.anchor(), l.side(), s.W, s.H, gfx.Rect{W: full.W, H: full.H})
			}
			pos.X = clamp(pos.X, 0, max(0, full.W-s.W))
			pos.Y = clamp(pos.Y, 0, max(0, full.H-s.H))
			lw.WidgetBase().SetRect(gfx.Rect{X: pos.X, Y: pos.Y, W: s.W, H: s.H})
			arrangeTree(lw)
		}
	}
	r.publishTitleBar()
	r.updateHover()
}

// publishTitleBar has the Root's TitleBar, if it is still in the
// Root, give the window its areas with the layers now over it. A bar
// taken out of the Root, or hidden (itself or through an ancestor),
// takes its areas back, so the strip it covered is ordinary window
// content again; a hidden bar gives them again once it is shown and
// arranged. A bar moved to another Root leaves this window with no
// areas but keeps its own, which are that Root's now (#336).
func (r *Root) publishTitleBar() {
	t := r.titleBar
	if t == nil {
		return
	}
	if t.Root() != r {
		r.titleBar = nil
		if t.Root() != nil {
			r.clearTitleBarAreas()
			return
		}
		r.dropTitleBarAreas(t)
		return
	}
	if !shownInTree(t) {
		r.dropTitleBarAreas(t)
		return
	}
	t.publishAreas()
}

// dropTitleBarAreas takes t's title bar areas off the Root's window and
// forgets them. Only for a bar that belongs to no other Root.
func (r *Root) dropTitleBarAreas(t *TitleBar) {
	if t.areas == nil {
		return // taken back already
	}
	t.areas = nil
	r.clearTitleBarAreas()
}

// clearTitleBarAreas leaves the Root's window with no title bar areas.
func (r *Root) clearTitleBarAreas() {
	if w := r.Window(); w != nil {
		w.SetTitleBarAreas() // also while the desktop draws the title bar
	}
}

// shownInTree reports whether neither w nor any of its ancestors is
// hidden.
func shownInTree(w Widget) bool {
	for ; w != nil; w = w.WidgetBase().parent {
		if w.WidgetBase().hidden {
			return false
		}
	}
	return true
}

func arrangeTree(w Widget) {
	b := w.WidgetBase()
	if b.hidden {
		return
	}
	w.Arrange()
	for _, c := range b.children {
		arrangeTree(c)
	}
	if a, ok := w.(interface{ arranged() }); ok {
		a.arranged() // what needs all of its content laid out
	}
}

// followAnchors moves the layers whose anchor follows a widget
// (Layer.follow) to where it is now, and asks for a layout if any moved.
func (r *Root) followAnchors() {
	for _, l := range r.layers {
		if l.follow == nil {
			continue
		}
		if a := l.follow(); a != l.Anchor {
			l.Anchor = a
			if l.win != nil {
				l.pw = -1 // reposition the popup window
			}
			r.needLayout, r.dirty = true, true
		}
	}
}

// Frame runs due timers and animations, lays out, and paints and
// presents a frame if anything changed and the window is ready for one.
// Call it on the UI goroutine once per loop iteration.
//
// The error is the host's: a failed Present or PresentDamage of the
// window, or of a popup window. The frame has been painted by then, and
// the Root is still usable; Run stops at the first such error.
func (r *Root) Frame() error {
	start := time.Now()
	r.flushCommits()
	r.syncFollow()
	if red := r.ReducedMotion(); red != r.reducedLast {
		// Paint everything once: animated Images pause or go on when
		// painted.
		r.reducedLast = red
		r.damageAll()
	}
	now := r.now()
	r.runPosted()
	r.runTimers(now)
	r.playHeld()
	r.syncFocusWithin()
	r.syncActions()
	r.syncMenu()
	// The window can need a frame for itself, such as for the title bar that
	// it draws, with nothing changed in the Root (#340). Ask before
	// FramePending: a Renderer found lost there also sends a ResizeEvent,
	// which paints.
	needed := needsFrame(r.host)
	pending := r.host.FramePending()
	if !pending {
		r.runAnims(now)
		// Nothing else says when to go on if this frame changes nothing.
		r.animAt = now.Add(animPause)
	}
	r.syncWizards() // after what the app ran, before the layout
	// Window.Hide closes the popups of a window. Without a layout, their
	// layers would stay unseen after Show, and still take input.
	for _, l := range r.layers {
		if l.win != nil && l.win.Closed() {
			r.needLayout = true
		}
	}
	// Layout delivers the commit of a composition it ended (a List row
	// dropped while composing) when it returns. Its OnChange may ask for
	// another layout, done here so this frame paints the result; what
	// is still asked for after that goes to the next Frame (Deadline).
	for i := 0; i < 3; i++ {
		r.Layout()
		r.followAnchors()
		if r.hoverMoved && !r.touchHeld() {
			r.updateHover() // widgets scrolled under a still pointer
		}
		if !r.needLayout {
			break
		}
	}
	r.syncTextInput()
	r.sendDropAreas() // the layout may have moved them
	// Last before painting: posted functions, timers, animations and
	// layout may have set another theme or opened a popup.
	r.syncTextLook()
	if err := r.framePopups(); err != nil {
		return err
	}
	bare := needed && !r.dirty // nothing to paint, only to present
	if !r.dirty && !bare || pending {
		return nil
	}
	canvas := beginFrame(r.host)
	var fb *gfx.Surface
	if canvas == nil {
		fb = r.host.Framebuffer()
	}
	full := r.fullRect()
	scale := r.scale()
	var dmg region
	for _, d := range r.damaged.clip(full) {
		dmg = dmg.add(alignOut(d, scale))
	}
	dmg = dmg.clip(full)
	age := 0
	if canvas != nil {
		if canvas.Kept() {
			age = 1
		}
	} else if a, ok := r.host.(AgedHost); ok {
		age = a.FramebufferAge()
	}
	// The last frame's pixels: kept by the host, or still in the
	// framebuffer when it is the one shown last.
	var prev *gfx.Surface
	if fc, ok := r.host.(FrameCopier); ok && canvas == nil {
		if prev = fc.PreviousFrame(); prev != nil && (prev.W != fb.W || prev.H != fb.H) {
			prev = nil
		}
	}
	if prev == nil && age == 1 {
		prev = fb
	}
	blits, dmg, moved := r.planShifts(prev != nil || canvas != nil && age == 1, scale, dmg)
	if len(dmg) == 0 && len(moved) == 0 && !bare {
		dmg = region{full} // dirty without saying where: be safe
	}
	// What the framebuffer lacks: this frame's damage, plus that of the
	// frames since it was last shown, which is copied from the last
	// frame where the host keeps it and repainted otherwise.
	paint := region{full}
	var copies region
	switch {
	case age >= 1 && age-1 <= r.histN:
		paint = append(region(nil), dmg...)
		for i := 0; i < age-1; i++ {
			if prev != nil && prev != fb {
				copies = copies.addAll(r.hist[i])
			} else {
				paint = paint.addAll(r.hist[i])
			}
		}
	case prev != nil && prev != fb:
		copies, paint = region{full}, append(region(nil), dmg...)
	default:
		blits = nil // the copies would land in a buffer about to be repainted
	}
	if len(paint) == 1 && r.blurModal() < 0 {
		// What is painted again begins with the window's background, so the
		// last frame isn't needed there. For a video that is the whole
		// picture, 60 times a second. With more rectangles, a blur in one can
		// still read from the next.
		copies = copies.without(paint)
	}
	for _, c := range copies {
		c = alignOut(c, scale)
		x, y := int(math.Round(c.X*scale)), int(math.Round(c.Y*scale))
		fb.CopyFrom(prev, x, y, int(math.Round(c.W*scale)), int(math.Round(c.H*scale)), x, y)
	}
	for _, b := range blits {
		if canvas != nil {
			canvas.CopyArea(image.Rect(b.sx, b.sy, b.sx+b.w, b.sy+b.h), image.Pt(b.dx, b.dy))
		} else {
			fb.CopyFrom(prev, b.sx, b.sy, b.w, b.h, b.dx, b.dy)
		}
	}
	var c gfx.Canvas = canvas
	if canvas == nil {
		c = fb
	}
	r.onScreen(c, func() {
		for _, rect := range paint {
			r.paintRegion(c, rect)
		}
	})
	changed := append(region(nil), dmg...).addAll(moved)
	copy(r.hist[1:], r.hist[:])
	r.hist[0] = changed
	r.histN = min(r.histN+1, len(r.hist))
	r.paints++
	r.lastRegion, r.lastRects = paint.bounds(), paint
	r.dirty = false
	r.damaged = nil
	r.animAt = time.Time{} // when the host is ready for another frame
	var err error
	if d, ok := r.host.(DamagePresenter); ok && !changed.covers(full) {
		// In the host's pixels; changed itself stays in hist.
		rs := make([]gfx.Rect, len(changed))
		for i, c := range changed {
			rs[i] = r.toHost(c)
		}
		err = d.PresentDamage(rs...)
	} else {
		err = r.host.Present()
	}
	if r.OnFrame != nil {
		r.OnFrame(FrameInfo{Start: start, Duration: time.Since(start), Painted: append([]gfx.Rect(nil), dmg...)})
	}
	return err
}

// FrameInfo describes a frame the Root painted (Root.OnFrame).
type FrameInfo struct {
	// Start is when Frame began, and Duration how long it took up to
	// presenting: posted functions, timers, animations, layout,
	// painting and the host's Present.
	Start    time.Time
	Duration time.Duration
	// Painted is what changed in the window and was painted again, in
	// window coordinates (logical pixels). Parts repainted only because
	// the host's buffer was older than the last frame, and areas a
	// scroll moved by copying, are not in it.
	Painted []gfx.Rect
}

// CanvasHost hosts can have a frame drawn on a canvas that isn't their
// Framebuffer, such as the graphics card's: BeginFrame returns the one it
// got from window.Window.BeginFrame, which only package window makes, or
// nil if this frame is for the Framebuffer. A host that has a
// *window.Window embedded is one by that; if its Framebuffer isn't the
// window's, its BeginFrame must return nil.
type CanvasHost interface {
	// BeginFrame returns the canvas to draw the next frame on, or nil to
	// have it drawn into the Framebuffer.
	BeginFrame() window.FrameCanvas
}

// needsFrame reports whether the host needs a frame for itself
// (window.Window.NeedsFrame).
func needsFrame(h any) bool {
	n, ok := h.(interface{ NeedsFrame() bool })
	return ok && n.NeedsFrame()
}

func beginFrame(h any) window.FrameCanvas {
	if ch, ok := h.(CanvasHost); ok {
		return ch.BeginFrame()
	}
	return nil
}

// AgedHost hosts report how old their framebuffer's contents are
// (window.Window.FramebufferAge), so the root can repaint only what
// changed since.
type AgedHost interface {
	// FramebufferAge says what the surface that Framebuffer just returned
	// holds: 1 is the frame presented last, 2 the one before it, and so
	// on; 0 means nothing that can be used.
	FramebufferAge() int
}

// DamagePresenter hosts present a frame with the parts that changed
// (window.Window.PresentDamage): rs are in logical pixels, window
// coordinates. The Root calls it instead of Present when less than the
// whole window changed.
type DamagePresenter interface {
	// PresentDamage is Present for a frame in which only rs changed; with no
	// rs nothing did.
	PresentDamage(rs ...gfx.Rect) error
}

// alignOut grows r to whole device pixels.
func alignOut(r gfx.Rect, scale float64) gfx.Rect {
	if scale <= 0 || r.Empty() {
		return r
	}
	x0, y0 := math.Floor(r.X*scale), math.Floor(r.Y*scale)
	x1, y1 := math.Ceil((r.X+r.W)*scale), math.Ceil((r.Y+r.H)*scale)
	return gfx.Rect{X: x0 / scale, Y: y0 / scale, W: (x1 - x0) / scale, H: (y1 - y0) / scale}
}

// Paint draws the whole tree onto c, which must be the window's size
// times its scale. Frame uses it; tests and screenshots can too.
func (r *Root) Paint(c gfx.Canvas) {
	r.Layout()
	r.paint(c)
}

func (r *Root) paint(c gfx.Canvas) { r.paintRegion(c, r.fullRect()) }

// PaintContent paints the part of the content widget inside view
// (logical units) onto c under c's current transform: no window
// background, no layers, no change to the transform. It is for printing
// and exporting, as package widget/pdfexport does: set c's transform to
// place view, then call PaintContent for each page.
func (r *Root) PaintContent(c gfx.Canvas, view gfx.Rect) {
	r.Layout()
	if r.content == nil {
		return
	}
	// r.scale(), as the tree was laid out (and its scroll offsets
	// aligned) at the zoomed scale.
	// The pages are not shown on the host's screen: no fitting to pixels.
	p := &Painter{Canvas: c, Text: r.textRenderer(c, textLook{}), Theme: r.theme, Scale: r.scale(), shadows: &r.shadows}
	c.Save()
	c.ClipRect(view)
	paintTree(p, r.content, view)
	c.Restore()
}

// paintRegion repaints the part of the window inside region (logical
// units, aligned to device pixels).
func (r *Root) paintRegion(c gfx.Canvas, region gfx.Rect) {
	if m := r.blurModal(); m < 0 {
		r.paintLayers(c, region, 0, len(r.layers), true)
	} else {
		// Below a blurred scrim: the cached blurred backdrop, then the
		// modal layer and those above it.
		region = r.paintBackdrop(c, region, m)
		r.paintLayers(c, region, m, len(r.layers), false)
	}
	r.paintDragImage(c, region)
}

// paintBackdrop paints the content and layers[:m], blurred, inside region.
// It returns the region to paint the rest in, which is larger when it had
// to use all of c.
func (r *Root) paintBackdrop(c gfx.Canvas, region gfx.Rect, m int) gfx.Rect {
	w, h := c.Size()
	scale := r.scale()
	blurred := func(c gfx.Canvas) {
		r.paintLayers(c, r.fullRect(), 0, m, true)
		c.Save()
		c.ResetClip()
		c.SetTransform(gfx.Identity)
		c.BackdropFilter(new(gfx.Path).Rect(gfx.Rect{W: float64(w), H: float64(h)}), gfx.Filter{gfx.Blur(r.theme.ScrimBlur * scale)})
		c.Restore()
	}
	if b, ok := c.(render.BackdropCanvas); ok {
		at := image.Rect(int(math.Round(region.X*scale)), int(math.Round(region.Y*scale)),
			int(math.Round((region.X+region.W)*scale)), int(math.Round((region.Y+region.H)*scale)))
		if r.backdropKept && b.DrawBackdrop(at) {
			return region
		}
		blurred(c)
		r.backdropKept = b.SaveBackdrop()
		return r.fullRect()
	}
	if !r.backdropOK || r.backdrop == nil || r.backdrop.W != w || r.backdrop.H != h {
		if r.backdrop == nil || r.backdrop.W != w || r.backdrop.H != h {
			r.backdrop = gfx.NewSurface(w, h)
		}
		blurred(r.backdrop)
		r.backdropOK = true
	}
	c.Save()
	c.ResetClip()
	c.SetTransform(gfx.Scale(scale, scale))
	c.ClipRect(region)
	c.SetTransform(gfx.Identity)
	c.DrawImage(r.backdrop, gfx.Rect{W: float64(w), H: float64(h)})
	c.Restore()
	return region
}

// paintLayers paints the part of the window inside region (logical
// units, aligned to device pixels): the content when withContent is
// set, then layers[from:to] (those drawn in the window).
func (r *Root) paintLayers(c gfx.Canvas, region gfx.Rect, from, to int, withContent bool) {
	scale := r.scale()
	p := &Painter{Canvas: c, Text: r.textRenderer(c, r.textLook), Theme: r.theme, Scale: scale, shadows: &r.shadows}
	c.Save()
	c.ResetClip()
	c.SetTransform(gfx.Scale(scale, scale))
	c.ClipRect(region)
	view := region
	if withContent {
		c.Clear(r.theme.Window)
		if r.content != nil {
			paintTree(p, r.content, view)
		}
	}
	for _, l := range r.layers[from:to] {
		if l.win != nil {
			continue // painted in its popup
		}
		if l.Modal {
			p.Fill(r.fullRect(), r.theme.Scrim)
		}
		paintTree(p, l.Widget, view)
	}
	c.Restore()
}

// blurModal returns the index of the top modal layer when the theme
// blurs what is behind it, or -1.
func (r *Root) blurModal() int {
	if r.theme == nil || !(r.theme.ScrimBlur > 0) {
		return -1
	}
	for i := len(r.layers) - 1; i >= 0; i-- {
		if l := r.layers[i]; l.Modal && l.win == nil {
			return i
		}
	}
	return -1
}

// paintTree paints w and its subtree. clip is the visible area in the
// coordinates of w's parent.
func paintTree(p *Painter, w Widget, clip gfx.Rect) {
	b := w.WidgetBase()
	if b.hidden || b.rect.Empty() {
		return
	}
	// A widget, or one inside it, may draw up to overflowMargin outside
	// its rectangle (a focus ring), so cull only beyond that: a region
	// that holds a child's ring but not its parent's rectangle must still
	// reach the child.
	if b.rect.Inset(-overflowMargin).Intersect(clip).Empty() && !overflows(w) {
		return
	}
	p.Save()
	if b.themeFn != nil || b.textZoom != 0 || (b.parent == nil && b.owner != nil) {
		saved := p.Theme
		p.Theme = b.Theme()
		defer func() { p.Theme = saved }()
	}
	if b.dir != DirInherit || b.parent == nil {
		// A direction of its own, or the top of a layer (which
		// inherits from its owner or the Root); others inherit the
		// direction being painted.
		saved := p.dir
		p.dir = b.Direction()
		defer func() { p.dir = saved }()
	}
	p.Translate(b.rect.X+b.shift.X, b.rect.Y+b.shift.Y)
	local := gfx.Rect{X: clip.X - b.rect.X - b.shift.X, Y: clip.Y - b.rect.Y - b.shift.Y, W: clip.W, H: clip.H}
	if b.fade > 0 {
		// A transition's fade: the subtree is drawn into a layer that
		// is blended in at 1-fade. The layer is popped by the Restore
		// below.
		if b.fade >= 1 {
			p.Restore()
			return
		}
		p.Canvas.SaveLayer(1-b.fade, gfx.SrcOver)
		defer p.Restore()
	}
	w.Paint(p)
	if b.clip {
		p.Clip(b.Bounds())
		local = local.Intersect(b.Bounds())
	}
	off := childOffset(w)
	p.Translate(off.X, off.Y)
	local.X -= off.X
	local.Y -= off.Y
	for _, c := range b.children {
		paintTree(p, c, local)
	}
	if po, ok := w.(OverPainter); ok {
		p.Translate(-off.X, -off.Y)
		po.PaintOver(p)
	}
	p.Restore()
}

// overflows reports widgets that draw outside their rectangle (focus
// rings, shadows) and must not be culled at its edge.
func overflows(w Widget) bool {
	o, ok := w.(Overflower)
	return ok && o.Overflows()
}

// overflowMargin is how far an overflowing widget may draw outside its
// rectangle (focus rings, shadows): damage around it grows by this.
const overflowMargin = 32 // a dialog shadow (blur 18, dropped 6) fades out by 30

// --- input ---

// Handle feeds a window event to the tree. When the root's host is a
// *window.Window, events for other windows (not its popups) are
// ignored; any other host cannot tell windows apart, so it gets every
// event. A Root without a window (NewDialogRoot) ignores every event
// that has a window: Step hands those of its dialogs to their Roots.
//
// A close request (window.CloseEvent) for the root's own window is left to
// the caller, who calls Close for it, or the window stays open. Step does
// that by itself, so a loop of your own is best built on Step.
//
// If a field that was composing with an input method loses the focus
// while the event is handled (a click, Tab, a Focus or SetFocus call from a
// handler, or the window losing it), the composed text is committed into it and its
// OnChange is called when Handle is about to return, after the
// handler, not inside it. Outside Handle the commit is immediate.
//
// While a text widget's paste is on its way from another program
// (Linux), input waits for it, at most 2 seconds: Handle returns at once
// and the widgets get it after the paste.
func (r *Root) Handle(ev window.Event) {
	if r.holdsInput(ev) {
		return
	}
	r.handle(ev)
	r.playHeld()
}

func (r *Root) handle(ev window.Event) {
	// A focus move during the event (a click, Tab) queues the old
	// field's commit; it is delivered when the event has been handled,
	// so its OnChange can't remove a widget the event is still on its
	// way to (#62 review 6089 B2).
	r.flushCommits()
	r.hold()
	defer r.release()
	if ev.Target() != nil && r.windowless() {
		return // another Root's window
	}
	// Events from the root's popups are handled like the window's own,
	// with positions moved into window coordinates. Positions are in
	// the host's logical pixels, turned into the Root's (fromHost).
	var from *Layer
	var off gfx.Point
	if h, ok := r.host.(*window.Window); ok && ev.Target() != nil && ev.Target() != h {
		if ev.Target().Toplevel() != h {
			return
		}
		if from = r.layerOfWindow(ev.Target()); from == nil {
			return // a popup already closed
		}
		off = from.origin
	}
	if r.touchFilter(ev, off) {
		return
	}
	switch e := ev.(type) {
	case window.ResizeEvent, window.ScaleEvent, window.MoveEvent:
		if from != nil {
			from.pdirty = true
			r.needLayout = true
			return
		}
		if _, ok := ev.(window.ResizeEvent); ok {
			if r.keepWindow != nil {
				r.keepWindow(true)
			}
			// Also at the old size: a window that Show brings back on
			// Wayland has nothing on it until the next frame (#319), and
			// one that changes its renderer has lost what it showed.
			r.damageAll()
		}
		r.Layout()
	case window.CloseEvent:
		if from != nil { // the desktop dismissed the popup
			if from.Dismiss != nil {
				r.dismissLayer(from)
			} else {
				r.Pop(from)
			}
		}
	case window.FocusEvent:
		if from != nil {
			from.focused = e.Focused
		} else {
			r.mainFocus = e.Focused
		}
		focused := r.mainFocus || r.popupFocused()
		if focused == r.winFocus {
			return
		}
		r.winFocus = focused
		if r.focus != nil {
			r.focus.WidgetBase().Invalidate()
		}
		if !focused {
			r.mods = 0
			r.cancelDrag()
			if r.focus != nil {
				r.endComposition(r.focus)
			}
		}
	case window.PointerEvent:
		r.mods = e.Mods
		if e.Kind == window.PointerLeave {
			if r.ptrWin != e.Window {
				return // already entered another of our surfaces
			}
		} else if r.ptrWin != e.Window {
			r.ptrWin = e.Window
			r.cursor = 255 // set it on the new surface
		}
		r.pointerMoved(r.fromHost(e.X, e.Y, off), e.Kind)
	case window.ButtonEvent:
		r.mods = e.Mods
		r.buttonOn(from, r.fromHost(e.X, e.Y, off), e.Button, e.Pressed)
	case window.ScrollEvent:
		r.mods = e.Mods
		d := gfx.Point{X: e.DX, Y: e.DY}
		if z := r.zoom(); e.Precise && z != 1 {
			// A touchpad's pixels are the host's: divided by the zoom
			// the content moves 1:1 under the fingers. Wheel notches
			// scroll by lines, which are zoomed already.
			d = gfx.Point{X: d.X / z, Y: d.Y / z}
		}
		p := r.fromHost(e.X, e.Y, off)
		if !e.End || d != (gfx.Point{}) {
			r.scroll(p, d, e)
		}
		if e.End {
			r.scrollEnd(p, e)
		}
	case window.KeyEvent:
		r.mods = e.Mods
		defer func(was bool) { r.keyLost = was }(r.keyLost)
		r.keyLost = lostkey.Is(e)
		r.key(&KeyEvent{Key: e.Key, Code: e.Code, Pressed: e.Pressed, Repeat: e.Repeat, Mods: e.Mods, Layout: e.Layout})
	case window.TextEvent:
		r.textInput(e.Text)
	case window.DropEvent:
		r.drop(e)
	case window.DragEndEvent:
		if !r.dragEnded(e) && r.OnEvent != nil {
			r.OnEvent(ev)
		}
	case window.IMEEvent:
		// While text input is off (after endComposition, until the next
		// Frame enables it for the new field) an update can only belong
		// to a composition already ended, so it is dropped.
		if _, ok := r.host.(TextInputHost); ok && !r.tiSent {
			break
		}
		if c, ok := r.focus.(TextInputClient); ok {
			typed := r.showTyping()
			r.tiPreedit = e.Preedit
			c.IME(e)
			typed()
		}
	case window.AppearanceEvent:
		r.look, r.hasLook = e, true
		if r.FollowSystem {
			r.following = true
			r.followAppearance(e)
		} else {
			r.syncFollow() // drops a followed text scale
		}
	case window.MenuEvent:
		if !r.menuChosen(e) && r.OnEvent != nil {
			r.OnEvent(e)
		}
	case window.FileDialogEvent:
		if done := r.dialogs[e.ID]; done != nil {
			delete(r.dialogs, e.ID)
			done(e)
		} else if r.OnEvent != nil {
			r.OnEvent(e)
		}
	case window.ClipboardEvent:
		if done := r.clipReads[e.ID]; done != nil {
			delete(r.clipReads, e.ID)
			done(e)
		} else if r.OnEvent != nil {
			r.OnEvent(e)
		}
	case window.StateEvent:
		if from == nil && r.keepWindow != nil {
			r.keepWindow(false)
		}
		if from == nil && r.titleBar != nil {
			// The maximize button turns into Restore and back
			// (TitleBar.syncMaximize), even when the size stays.
			r.needLayout = true
			r.dirty = true
		}
		if r.OnEvent != nil {
			r.OnEvent(ev)
		}
	case window.TitleButtonsEvent:
		if r.titleBar != nil {
			r.needLayout = true // TitleBar.syncWindow
			r.dirty = true
		}
		if r.OnEvent != nil {
			r.OnEvent(ev)
		}
	case window.TitleBarEvent:
		if from == nil {
			// The window buttons come or go (TitleBar.syncWindow). The
			// Root may have a bar that it has not met as one yet.
			r.needLayout = true
			r.dirty = true
		}
		if r.OnEvent != nil {
			r.OnEvent(ev)
		}
	case wakeEvent, accessReady, accessRefresh, accessRequest, retiredWake:
		// radui's own events: Step acts on them, the app never sees them.
	default:
		if r.OnEvent != nil {
			r.OnEvent(ev)
		}
	}
}

// syncFollow applies the desktop's current appearance when FollowSystem
// was turned back on since the root last looked (issue #83): the latest
// AppearanceEvent the root was handed, else what the window's App
// knows. Without either nothing is known yet, and the desktop's first
// event applies it.
func (r *Root) syncFollow() {
	if r.FollowSystem == r.following {
		return
	}
	r.following = r.FollowSystem
	if r.FollowSystem {
		look, ok := r.look, r.hasLook
		if !ok {
			if app := r.windowApp(); app != nil {
				look, ok = app.Appearance(), true
			}
		}
		if ok {
			r.followAppearance(look)
		}
	}
	// A followed text scale counts again, or no longer does.
	if r.lastZoom > 0 && r.zoom() != r.lastZoom {
		r.zoomChanged()
	}
}

// followAppearance applies the desktop's scheme, accent colour and text
// scale.
func (r *Root) followAppearance(e window.AppearanceEvent) {
	r.setDeskScale(e.TextScale)
	s := r.theme.Scheme
	switch e.Scheme {
	case window.PreferDark:
		s = Dark
	case window.PreferLight:
		s = Light
	}
	// The desktop's accent replaces the app's own while it reports one
	// (unless KeepAccent); the app's comes back when it stops.
	acc := r.theme.tokens.Accent
	if r.sysAccent && acc != r.sysColor {
		r.sysAccent = false // the app set a theme of its own since
	}
	switch {
	case e.HasAccent && !r.KeepAccent:
		if !r.sysAccent {
			r.ownAccent, r.sysAccent = acc, true
		}
		acc = e.Accent
		acc.A = 255
		r.sysColor = acc
	case r.sysAccent:
		acc, r.sysAccent = r.ownAccent, false
	}
	t := r.theme.withSchemeAccent(s, acc)
	if t.Palette != r.theme.Palette || t.Scheme != r.theme.Scheme {
		r.SetTheme(t)
	}
}

// FileDialoger is implemented by hosts that show native file dialogs:
// ShowFileDialog shows one and returns an id, and the answer comes
// later as a window.FileDialogEvent with that id, through Root.Handle.
type FileDialoger interface {
	// ShowFileDialog shows the dialog, without waiting for the answer,
	// and returns its id.
	ShowFileDialog(window.FileDialog) int
}

// ShowFileDialog shows the desktop's file dialog and calls done with the
// answer, on the UI goroutine once Handle receives it (its Err is
// window.ErrDialogCancelled if the user dismissed it, and
// window.ErrNoFileDialogs where the desktop has no file dialog service).
// When the host is not a FileDialoger, done is called at once with
// window.ErrNoFileDialogs.
func (r *Root) ShowFileDialog(d window.FileDialog, done func(window.FileDialogEvent)) {
	h, ok := r.host.(FileDialoger)
	if !ok {
		done(window.FileDialogEvent{Filter: -1, Err: window.ErrNoFileDialogs})
		return
	}
	if r.dialogs == nil {
		r.dialogs = map[int]func(window.FileDialogEvent){}
	}
	// Register before showing: on macOS the answer is queued before
	// ShowFileDialog returns.
	id := h.ShowFileDialog(d)
	var ans window.FileDialogEvent
	then := r.later(func() { done(ans) })
	r.dialogs[id] = func(e window.FileDialogEvent) { ans = e; then() }
}

// Mods returns the modifier keys held at the last input event.
func (r *Root) Mods() window.Mods { return r.mods }

// Pointer returns the last pointer position in window coordinates.
func (r *Root) Pointer() gfx.Point { return r.pointer }

// hitTest returns the deepest widget under p (window coordinates) and
// whether a layer blocked the search.
func (r *Root) hitTest(p gfx.Point) Widget {
	for i := len(r.layers) - 1; i >= 0; i-- {
		l := r.layers[i]
		if l.passive {
			continue
		}
		if w := hitWidget(l.Widget, p); w != nil {
			return w
		}
		if l.Modal {
			return nil
		}
	}
	if r.content != nil {
		return hitWidget(r.content, p)
	}
	return nil
}

// hitWidget returns the deepest visible widget containing p, given in
// the coordinates of w's parent.
func hitWidget(w Widget, p gfx.Point) Widget {
	b := w.WidgetBase()
	if b.hidden || !contains(b.rect, p) {
		return nil
	}
	if h, ok := w.(HitTester); ok {
		if !h.HitTest(gfx.Point{X: p.X - b.rect.X, Y: p.Y - b.rect.Y}) {
			return nil
		}
	}
	if h, ok := w.(boxHitter); ok && !h.hitBox(gfx.Point{X: p.X - b.rect.X, Y: p.Y - b.rect.Y}) {
		return nil
	}
	if ic, ok := w.(Interceptor); ok && ic.Intercepts(gfx.Point{X: p.X - b.rect.X, Y: p.Y - b.rect.Y}) {
		return w
	}
	off := childOffset(w)
	q := gfx.Point{X: p.X - b.rect.X - off.X, Y: p.Y - b.rect.Y - off.Y}
	for i := len(b.children) - 1; i >= 0; i-- {
		if c := hitWidget(b.children[i], q); c != nil {
			return c
		}
	}
	return w
}

func chain(w Widget) []Widget {
	var out []Widget
	for ; w != nil; w = w.WidgetBase().parent {
		out = append(out, w)
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

func (r *Root) pointerEvent(w Widget, e PointerEvent) bool {
	// A handler run a moment ago, such as OnSelect as the pointer
	// came in, may have removed w: it has no theme or Root to work
	// with any more (#435).
	if w.WidgetBase().root != r {
		return false
	}
	e.Pos = w.WidgetBase().ToLocal(e.Pos)
	if e.Mods == 0 {
		e.Mods = r.mods
	}
	return w.Event(&e)
}

// bubble sends e (Pos in window coordinates) to w and its ancestors
// until one consumes it, and returns that widget.
func (r *Root) bubble(w Widget, e PointerEvent) Widget {
	for ; w != nil; w = w.WidgetBase().parent {
		if w.WidgetBase().Disabled() {
			continue
		}
		if r.pointerEvent(w, e) {
			return w
		}
	}
	return nil
}

// updateHover recomputes the hovered chain at the last pointer position
// and sends Enter and Leave events.
//
// A handler of those may change the tree or the layers, which updates
// the hover again from inside. r.hover therefore always holds just the
// widgets that were sent an Enter and no Leave yet, and an update that a
// nested one overtook stops.
func (r *Root) updateHover() {
	defer r.leave(true)()
	r.hoverMoved = false
	var target Widget
	if r.inWindow && r.capture == nil {
		target = r.hitTest(r.pointer)
	} else if r.capture != nil {
		return // hover is frozen during a capture
	}
	r.hoverGen++
	gen := r.hoverGen
	next := chain(target)
	common := 0
	for common < len(r.hover) && common < len(next) && r.hover[common] == next[common] {
		common++
	}
	if r.drag != nil && !r.drag.out {
		// A drag has the pointer (pointerMoved): what scrolls or is laid
		// out under it is not entered, and shows no tooltip. endDrag calls
		// again.
		next = next[:common]
	}
	changed := len(r.hover) > common || len(next) > common
	for len(r.hover) > common {
		w := r.hover[len(r.hover)-1]
		r.hover = r.hover[:len(r.hover)-1]
		w.WidgetBase().hovered = false
		r.pointerEvent(w, PointerEvent{Kind: PointerLeave, Pos: r.pointer})
		invalidateHover(w)
		if r.hoverGen != gen {
			break
		}
	}
	for k := common; k < len(next) && r.hoverGen == gen; k++ {
		w := next[k]
		if len(r.hover) != k || w.WidgetBase().root != r {
			break // a handler took part of the chain out of the tree
		}
		r.hover = append(r.hover, w)
		w.WidgetBase().hovered = true
		r.pointerEvent(w, PointerEvent{Kind: PointerEnter, Pos: r.pointer})
		invalidateHover(w)
	}
	r.updateCursor()
	if changed {
		r.tooltipHover()
	}
}

// leave notes that the pointer (or, for false, the focus) is moving,
// until the returned function is called.
func (r *Root) leave(pointer bool) func() {
	l, p := r.leaving, r.pointing
	r.leaving, r.pointing = true, pointer
	return func() { r.leaving, r.pointing = l, p }
}

func (r *Root) isLeaving() bool { return r != nil && r.leaving }

func invalidateHover(w Widget) {
	if h, ok := w.(HoverPainter); ok && h.PaintsHover() {
		w.WidgetBase().Invalidate()
	}
}

func (r *Root) updateCursor() {
	c := window.CursorDefault
	ch := r.hover
	if r.capture != nil {
		ch = chain(r.capture)
	}
	for i := len(ch) - 1; i >= 0; i-- {
		if cw, ok := ch[i].(Cursorer); ok && !ch[i].WidgetBase().Disabled() {
			c = cw.Cursor()
			break
		}
	}
	if c != r.cursor {
		r.cursor = c
		if l := r.layerOfWindow(r.ptrWin); l != nil && r.ptrWin != nil {
			l.win.SetCursor(c)
		} else {
			r.host.SetCursor(c)
		}
	}
}

// CursorChanged re-reads the cursor of the widgets under the pointer;
// call it when a widget's Cursor method would now answer differently.
func (r *Root) CursorChanged() { r.cursor = 255; r.updateCursor() }

func (r *Root) pointerMoved(p gfx.Point, kind window.PointerKind) {
	defer r.leave(true)()
	r.pointer = p
	if d := r.drag; d != nil && !d.out {
		if kind == window.PointerLeave {
			p = gfx.Point{X: -1, Y: -1} // out of the window
		}
		r.dragMove(p)
		return
	}
	if w := r.tipMute; w != nil && kind != window.PointerLeave && !w.WidgetBase().WindowRect().Contains(p) {
		r.tipMute = nil
	}
	switch kind {
	case window.PointerLeave:
		// With a popup window open, the pointer may only have moved
		// onto its surface and still be over the muted widget (#166).
		if !slices.ContainsFunc(r.layers, func(l *Layer) bool { return l.win != nil && !l.passive }) {
			r.tipMute = nil
		}
		r.inWindow = false
		r.hideTooltip()
		r.updateHover()
		return
	case window.PointerEnter:
		r.inWindow = true
	}
	r.inWindow = true
	if r.capture != nil {
		r.pointerEvent(r.capture, PointerEvent{Kind: PointerMove, Pos: p})
		return
	}
	r.updateHover()
	if len(r.hover) > 0 {
		r.bubble(r.hover[len(r.hover)-1], PointerEvent{Kind: PointerMove, Pos: p})
	}
}

// buttonOn is button for a press or release that arrived on layer
// from's popup (nil: on the window itself).
func (r *Root) buttonOn(from *Layer, p gfx.Point, btn window.Button, pressed bool) {
	if pressed && r.buttons&buttonBit(btn) != 0 {
		// A button that goes down was up: the release of its last press
		// got lost (the window system kept it, for a resize say). That
		// press is over. Counted as held, it would leave the capture
		// with one widget for good, and that widget would get every
		// later click (radgo #104). Two buttons that share a value
		// (ButtonOther), held at once, end each other's press too.
		r.cancelDrag()
		r.endPress()
	}
	if pressed && r.buttons == 0 {
		r.pressWin = nil
		if from != nil {
			r.pressWin = from.win
		}
	}
	r.button(p, btn, pressed)
}

// popupClosed ends the press when w is the popup the buttons went down
// on. The window system sends the release to the surface the press went
// to, and that surface is gone: KWin, for one, does not move the pointer
// focus while a button is held and drops the release, and the backends
// drop events for closed popups too. Without this the Root would count
// the button as held for good, keep the next press's capture after its
// release, and send every later click to that one widget (issue #88).
func (r *Root) popupClosed(w popupWindow) {
	if w == nil || w != r.pressWin || r.buttons == 0 {
		return
	}
	r.pressWin = nil
	r.endPress()
}

// buttonSet is a set of mouse buttons, a bit for each.
type buttonSet uint64

func buttonBit(b window.Button) buttonSet { return 1 << (uint(b) & 63) }

// endPress forgets the buttons held and cancels the press they made:
// their releases will not come.
func (r *Root) endPress() {
	r.buttons = 0
	if c := r.capture; c != nil {
		r.capture = nil
		c.Event(&PointerEvent{Kind: PointerCancel})
		c.WidgetBase().pressed = false
		c.WidgetBase().Invalidate()
	}
}

// lostRelease is above the coordinates at which a window reports a
// release that got lost, and below any other (window's lostPos, moved by
// a popup's origin and scaled).
const lostRelease = -1 << 16

func (r *Root) button(p gfx.Point, btn window.Button, pressed bool) {
	// After the click: it may close a window that is then not laid out.
	defer r.releaseMessages()
	if !pressed && p.X < lostRelease && p.Y < lostRelease {
		// Nobody knows when or where the button went up: no click and
		// no drop, the press is cancelled.
		if r.buttons &^= buttonBit(btn); r.buttons == 0 {
			r.cancelDrag()
			r.endPress()
			r.updateHover()
		}
		return
	}
	r.pointer = p
	if pressed {
		r.muteTip(chain(r.hitTest(p)))
	}
	r.hideTooltip()
	bit := buttonBit(btn)
	if d := r.drag; d != nil && !d.out {
		// Other buttons are ignored; the last release drops.
		if pressed {
			r.buttons |= bit
		} else if r.buttons &^= bit; r.buttons == 0 {
			r.dragRelease(p)
		}
		return
	}
	if pressed {
		defer func(was bool) { r.pressing = was }(r.pressing)
		r.pressing = true
		first := r.buttons == 0
		r.buttons |= bit
		lc := &r.lastClick
		now := r.now()
		near := 5.0
		if r.touch.emu || r.touch.tapping {
			near = touchClickSlop // two taps of a finger land further apart
		}
		if lc.button == btn && now.Sub(lc.at) < 450*time.Millisecond &&
			absf(p.X-lc.pos.X) < near && absf(p.Y-lc.pos.Y) < near {
			lc.count++
		} else {
			lc.count = 1
		}
		lc.at, lc.pos, lc.button = now, p, btn
		lc.presses++
		if first {
			r.pressLayers = len(r.layers)
		}
		if r.capture != nil {
			r.pointerEvent(r.capture, PointerEvent{Kind: PointerDown, Pos: p, Button: btn, Clicks: lc.count})
			return
		}
		target := r.hitTest(p)
		if target == nil || !r.inLayerOf(target) {
			if r.dismissOutside(target) {
				return
			}
		}
		// Focus follows the click to the nearest focusable widget,
		// except on a menu bar: its menus give the focus back.
		f := target
		for f != nil && !f.WidgetBase().Focusable() {
			f = f.WidgetBase().parent
		}
		f = pressedFrame(f)
		// A click on a part of a layer that cannot take focus clears the
		// focus, but through setFocus: it is not the app clearing it on
		// purpose, so Pop of the layer still restores the saved focus.
		if (f != nil || target != nil) && !inMenuBar(target) && !keepsFocus(target) && !r.pressKeepsFocus(target, f) {
			if f != nil {
				r.pressFocus(f)
			} else {
				r.setFocus(nil)
			}
		}
		defer r.actOn(target)()
		got := r.bubble(target, PointerEvent{Kind: PointerDown, Pos: p, Button: btn, Clicks: lc.count})
		if got == nil && btn == window.ButtonRight {
			for w := target; w != nil; w = w.WidgetBase().parent {
				if cm := w.WidgetBase().ContextMenu; cm != nil && !w.WidgetBase().Disabled() {
					if items := cm(); len(items) > 0 {
						r.popupMenu(w, items, gfx.Rect{X: p.X, Y: p.Y}, window.PopupBelow, nil)
					}
					return
				}
			}
		}
		// A press that closed the popup it went down on (popupClosed)
		// is over: its release will not come.
		if got != nil && got.WidgetBase().root == r && r.buttons != 0 {
			r.capture = got
			got.WidgetBase().pressed = true
			got.WidgetBase().Invalidate()
		}
		return
	}
	if r.buttons != 0 && r.buttons&bit == 0 {
		return // released already: the buttons still held are others
	}
	r.buttons &^= bit
	if r.buttons == 0 && r.releaseInMenu(p, btn) {
		return
	}
	if c := r.capture; c != nil {
		if r.buttons == 0 {
			r.capture = nil
			c.WidgetBase().pressed = false
			c.WidgetBase().Invalidate()
		}
		defer r.actOn(c)()
		r.pointerEvent(c, PointerEvent{Kind: PointerUp, Pos: p, Button: btn, Clicks: r.lastClick.count})
		if r.capture == nil {
			r.updateHover()
		}
	}
}

// releaseInMenu lets a press that opened a menu pick an item by dragging
// to it and releasing: the release goes to the menu under the pointer
// when that menu was opened by the press and the pointer has moved.
func (r *Root) releaseInMenu(p gfx.Point, btn window.Button) bool {
	lc := r.lastClick
	near := 5.0
	if r.touch.upPos == p {
		near = touchSlop // a finger's tap jitters more
	}
	if absf(p.X-lc.pos.X) < near && absf(p.Y-lc.pos.Y) < near {
		return false // a click: the menu stays open
	}
	target := r.hitTest(p)
	c := chain(target)
	if len(c) == 0 {
		return false
	}
	for i := r.pressLayers; i < len(r.layers); i++ {
		if r.layers[i].Widget == c[0] {
			m, ok := c[0].(*menu)
			if !ok {
				return false
			}
			if cp := r.capture; cp != nil {
				r.capture = nil
				// It does not get the release: tell it, so that it does not
				// think itself pressed for good.
				cp.Event(&PointerEvent{Kind: PointerCancel})
				cp.WidgetBase().pressed = false
				cp.WidgetBase().Invalidate()
				if m.root != r {
					return true // its handler closed the menu
				}
			}
			defer r.actOn(m)()
			r.pointerEvent(m, PointerEvent{Kind: PointerUp, Pos: p, Button: btn, Clicks: 1})
			r.updateHover()
			return true
		}
	}
	return false
}

// inLayerOf reports whether w is inside the topmost layer that has a
// Dismiss handler, or no such layer exists.
func (r *Root) inLayerOf(w Widget) bool {
	for i := len(r.layers) - 1; i >= 0; i-- {
		l := r.layers[i]
		if l.Dismiss == nil || l.passive {
			continue
		}
		top := chain(w)
		return len(top) > 0 && top[0] == l.Widget
	}
	return true
}

// dismissOutside dismisses dismissable layers above the widget that was
// clicked, and reports whether the click was used up doing so. A click
// on a menu keeps its open submenus.
func (r *Root) dismissOutside(target Widget) bool {
	var targetTop Widget
	if c := chain(target); len(c) > 0 {
		targetTop = c[0]
	}
	// Dismiss handlers can pop other layers (a submenu's closes its whole
	// menu), so decide from a copy and skip layers already gone.
	layers := append([]*Layer(nil), r.layers...)
	used := false
	for i := len(layers) - 1; i >= 0; i-- {
		l := layers[i]
		if l.Widget == targetTop {
			break
		}
		if l.Modal {
			break // clicks on a dialog's backdrop do nothing
		}
		if targetTop != nil && r.ownedBy(l, targetTop) {
			continue
		}
		if l.Dismiss != nil && !l.passive && r.hasLayer(l) {
			r.dismissLayer(l)
			used = true
		}
	}
	return used
}

// hasLayer reports whether l is still pushed.
func (r *Root) hasLayer(l *Layer) bool {
	for _, x := range r.layers {
		if x == l {
			return true
		}
	}
	return false
}

// ownedBy reports whether l is a submenu of the menu top, directly or
// through submenus between them.
func (r *Root) ownedBy(l *Layer, top Widget) bool {
	for depth := 0; l != nil && depth < 64; depth++ {
		sub, ok := l.Widget.(*menu)
		if !ok || sub.parent == nil {
			return false
		}
		if Widget(sub.parent) == top {
			return true
		}
		l = sub.parent.layer
	}
	return false
}

func absf(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

func (r *Root) scroll(p gfx.Point, d gfx.Point, e window.ScrollEvent) {
	r.pointer = p
	r.hideTooltip()
	if d := r.drag; d != nil && !d.out {
		defer r.refreshDrag() // what is under the pointer moved
	}
	target := r.capture
	if target == nil {
		target = r.hitTest(p)
	}
	took := r.bubble(target, PointerEvent{Kind: PointerScroll, Pos: p, Scroll: d, Precise: e.Precise, Time: e.Time, Momentum: e.Momentum})
	if took != nil && e.Precise && !e.Momentum {
		r.scrollTook = took
	}
}

// scrollEnd tells the widget that took a touchpad's scroll that the
// fingers left. Nothing changes for that, so it does not do what a
// scroll does besides.
func (r *Root) scrollEnd(p gfx.Point, e window.ScrollEvent) {
	w := r.scrollTook
	r.scrollTook = nil
	if w == nil {
		if w = r.capture; w == nil {
			w = r.hitTest(p)
		}
	}
	r.bubble(w, PointerEvent{Kind: PointerScrollEnd, Pos: p, Precise: true, Time: e.Time, Momentum: e.Momentum})
}

func (r *Root) key(e *KeyEvent) { r.keyTo(r.focus, e) }

// keyTo handles a key that was pressed with the focus on f.
func (r *Root) keyTo(f Widget, e *KeyEvent) {
	defer r.actOn(f)()
	if e.Pressed {
		r.hideTooltip()
		defer r.showTyping()()
	}
	if d := r.drag; d != nil && !d.out {
		// Keys steer the drag: Escape cancels it, the copy key
		// switches between move and copy.
		if e.Pressed && e.Key == window.KeyEscape {
			r.cancelDrag()
		} else {
			r.dragMove(d.pos)
		}
		return
	}
	if !e.Pressed {
		r.sendKey(f, e)
		// The release of a press that was sent again (below) is too.
		if k, ok := r.navKeys[e.Key]; ok {
			delete(r.navKeys, e.Key)
			r.sendKey(f, e.asNav(k))
		}
		return
	}
	if !e.Repeat {
		delete(r.navKeys, e.Key)
	}
	// The widget that has the pointer may run a drag of its own (a List's
	// or TabBar's reorder, a GridView's band): Escape cancels it wherever
	// the focus went during the press.
	if c := r.capture; e.Key == window.KeyEscape && c != nil && c != f && c.Event(e) {
		return
	}
	if r.sendKey(f, e) {
		return
	}
	// A keypad key that navigates and that nothing used comes again as
	// its navigation key, so shortcuts on the keypad's own keys win.
	if n := e.navEvent(); n != nil {
		if r.navKeys == nil {
			r.navKeys = map[window.Key]window.Key{}
		}
		r.navKeys[e.Key] = n.Key
		r.sendKey(f, n)
		return // none of the keys below is a navigation key
	}
	switch {
	case e.Key == window.KeyTab && e.Mods&^(window.ModCapsLock|window.ModNumLock|window.ModShift) == 0:
		r.moveFocus(e.Mods.Has(window.ModShift))
	case e.Key == window.KeyMenu && e.Mods&^(window.ModCapsLock|window.ModNumLock) == 0,
		e.Key == window.KeyF10 && e.Mods&^(window.ModCapsLock|window.ModNumLock) == window.ModShift:
		r.keyContextMenu()
	case e.Key == window.KeyF10 && e.Mods&^(window.ModCapsLock|window.ModNumLock) == 0:
		if !r.modalOpen() {
			openMenuBar(r.content)
		}
	case e.Key == window.KeyEscape:
		// The top layer that takes the keyboard; never one below a
		// modal layer.
		for i := len(r.layers) - 1; i >= 0; i-- {
			l := r.layers[i]
			if l.passive || l.Overlay {
				continue
			}
			if l.Dismiss != nil {
				r.dismissLayer(l)
				return
			}
			if l.Modal {
				return
			}
		}
	}
}

// sendKey offers e to f, which had the focus, and its ancestors and, for a
// press, to OnKey and the shortcuts, and reports whether one used it.
func (r *Root) sendKey(f Widget, e *KeyEvent) bool {
	for w := f; w != nil; w = w.WidgetBase().parent {
		if w.Event(e) {
			return true
		}
	}
	if !e.Pressed {
		return false
	}
	if r.OnKey != nil && r.OnKey(e) {
		return true
	}
	if typesText(f, e) {
		return false // the character is the field's (a TextEvent)
	}
	if !r.modalOpen() && menuShortcut(r.content, e) {
		return true
	}
	if r.actionShortcut(e) {
		return true
	}
	if r.ownerKey(e) { // a tool window's: the owner's shortcuts (toolwindow.go)
		return true
	}
	if l, ok := f.(lateKeyer); ok && l.lateKey(e) {
		return true
	}
	return r.zoomKey(e)
}

// lateKeyer is a widget with keys that came to it after its first release:
// it is offered a press only when nothing of the program's used it, so
// that the program's shortcuts go on working.
type lateKeyer interface{ lateKey(e *KeyEvent) bool }

// keyContextMenu opens the context menu of the focused widget, or of
// the nearest ancestor that has one, as a right click on it would: the
// Menu key and Shift+F10 do this when no widget took the key. The menu
// hangs from the caret of a text widget, else from the focused widget's
// top left.
func (r *Root) keyContextMenu() {
	f := r.focus
	if f == nil {
		return
	}
	for w := f; w != nil; w = w.WidgetBase().parent {
		cm := w.WidgetBase().ContextMenu
		if cm == nil {
			continue
		}
		if w.WidgetBase().Disabled() {
			return
		}
		items := cm()
		if len(items) == 0 || f.WidgetBase().root != r {
			return // no menu, or cm took f, what it hangs from, out of the tree
		}
		wr := f.WidgetBase().WindowRect()
		anchor := gfx.Rect{X: wr.X, Y: wr.Y, H: wr.H}
		if c, ok := f.(interface{ CaretRect() gfx.Rect }); ok {
			if cr := c.CaretRect(); cr.H > 0 {
				anchor = cr
			}
		}
		r.popupMenu(w, items, anchor, window.PopupBelow, nil)
		return
	}
}

func (r *Root) textInput(s string) { r.textTo(r.focus, s) }

func (r *Root) textTo(f Widget, s string) {
	defer r.showTyping()()
	defer r.actOn(f)()
	e := &TextEvent{Text: s}
	for w := f; w != nil; w = w.WidgetBase().parent {
		if w.Event(e) {
			return
		}
	}
}

// --- tooltips ---

// tipOwner returns the widget of the chain ch whose Tooltip shows: the
// innermost that has one, or nil.
func tipOwner(ch []Widget) Widget {
	for i := len(ch) - 1; i >= 0; i-- {
		if ch[i].WidgetBase().Tooltip != "" {
			return ch[i]
		}
	}
	return nil
}

// muteTip keeps the tooltip of the widget under the pointer, the end of
// the chain ch, away until the pointer has left it: after a press or
// with a popup open the user is done reading it, and it would cover
// what they opened.
func (r *Root) muteTip(ch []Widget) {
	if w := tipOwner(ch); w != nil {
		r.tipMute = w
	}
	// A CodeEditor's mark tips are muted one at a time (hoverTip).
	for _, w := range ch {
		if c, ok := w.(*CodeEditor); ok {
			c.tipMuted = c.tipText
		}
	}
}

// tipHeld reports whether w gets no tooltip: it is muted, or a popup of
// its own, or of a widget inside it, is open, or a menu of a widget
// around it.
func (r *Root) tipHeld(w Widget) bool {
	if w == r.tipMute {
		return true
	}
	for _, l := range r.layers {
		if l.passive || l.Dismiss == nil {
			continue
		}
		for o := l.Owner; o != nil; o = o.WidgetBase().parent {
			if o == w {
				return true
			}
		}
		if _, ok := l.Widget.(*menu); ok && l.Owner != nil {
			for o := w; o != nil; o = o.WidgetBase().parent {
				if o == l.Owner {
					return true
				}
			}
		}
	}
	return false
}

func (r *Root) tooltipHover() {
	owner := tipOwner(r.hover)
	if owner == r.tipFor {
		return
	}
	r.hideTooltip()
	if owner == nil || r.tipHeld(owner) {
		return
	}
	r.tipFor = owner
	r.tipTimer = r.After(600*time.Millisecond, func() {
		r.tipTimer = nil
		if r.tipFor != owner || owner.WidgetBase().root != r || r.tipHeld(owner) {
			return
		}
		tip := newTooltip(owner.WidgetBase().Tooltip)
		wr := owner.WidgetBase().WindowRect()
		// Under the widget at the pointer, or above it near the bottom.
		anchor := gfx.Rect{X: r.pointer.X, Y: wr.Y - 4, H: wr.H + 8}
		r.tipLayer = &Layer{Widget: tip, Anchor: anchor, passive: true, Owner: owner}
		r.Push(r.tipLayer)
	})
}

func (r *Root) hideTooltip() {
	if r.tipTimer != nil {
		r.tipTimer()
		r.tipTimer = nil
	}
	if r.tipLayer != nil {
		l := r.tipLayer
		r.tipLayer = nil
		r.Pop(l)
	}
	r.tipFor = nil
}

// scroller is implemented by scrolling containers.
type scroller interface {
	Widget
	ScrollIntoView(w Widget)
}

// accessStamp changes whenever the accessibility tree may have.
func (r *Root) accessStamp() uint64 {
	s := (r.paints + r.unseen) << 1
	if r.winFocus {
		s |= 1
	}
	return s + 2 // never 0, which means "not sent"
}

// modalOpen reports whether a modal layer or a dialog window
// (ShowDialogWindow) is showing.
func (r *Root) modalOpen() bool {
	if len(r.dialogRoots) > 0 {
		return true
	}
	for _, l := range r.layers {
		if l.Modal {
			return true
		}
	}
	return false
}
