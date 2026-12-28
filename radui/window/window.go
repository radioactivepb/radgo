package window

import (
	"errors"
	"fmt"
	"image"
	"iter"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
)

// ErrUnsupported is returned on platforms without a backend.
var ErrUnsupported error = unsupportedError("window: platform not supported")

// unsupportedError is an error with fixed text (the v0.5.0 text of
// ErrUnsupported) that also matches errors.ErrUnsupported under errors.Is.
type unsupportedError string

func (e unsupportedError) Error() string { return string(e) }

// Is reports whether target is errors.ErrUnsupported.
func (e unsupportedError) Is(target error) bool { return target == errors.ErrUnsupported }

// Options configure a new window. Sizes are in logical units, which the
// window's Scale converts to device pixels.
//
// The zero Options make a 640 by 480 window with no title and no size
// limits.
//
// Width, Height and the size limits are capped at 16384 logical units.
// On Wayland the window is also kept to at most 16384 device pixels on a
// side, title bar and margins included, so its framebuffer fits the
// compositor's shared memory size; at scale 2 that is about 8192 logical.
// Where the compositor suggests a largest size, usually the screen without
// its panels, a window opens no larger than that, unless its smallest size
// is; SetSize can still ask for more.
//
// On Windows a window without an Owner or Positioned opens no larger than
// the work area of its monitor, frame included, and no MinWidth or
// MinHeight keeps a window larger than that.
type Options struct {
	// Title is the window's title; it can be changed with SetTitle.
	Title  string
	Width  int // default 640
	Height int // default 480
	// AppID identifies the application to the desktop (Wayland app_id,
	// used to match a .desktop file).
	AppID               string
	MinWidth, MinHeight int
	MaxWidth, MaxHeight int // 0 means unlimited
	// HandleCloseKey makes Command-W on macOS reach the app as an
	// ordinary KeyEvent instead of closing the window through the Window
	// menu, so an app with tabs or documents can close one of those first.
	// The window then closes on Command-W only if the app calls Close; the
	// Close menu item still works with the mouse. So when Command-W finds
	// nothing left to close (the last tab or document), the app should
	// close the window itself, or the key does nothing. Command-Q still sends a
	// CloseEvent to every window. The key is matched by position (the
	// key where W sits on a US layout), so on layouts such as AZERTY or
	// Dvorak the layout's own W key still closes the window through the
	// menu. It has no effect on other platforms, where no key closes a
	// window by itself.
	HandleCloseKey bool
	// CustomTitleBar opens the window without the system's title bar,
	// for an app that draws its own in the top of its content (tabs,
	// a search field or account controls beside the window buttons, as
	// in a GNOME header bar); package widget's TitleBar is one. The
	// window keeps its resize borders and, where the platform draws
	// one, its shadow. SetTitleBarAreas says which parts of the content
	// move the window, and SystemButtons where the platform's own
	// window buttons stay (macOS).
	//
	// Per platform: Wayland asks for client-side decorations
	// (xdg-decoration) and draws only the resize border and shadow,
	// moving, resizing and showing the window menu with xdg_toplevel
	// requests (a compositor that insists on server-side decorations
	// still draws its title bar); X11 sets _MOTIF_WM_HINTS for no
	// decorations, so the window manager draws no frame, border or
	// shadow, and the window resizes from a 6-pixel band inside its
	// edges and moves with _NET_WM_MOVERESIZE (the window menu is
	// _GTK_SHOW_WINDOW_MENU, which only some window managers answer);
	// Windows extends the content over the caption with WM_NCCALCSIZE
	// and answers WM_NCHITTEST (HTCAPTION, HTMAXBUTTON for Snap
	// Layouts, and the top resize edge); macOS uses a full-size content
	// view with a transparent, titleless title bar, keeps the
	// traffic-light buttons and moves the window only from the drag
	// areas. It is ignored for popups.
	CustomTitleBar bool
	// PreferSystemTitleBar, with CustomTitleBar, has the app draw the title
	// bar only where the desktop draws none for it: under GNOME on Wayland,
	// for example. On X11, Windows and macOS, and on Wayland under KDE and
	// others with xdg-decoration, the window then has the system's title
	// bar. Window.CustomTitleBar says which it is, right from the start, and
	// a TitleBarEvent when it changes. Ignored without CustomTitleBar.
	PreferSystemTitleBar bool
	// Undecorated opens the window without a title bar and border; see
	// Window.SetDecorated, which changes it later.
	Undecorated bool
	// Corners says whether the window has round corners: by default as the
	// desktop's own windows do. See Window.SetCorners, which changes it
	// later. It is ignored for popups and layer surfaces.
	//
	// Experimental: new in 1.3.
	Corners Corners
	// NoTouchEmulation stops touch and pen input from also being
	// reported as pointer and button events (see TouchEvent and
	// PenEvent), for apps that handle TouchEvent and PenEvent
	// themselves. A popup inherits it from its top-level window.
	NoTouchEmulation bool
	// Owner makes the new window belong to Owner, an open, shown
	// top-level window of the same App: a dialog. The desktop keeps it
	// above Owner, leaves it out of the task bar, gives it no minimize
	// or maximize button where the platform draws them, and places it
	// over Owner (the compositor places it on Wayland). It closes with
	// Owner and hides and shows with it, without a CloseEvent. Nil
	// means an ordinary top-level window. NewWindow returns ErrBadOwner
	// for an owner it cannot take. See "Owned and modal windows" in the
	// package doc.
	Owner *Window
	// Modal makes an owned window block its Owner until it closes or
	// is hidden: the desktop is told where it has a way, and Poll
	// delivers no pointer, button, key, text, scroll, touch, pen,
	// gesture or drop events for Owner and its popups, except the ends
	// of presses delivered before (a button release, a key release, a
	// touch lifted). A press on Owner raises the modal window. It is
	// ignored without Owner.
	Modal bool
	// Sheet shows a modal owned window (Owner and Modal set, not
	// ToolWindow) on macOS as a sheet: attached under its owner's title
	// bar and moving with it, with no title bar or close button of its
	// own, and not movable or resizable by the user. Give it a way out
	// in its content, such as a Cancel button, or on Escape. The owner
	// may be full screen, or itself a sheet. A window shows one sheet at
	// a time: a second one waits, not yet on the screen, until the first
	// is closed or hidden. The sheet appears with the first Poll after
	// NewWindow or Show; it also waits while the owner is minimized or
	// has a panel of macOS's own. Positioned, CustomTitleBar and
	// Undecorated are ignored for it, SetScreenPosition, SetKeepAbove
	// and SetDecorated return false, and SetMaximized, SetFullscreen and
	// Minimize do nothing.
	//
	// Ignored on other platforms, where the window is an ordinary modal
	// one, and without Owner and Modal.
	//
	// Experimental: no app uses it yet. It was tried on macOS 27; see
	// "Owned and modal windows" in the package doc.
	Sheet bool
	// ToolWindow makes an owned window (Owner set) a tool window, such
	// as a floating panel or a palette, instead of a dialog: it is never
	// modal (Modal is ignored), the desktop types it as a utility
	// window, and on macOS it is not a child window, so it does not move
	// with Owner. Without Positioned, the window manager places it on X11
	// and Wayland, and Windows and macOS center it over Owner. Like any
	// owned window it stays above Owner, stays out of the task bar, and
	// closes and hides with Owner. Ignored without Owner.
	ToolWindow bool
	// ScreenX and ScreenY, with Positioned, ask for the top left of the
	// new window's frame on the desktop, in the coordinates of
	// SetScreenPosition, before the window is first shown. The window
	// is kept inside the work area of the monitor that holds the point.
	// Ignored on Wayland, where the compositor places windows.
	ScreenX, ScreenY int
	// Positioned makes NewWindow use ScreenX and ScreenY.
	Positioned bool
	// Maximized opens the window maximized, without showing it at its normal
	// size first. Width and Height are the size it goes back to. As after
	// SetMaximized, the window manager may refuse; State says what it did,
	// on X11 only once events have come in.
	Maximized bool
	// SessionName names the window in the app's session (App.OpenSession),
	// such as "main": the desktop then opens it with the size and state it
	// had when a window of that name was closed last, and in its old place
	// where the desktop thinks that right. What it remembers goes before
	// Width, Height and Maximized, which are for the first time. Names are
	// UTF-8 text of at most 1024 bytes, and NewWindow fails for the name
	// of another open window, a hidden one included. Empty, or without a
	// session, the window is not remembered.
	//
	// Experimental: see App.OpenSession.
	SessionName string
	// SessionOwnSize opens a remembered window at Width x Height all the
	// same, for an app that saves its windows' sizes itself: the desktop's
	// may be older. The place and a maximized, fullscreen or tiled state are
	// still the desktop's, and Width x Height is what the window goes back to
	// from such a state. Ignored without SessionName.
	//
	// Experimental: see App.OpenSession.
	SessionOwnSize bool
	// Renderer draws the window and its popups; nil is the CPU renderer,
	// which also draws whenever this one can't (see Window.RendererInfo).
	// Package gfx/gpu has one that uses the graphics card. It works on
	// Wayland (on 64-bit x86 and Arm), on Macs with Apple silicon and,
	// except for popups, on Windows, for apps that use package widget or
	// draw their frames with Window.BeginFrame, and is ignored elsewhere.
	// All windows should share one. A window with an Owner uses the owner's
	// unless it is given another one or CPURenderer.
	Renderer Renderer
	// Translucent says that the app wants what is behind the window to
	// show through, where it leaves the background partly transparent. On
	// a window without it, such pixels come out dark, or on macOS mixed
	// with the window's own background colour. Only the CPU renderer on
	// Wayland goes by the pixels then and shows what is behind them. So
	// false promises nothing, whereas SetTranslucent(false) promises that
	// every pixel is opaque. It changes nothing on X11, where
	// Window.Translucent stays false. SetTranslucent changes it later, and
	// SetBlur blurs what shows through.
	Translucent bool
	// Layer, when not nil, makes the window a layer surface: a launcher, a
	// panel or another part of the desktop that is above or below all
	// windows and that the app places on the screen. Nil means an ordinary
	// window. Width or Height may then be 0 to fill the screen between two
	// anchored edges. Owner is an error (ErrBadOwner), and Maximized,
	// SessionName, the size limits and the options for title bars and
	// positions are ignored. NewWindow returns ErrNoLayerShell where the
	// desktop has none, and an error when the desktop closes the surface at
	// once, as it may without a monitor.
	//
	// Experimental: new in 1.1.
	Layer *LayerOptions
}

// AppOptions are the settings of an app as a whole, for
// NewAppWithOptions. The zero value is what NewApp does. So far they are
// all about macOS, which adds items of its own to an app's menus; other
// systems ignore them.
//
// Experimental: new in 0.7.
type AppOptions struct {
	// NoSystemTabs turns off macOS's window tabs for the app, such as
	// one with tabs of its own. The system then adds no Show Tab Bar,
	// Show All Tabs, Move Tab to New Window or Merge All Windows item to
	// the View and Window menus, and a new window never joins another as
	// a tab, neither in full screen nor where the user prefers tabs. It
	// holds for every window of the program, those of other libraries
	// included, until App.Close. False leaves it to the system. It does
	// nothing on other systems.
	//
	// Experimental: new in 0.7.
	NoSystemTabs bool
	// NoSystemFullScreenItem stops macOS from adding an "Enter Full
	// Screen" item of its own to the menus, for an app whose menus have
	// one. Window.SetFullscreen and the window's green button work as
	// before. It registers NSFullScreenMenuItemEverywhere as a default
	// of the running program only: nothing is written to the user's
	// settings, a value set there wins, and it lasts until the program
	// ends, also after App.Close. It does nothing on other systems.
	//
	// Experimental: new in 0.7.
	NoSystemFullScreenItem bool
}

// App owns the connection to the window system and every window opened
// through it. Create one with NewApp, and use it from one goroutine; on
// macOS that must be the main goroutine.
type App struct {
	opts    AppOptions // NewAppWithOptions's copy
	be      backend
	err     error
	windows []*Window
	queue   []Event
	closed  bool
	// pushed counts the events queued for the app, and handled those of
	// them the app has dealt with: an event counts as handled when the
	// app comes back to Poll after it was given it, so all it did in
	// answer, drawing included, is done. The X11 input method glue holds
	// a key until the app has handled the events queued before it (#47
	// comment 6585 B1 and S1).
	pushed, handled uint64
	// at is the number, as pushed counts, of the event the app was given
	// last. See unseen.
	at uint64
	// moveDrops are the moves whose sources wait for the app.
	moveDrops []*moveDrop

	// clipReads are the clipboard reads not answered yet, and clipID the
	// latest ID (clipread.go).
	clipReads []*clipRead
	clipID    int

	desk     desktop // nil where there are no desktop services
	dialogID int
	// cursors are the images of NewCursor's cursors. Backends read
	// them through customCursor on their own threads (the Win32 UI
	// thread in WM_SETCURSOR), so cmu guards cursors; nextCursor is
	// where NewCursor looks for a free value first.
	cmu        sync.Mutex
	cursors    map[Cursor]*cursorImage
	nextCursor Cursor
	pmu        sync.Mutex // guards posted
	posted     []Event
	keep       atomic.Bool // SetKeepRunning; read on the Windows UI thread too
}

// NewApp connects to the window system. A connection error is reported by
// Err and by the first NewWindow call, and Running then returns false.
func NewApp() *App { return NewAppWithOptions(nil) }

// NewAppWithOptions is NewApp with settings for the app as a whole; nil
// means all defaults, as NewApp has them. It copies the options.
//
// Experimental: new in 0.7.
func NewAppWithOptions(o *AppOptions) *App {
	a := &App{}
	if o != nil {
		a.opts = *o
	}
	a.be, a.err = newBackend(a)
	if a.err == nil {
		a.desk = newDesktop(a)
	}
	return a
}

// Err returns the first fatal error, such as a lost connection.
func (a *App) Err() error { return a.err }

// Running reports whether the app should keep looping: it has a working
// connection and at least one open window, or none while SetKeepRunning
// is on.
func (a *App) Running() bool {
	if a.err != nil || a.closed {
		return false
	}
	if a.keep.Load() {
		return true
	}
	for _, w := range a.windows {
		if w.parent == nil {
			return true
		}
	}
	return false
}

// NewWindow opens a window of o's size (Width and Height in logical
// units, 640 by 480 where not positive) and returns it. Call it on the
// goroutine that called NewApp.
//
// Normally it comes up in front with the keyboard while one of the app's
// windows has it. Desktops may put the window of a program in the background
// behind the one in use; Activate asks for the front then.
//
// It fails with the app's error when the app already has one (App.Err),
// such as no connection to the compositor, with ErrUnsupported on a
// platform without a backend, with an error after App.Close, or with
// the backend's error when the desktop refuses the window. On failure
// no window is made. The App owns the window until Close.
func (a *App) NewWindow(o Options) (*Window, error) {
	if a.err != nil {
		return nil, a.err
	}
	if a.closed {
		// The backend is gone: Windows' UI thread has stopped and would
		// return no window at all (#161).
		return nil, errAppClosed
	}
	if o.Layer != nil {
		var err error
		if o, err = a.layerOptions(o); err != nil {
			return nil, err
		}
	} else {
		if o.Width <= 0 {
			o.Width = defaultWidth
		}
		if o.Height <= 0 {
			o.Height = defaultHeight
		}
	}
	if err := a.checkOwner(o); err != nil {
		return nil, err
	}
	if err := a.checkSessionName(o.SessionName); err != nil {
		return nil, err
	}
	o = capOptions(o)
	o = a.placeStart(o)
	w := &Window{owner: o.Owner, modal: o.Modal && o.Owner != nil && !o.ToolWindow, tool: o.ToolWindow && o.Owner != nil, app: a, width: o.Width, height: o.Height, scale: 1, title: o.Title, customOption: o.CustomTitleBar, preferSystem: o.PreferSystemTitleBar, undecorated: o.Undecorated, corners: min(o.Corners, CornersRound), sessionName: o.SessionName,
		minW: max(o.MinWidth, 0), minH: max(o.MinHeight, 0), maxW: max(o.MaxWidth, 0), maxH: max(o.MaxHeight, 0)}
	w.layer = o.Layer
	w.customTitle = w.appTitleBar(true) // until the backend knows better
	wb, err := a.be.newWindow(w, o)
	if err != nil {
		return nil, err
	}
	w.be = wb
	w.noTouchEmu = o.NoTouchEmulation
	w.translucent = o.Translucent
	if o.Renderer == nil && o.Owner != nil {
		w.renderer = o.Owner.renderer
	} else if o.Renderer != nil && o.Renderer.WindowRenderer() != nil {
		w.renderer = o.Renderer
	}
	a.windows = append(a.windows, w)
	if o.Owner != nil {
		o.Owner.owned = append(o.Owner.owned, w)
	}
	return w, nil
}

// Poll returns the events that are ready. When nothing is pending it
// waits until something happens: input, a window change, or a window
// becoming ready for its next frame after Present. Use it as
//
//	for ev := range app.Poll() { ... }
func (a *App) Poll() iter.Seq[Event] {
	return a.PollTimeout(-1)
}

// PollTimeout is Poll with a limit on how long it waits; a negative
// timeout waits indefinitely and zero never waits.
func (a *App) PollTimeout(timeout time.Duration) iter.Seq[Event] {
	a.takePosted()
	// The app is back: what it was given before is handled, and what
	// is still queued is not.
	a.handled = a.pushed - uint64(len(a.queue))
	a.finishDrops(nil)
	if a.err == nil && !a.closed && len(a.queue) == 0 && !a.frameDue() {
		if err := a.be.wait(timeout); err != nil && a.err == nil {
			a.err = err
		}
	} else if a.err == nil && !a.closed {
		if err := a.be.wait(0); err != nil && a.err == nil {
			a.err = err
		}
	}
	a.takePosted()
	for _, w := range a.windows {
		w.frameReady = false
	}
	evs := a.queue
	a.queue = nil
	before := a.pushed - uint64(len(evs))
	return func(yield func(Event) bool) {
		for i, e := range evs {
			a.at = before + uint64(i) + 1
			e, ok := a.admit(e)
			if d, isDrop := e.(DropEvent); isDrop && d.late != nil {
				d.late.given, d.late.lost = ok, !ok
			}
			if !ok { // held back by a modal window (owned.go)
				continue
			}
			if c, isClip := e.(ClipboardEvent); isClip && !a.clipAnswered(c) {
				continue // cancelled since it was queued
			}
			if s, ok := e.(SuspendEvent); ok && !s.news() {
				continue
			}
			if !yield(e) {
				a.queue = append(evs[i+1:len(evs):len(evs)], a.queue...)
				return
			}
		}
	}
}

// nothingToWaitFor reports whether a backend's wait should end at once
// because the app has no window to wait on. With SetKeepRunning on it
// must keep waiting (for a ReopenEvent, a QuitEvent, a posted event or
// the timeout): returning straight away would make a loop over Running
// spin a core while no window is open.
func (a *App) nothingToWaitFor() bool {
	return len(a.windows) == 0 && !a.keep.Load()
}

func (a *App) frameDue() bool {
	for _, w := range a.windows {
		if w.frameReady {
			return true
		}
	}
	return false
}

func (a *App) push(e Event) {
	a.queue = append(a.queue, e)
	a.pushed++
}

// unseen reports whether event number seq (pushed right after it was
// queued) has not been given to the app yet. A backend can take a drag's
// move and its release in one go; when the app answers the move with
// StartDrag, the button is up already and the app does not know it. That
// drag is dropped where the button went up (#172).
func (a *App) unseen(seq uint64) bool { return seq > a.at }

// SetClipboard puts text on the system clipboard.
func (a *App) SetClipboard(text string) {
	if a.be != nil && a.err == nil {
		a.be.setClipboard(false, text)
	}
}

// Clipboard returns the clipboard's text, waiting briefly for the
// application that owns it to send it. ok is false when the clipboard
// holds no text, or the owner did not send it in time.
//
// The wait blocks the caller. On Wayland it lasts at most 2 seconds. On
// X11 it ends 2 seconds after the owner's last answer and lasts at most
// 10 seconds in all (only an owner that keeps sending reaches that; the
// total leaves out waits for the X server's own replies);
// meanwhile the backend keeps repainting exposed parts of the windows
// from their last frames and answering the window manager's pings, and
// input waits for the next Poll. PrimarySelection waits the same way.
// Window.RequestClipboard reads without a wait.
func (a *App) Clipboard() (text string, ok bool) {
	if a.be == nil || a.err != nil {
		return "", false
	}
	return a.be.clipboard(false)
}

// SetPrimarySelection sets the primary selection, the text pasted with
// the middle button on Linux. Elsewhere it is kept inside the app.
func (a *App) SetPrimarySelection(text string) {
	if a.be != nil && a.err == nil {
		a.be.setClipboard(true, text)
	}
}

// PrimarySelection returns the primary selection's text.
func (a *App) PrimarySelection() (text string, ok bool) {
	if a.be == nil || a.err != nil {
		return "", false
	}
	return a.be.clipboard(true)
}

// errAppClosed is NewWindow's error after App.Close.
var errAppClosed = errors.New("window: app is closed")

// Close closes every window and the connection, and removes the temporary
// files of drops and drags. Call it when the loop has ended, also when all
// windows are closed already.
func (a *App) Close() {
	for len(a.windows) > 0 {
		a.windows[0].Close()
	}
	if a.desk != nil && !a.closed {
		a.desk.close()
	}
	if a.be != nil && !a.closed {
		a.finishDrops(nil)
		a.be.close()
	}
	a.closed = true
}

// Window is a top-level or popup window with a CPU framebuffer. Use it
// from the goroutine that owns its App.
type Window struct {
	app           *App
	be            windowBackend
	width, height int     // logical size
	scale         float64 // device pixels per logical unit
	title         string
	focused       bool
	closed        bool
	hidden        bool // by Hide
	state         WindowState
	optionAsAlt   OptionAsAlt    // SetOptionAsAlt
	customOption  bool           // Options.CustomTitleBar
	preferSystem  bool           // Options.PreferSystemTitleBar
	undecorated   bool           // Options.Undecorated, SetDecorated
	customTitle   bool           // the app draws the title bar now (decorations.go)
	suspended     bool           // Suspended (suspend.go)
	toldSuspended bool           // what the last SuspendEvent given to the app said
	sessionName   string         // Options.SessionName
	titleMu       sync.Mutex     // guards titleAreas and customTitle: read on the Windows UI thread
	titleAreas    []TitleBarArea // from SetTitleBarAreas
	frameReady    bool           // Poll returns: a frame is wanted, or the last one is done
	needsFrame    bool           // NeedsFrame: set by wantFrame, until the next present
	needsLate     bool           // wantFrame came while Framebuffer waited: the frame drawn into it is too old
	drawnW        int            // FramebufferSize when Framebuffer returned
	drawnH        int
	// minW to maxH are the size limits (logical, 0 none), from Options,
	// SetMinSize and SetMaxSize.
	minW, minH, maxW, maxH int

	parent   *Window   // of a popup
	children []*Window // open popups, oldest first
	x, y     int       // popup position in the top-level's content
	margin   int       // popup shadow margin

	// Owned windows (owned.go): the window's Options.Owner and Modal,
	// the open windows it owns (oldest first), whether its owner's Hide
	// hid it, and the input the app has been given and not seen end
	// (a top-level window's, for it and its popups; on a popup, the
	// buttons pressed on it).
	owner         *Window
	modal         bool
	owned         []*Window
	hiddenByOwner bool
	// sheet is set while a native sheet, such as macOS's print panel,
	// hangs on the window: it holds back the window's input as a modal
	// window does (App.admitted).
	sheet bool
	// tool is Options.ToolWindow with an Owner (toolwindow.go).
	tool bool
	// layer is Options.Layer, a copy (layer.go).
	layer       *LayerOptions
	held        heldInput
	pressedHere uint64

	noTouchEmu bool       // Options.NoTouchEmulation
	touch      touchState // pointer emulation for touch and pen
	cursor     Cursor     // set with SetCursor

	renderer    Renderer // Options.Renderer, or that of a popup's parent
	translucent bool     // Options.Translucent, and always for a popup
	opaque      bool     // the app said so with SetTranslucent(false)
	blur        bool     // SetBlur
	corners     Corners  // Options.Corners, SetCorners
}

// Size returns the window's content size in logical units.
func (w *Window) Size() (width, height int) { return w.width, w.height }

// App returns the app the window belongs to.
func (w *Window) App() *App { return w.app }

// Scale returns how many device pixels make one logical unit. It may be
// fractional, for example 1.25.
func (w *Window) Scale() float64 { return w.scale }

// FramebufferSize returns the content size in device pixels.
func (w *Window) FramebufferSize() (width, height int) {
	return scaled(w.width, w.scale), scaled(w.height, w.scale)
}

// maxWindowSide is the largest window side, and size limit, NewWindow
// accepts, in logical units. Bigger sizes wrapped in the int32 sizes the
// platforms take (#330).
const maxWindowSide = 16384

// defaultWidth and defaultHeight are the size of a window whose Options.Width
// or Height is 0.
const defaultWidth, defaultHeight = 640, 480

// capOptions caps o's sizes at maxWindowSide; a MaxWidth or MaxHeight of
// 0 stays unlimited.
func capOptions(o Options) Options {
	o.Width, o.Height = min(o.Width, maxWindowSide), min(o.Height, maxWindowSide)
	o.MinWidth, o.MinHeight = min(o.MinWidth, maxWindowSide), min(o.MinHeight, maxWindowSide)
	o.MaxWidth, o.MaxHeight = min(o.MaxWidth, maxWindowSide), min(o.MaxHeight, maxWindowSide)
	return o
}

// maxDeviceSide is the largest framebuffer side in device pixels on
// Wayland: a 16384 by 16384 ARGB buffer is 1 GiB, well inside the int32
// size of wl_shm.create_pool (#330).
const maxDeviceSide = 16384

// fitScale caps a logical content size so the whole buffer, the content
// plus extraW and extraH logical units of decoration, is at most
// maxDeviceSide device pixels on a side at scale s.
func fitScale(w, h, extraW, extraH int, s float64) (int, int) {
	lim := int(float64(maxDeviceSide) / max(s, 1e-3))
	return max(1, min(w, lim-extraW)), max(1, min(h, lim-extraH))
}

// shmSize returns the byte size of a w by h ARGB buffer, or an error when
// it is empty or does not fit in the int32 that wl_shm takes. It counts
// in int64, so neither 386's int nor the int32 can wrap (#330).
func shmSize(w, h int) (int, error) {
	if w <= 0 || h <= 0 || int64(w) > math.MaxInt32 || int64(h) > math.MaxInt32/4 ||
		int64(w) > math.MaxInt32/(4*int64(h)) {
		return 0, fmt.Errorf("window: a %dx%d framebuffer is too big for shared memory", w, h)
	}
	return w * 4 * h, nil
}

func scaled(v int, s float64) int { return int(float64(v)*s + 0.5) }

// logicalSize returns the logical size for px device pixels at scale s:
// the nearest, made one bigger where its framebuffer (scaled) would fall
// short of px, so the framebuffer always covers the whole area and no
// strip along the right or bottom edge goes unpainted.
func logicalSize(px int, s float64) int {
	n := max(1, int(math.Round(float64(px)/s)))
	if scaled(n, s) < px {
		n++
	}
	return n
}

// Focused reports whether the window has keyboard focus.
func (w *Window) Focused() bool { return w.focused }

// Title returns the window title.
func (w *Window) Title() string { return w.title }

// SetTitle changes the window title.
func (w *Window) SetTitle(t string) {
	if w.closed || t == w.title {
		return
	}
	w.title = t
	w.be.setTitle(t)
}

// SetCursor changes the pointer image while it is over the window: a
// standard Cursor, or one made with App.NewCursor (a cursor released
// with App.ReleaseCursor shows as CursorDefault).
func (w *Window) SetCursor(c Cursor) {
	if !w.closed {
		w.cursor = c
		w.be.setCursor(c)
	}
}

// Framebuffer returns the surface to draw the next frame into, sized in
// device pixels (FramebufferSize). Its contents are an earlier frame, so
// redraw everything you need. It stays valid until Present. A surface
// still held when the window closes, or when a resize replaces its
// memory, is emptied to 0x0 first, so drawing into it does nothing.
//
// In a window with a Renderer it is for a frame that the CPU draws all the
// same, and the window changes to the CPU renderer for that. To have the
// Renderer draw, call BeginFrame first and Framebuffer only when that
// returns nil, as a widget.Root does. A frame is one or the other: what was
// drawn on BeginFrame's canvas isn't in the framebuffer.
func (w *Window) Framebuffer() *gfx.Surface {
	if w.closed {
		return gfx.NewSurface(0, 0)
	}
	needed := w.needsFrame
	w.needsFrame = false
	fb, err := w.be.framebuffer()
	// It can take in a resize while it waits, also in an earlier call for
	// the same frame.
	w.needsLate = w.needsLate || w.needsFrame
	w.needsFrame = needed || w.needsLate
	w.drawnW, w.drawnH = w.FramebufferSize()
	if err != nil {
		w.app.fail(err)
		return gfx.NewSurface(0, 0)
	}
	return fb
}

// emptySurface makes s a 0x0 surface before the memory it aliases is
// freed, so that a caller still holding it draws nothing instead of
// writing to unmapped memory (#158). ResetState shrinks the clip to the
// new empty bounds and drops saved states that held the old clip.
func emptySurface(s *gfx.Surface) {
	if s == nil {
		return
	}
	s.Pix, s.Stride, s.W, s.H = nil, 0, 0, 0
	s.ResetState()
}

// Present shows the framebuffer. The window becomes ready for another
// frame when the compositor asks for one, which wakes Poll. The surface
// from Framebuffer is not valid after this call; ask for it again.
//
// It returns the backend's error if the frame could not be handed to the
// desktop; the same error is then reported by App.Err (which keeps the
// first error) and the app stops running. On a closed window it does nothing and returns nil.
func (w *Window) Present() error {
	if w.closed {
		return nil
	}
	w.framePresented()
	if err := w.be.present(nil); err != nil {
		w.app.fail(err)
		return err
	}
	return nil
}

// PresentDamage is Present for a frame in which only the rectangles rs
// (logical units, content coordinates) changed since the frame before.
// The compositor then copies only those parts. The framebuffer must
// still be complete: see FramebufferAge for what an older buffer needs
// redrawn.
//
// Errors and the closed window are as for Present.
func (w *Window) PresentDamage(rs ...gfx.Rect) error {
	if w.closed {
		return nil
	}
	if rs == nil {
		rs = []gfx.Rect{} // nothing changed, which nil would not say
	}
	w.framePresented()
	if err := w.be.present(rs); err != nil {
		w.app.fail(err)
		return err
	}
	return nil
}

// FramebufferAge says what the framebuffer holds, after Framebuffer: 1
// is the frame presented last, 2 the one before it, and so on; 0 means
// its contents are undefined (a new buffer, or after a resize). An app
// that tracks what changed in each frame redraws only the changes of
// the last age frames, as with EGL's buffer age.
func (w *Window) FramebufferAge() int {
	if w.closed {
		return 0
	}
	return w.be.framebufferAge()
}

// PreviousFrame returns the pixels of the frame presented last, when the
// platform keeps them and the framebuffer size has not changed since;
// nil otherwise. It may be the framebuffer itself (FramebufferAge 1).
// Copying from it instead of redrawing is how a scrolled view moves its
// pixels. Read it only, and only until the next Present.
func (w *Window) PreviousFrame() *gfx.Surface {
	if w.closed {
		return nil
	}
	return w.be.previousFrame()
}

// SetClipboard puts text on the clipboard (App.SetClipboard).
func (w *Window) SetClipboard(text string) { w.app.SetClipboard(text) }

// Clipboard returns the clipboard's text (App.Clipboard).
func (w *Window) Clipboard() (string, bool) { return w.app.Clipboard() }

// SetPrimarySelection sets the primary selection (App.SetPrimarySelection).
func (w *Window) SetPrimarySelection(text string) { w.app.SetPrimarySelection(text) }

// PrimarySelection returns the primary selection (App.PrimarySelection).
func (w *Window) PrimarySelection() (string, bool) { return w.app.PrimarySelection() }

// AcceptDrop tells the source of a drag over the window which offered
// type the window would take ("" for none, and so is a type that the drag
// doesn't offer: see DropEvent.Mimes). Call it while handling
// DropEnter or DropMove; it may change as the pointer moves.
//
// The window takes a copy: the source keeps what was dragged, also when
// the user asks for a move, such as with Shift held. A source that only
// offers a move is refused on Wayland; on Windows it is told of a move,
// unless it drags files. See AcceptDropMove for an app that takes the
// thing itself.
func (w *Window) AcceptDrop(mime string) {
	if !w.closed {
		w.be.acceptDrop(mime, false)
	}
}

// AcceptDropMove is AcceptDrop for an app that also lets the user move
// what is dragged into it. When DropEvent.Action of the DropDrop is
// DragMove, the source may delete its own copy, so the app must keep the
// data; of a text/uri-list it must move the files themselves, not only
// read their paths. The source is told of a move once the app has handled
// the DropDrop, that is at the next Poll, so the files are still there
// until then; DropEvent.MoveFailed says that the move failed, and the
// source keeps them. The user chooses between a copy and a move in
// the way of the desktop, usually with Shift or Ctrl.
//
// Only Wayland and X11 know such moves so far. On Windows and macOS it is
// the same as AcceptDrop.
//
// Experimental: Windows and macOS have no moves yet, and package widget can't
// take one from another program.
func (w *Window) AcceptDropMove(mime string) {
	if !w.closed {
		w.be.acceptDrop(mime, true)
	}
}

// StartDrag starts dragging data (by mime type) out of the window. Call
// it while a pointer button that went down in the window is held, such as
// from a PointerEvent after a press. It reports whether a drag started;
// a DragEndEvent follows. On Windows, macOS and X11 a button that went up
// while the app was busy, so that its ButtonEvent is still to come, counts
// as held: the drag is dropped where it went up.
//
// On Windows, an image/ type in a drag without a text/uri-list is also
// written to a temporary file and offered as that file, for copying only.
// The file is deleted when the drag is cancelled or a window of this App
// takes it (they are offered the image alone), else when the App closes.
func (w *Window) StartDrag(data map[string][]byte) bool {
	return !w.closed && w.be.startDrag(data)
}

// EnableTextInput turns on input method support for the window while it
// has keyboard focus and describes the focused field; call it again
// when the caret or text changes. IMEEvents follow.
//
// With spec.Password set, macOS, Windows and X11 keep the input method
// out (keys are typed with the keyboard layout and never reach it);
// Wayland marks the field sensitive and leaves it to the compositor. On
// X11 the input method is IBus or Fcitx5, reached over D-Bus the first
// time a field is enabled; until then, and with neither running, keys
// take the keyboard layout, dead keys and Compose.
func (w *Window) EnableTextInput(spec TextInputSpec) {
	if !w.closed {
		w.be.textInput(&spec)
	}
}

// DisableTextInput turns input method support off.
func (w *Window) DisableTextInput() {
	if !w.closed {
		w.be.textInput(nil)
	}
}

// FramePending reports whether a presented frame is still waiting for the
// window system to ask for the next one. Drawing again before then only
// replaces a frame nobody has seen yet; apps that redraw on demand can
// skip work while it is true, and Poll wakes when it becomes false.
//
// It is true while the window is hidden (Hide), so such apps draw
// nothing until it is shown again.
func (w *Window) FramePending() bool {
	return !w.closed && (w.hidden || w.be.pending())
}

// NeedsFrame reports whether the window itself needs a new frame drawn and
// presented: it is new, was resized or shown again, the system lost its
// contents, or its title bar changed (such as the close button under the
// pointer, where this package draws it). It stays true until Present or
// PresentDamage, also when Poll returned events as well.
//
// An app that draws on demand draws when its content changed or NeedsFrame
// is true. That the frame before has been shown is no reason to draw, so
// NeedsFrame says nothing of it; see FramePending. It is false while the
// window is hidden.
func (w *Window) NeedsFrame() bool { return !w.closed && !w.hidden && w.needsFrame }

// framePresented clears needsFrame, unless the window needs another one:
// what it needed it for came after the frame was begun.
func (w *Window) framePresented() {
	fw, fh := w.FramebufferSize()
	resized := w.needsFrame && w.drawnW > 0 && (fw != w.drawnW || fh != w.drawnH)
	w.needsFrame, w.needsLate = w.needsLate || resized, false
	w.drawnW, w.drawnH = 0, 0
}

// wantFrame makes Poll return for a frame that the window needs.
func (w *Window) wantFrame() { w.frameReady, w.needsFrame = true, true }

// Close closes the window. Running becomes false when the last one closes.
func (w *Window) Close() {
	if w.closed {
		return
	}
	w.closeOwned()            // topmost first, before the popups
	for len(w.children) > 0 { // topmost first
		w.children[len(w.children)-1].Close()
	}
	w.app.finishDrops(w)
	w.app.endClipReads(func(r *clipRead) bool { return r.win == w })
	w.closed = true
	w.leaveOwner()
	w.popupGone()
	if p := w.parent; p != nil {
		for i, c := range p.children {
			if c == w {
				p.children = append(p.children[:i:i], p.children[i+1:]...)
				break
			}
		}
	}
	if w.app.desk != nil {
		w.app.desk.windowClosed(w)
	}
	w.be.close()
	ws := w.app.windows
	for i, x := range ws {
		if x == w {
			w.app.windows = append(ws[:i:i], ws[i+1:]...)
			break
		}
	}
}

// State returns how the window manager is showing the window.
func (w *Window) State() WindowState { return w.state }

// SetMaximized asks the window manager to maximize or restore the
// window. It may refuse; a StateEvent reports what happened.
func (w *Window) SetMaximized(on bool) {
	if !w.closed && w.parent == nil && w.layer == nil {
		w.be.setMaximized(on)
	}
}

// SetFullscreen asks for the window to fill its screen without
// decorations, or to leave fullscreen. A StateEvent reports the result.
func (w *Window) SetFullscreen(on bool) {
	if !w.closed && w.parent == nil && w.layer == nil {
		w.be.setFullscreen(on)
	}
}

// Minimize asks for the window to be hidden to the dock or task bar.
func (w *Window) Minimize() {
	if !w.closed && w.parent == nil && w.layer == nil {
		w.be.minimize()
	}
}

// setState records a state the backend saw and reports a change.
func (w *Window) setState(s WindowState) {
	if s != w.state {
		w.state = s
		w.app.push(StateEvent{w, s})
	}
}

// Native returns the platform's own handle for the window, for packages
// that talk to the platform about it (package a11y on macOS): the
// window's content NSView on macOS, its HWND on Windows, its window id
// (XID) on X11, 0 on Wayland and once the window is closed. The handle belongs to the window; don't release it.
func (w *Window) Native() uintptr {
	if w.closed || w.be == nil {
		return 0
	}
	return w.be.native()
}

// PortalHandle names the window to the XDG desktop portal, as the
// parent window of a portal dialog (radlib's sys/portal takes it as
// parent): "x11:" and the window id in hexadecimal on X11, "wayland:"
// and an xdg-foreign handle on Wayland. For a popup it names the
// top-level window. It is "" on Windows and macOS, once the window is
// closed, for a hidden window on Wayland, and when the compositor can't
// export windows; a portal opens its dialog on its own then.
//
// Call it on the UI goroutine. On Wayland the first call exports the
// window and waits for the compositor's answer; later calls return the
// same handle, which stays valid while the window is open.
func (w *Window) PortalHandle() string {
	if w.closed {
		return "" // a closed popup too, though its top-level is open
	}
	for w.parent != nil {
		w = w.parent
	}
	if w.closed || w.be == nil {
		return ""
	}
	return w.be.exportHandle()
}

// Closed reports whether the window has been closed and destroyed.
func (w *Window) Closed() bool { return w.closed }

func (a *App) fail(err error) {
	if a.err == nil {
		a.err = err
	}
}

// backend is one platform's implementation.
type backend interface {
	newWindow(w *Window, o Options) (windowBackend, error)
	// newPopup opens popup w over parent; ErrNoPopups where unsupported.
	newPopup(w, parent *Window, o PopupOptions) (windowBackend, error)
	setClipboard(primary bool, text string)
	clipboard(primary bool) (string, bool)
	// monitorList lists the monitors, in the platform's order.
	monitorList() []Monitor
	// wait dispatches platform events, waiting up to timeout (negative:
	// indefinitely) when nothing is pending.
	wait(timeout time.Duration) error
	// wake ends a wait early; it is called from any goroutine.
	wake()
	close()
}

type windowBackend interface {
	framebuffer() (*gfx.Surface, error)
	framebufferAge() int
	previousFrame() *gfx.Surface
	present(damage []gfx.Rect) error // nil: everything changed
	setTitle(string)
	setCursor(Cursor)
	setMaximized(bool)
	setFullscreen(bool)
	minimize()
	// hide and show take a top-level window off the screen and put it
	// back (showhide.go); activate raises it and asks for the focus,
	// and setKeepAbove keeps it above others; both report whether the
	// platform could make the request.
	hide()
	show()
	activate(token string) bool
	setKeepAbove(on bool) bool
	// requestAttention asks the desktop to draw the user's eye to a
	// shown top-level window (attention.go); it reports whether the
	// platform could make the request.
	requestAttention() bool
	// setShortcutCapture keeps the system's menu bar from taking key
	// presses (SetShortcutCapture); it reports whether one would have.
	setShortcutCapture(on bool) bool
	// setSize asks for a content size (logical, already clamped to the
	// limits); setSizeLimits replaces the limits (0 none); setIcon sets
	// the icon (square images, largest first; none for the default);
	// monitor is the top-level window's monitor.
	setSize(width, height int) error
	setSizeLimits(minW, minH, maxW, maxH int) error
	setIcon(icons []*image.NRGBA) error
	monitor() (Monitor, bool)
	subpixel() Subpixel // Window.Subpixel
	reposition(o PopupOptions) bool
	pending() bool
	acceptDrop(mime string, move bool)
	textInput(spec *TextInputSpec) // nil disables
	startDrag(data map[string][]byte) bool
	// exportHandle identifies the window to other programs, such as the
	// desktop portal, as "wayland:HANDLE"; "" when it can't.
	exportHandle() string
	// native is the platform's handle for the window, or 0.
	native() uintptr
	close()
}
