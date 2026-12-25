package terminal

import (
	"errors"
	"io"
	"math"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/sys/pty"
	"git.radon.win/radon/radgo/radlib/text/vt"
	"git.radon.win/radon/radgo/radlib/text/vt/keys"
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/internal/clipwait"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/internal/treehook"
	"git.radon.win/radon/radgo/radui/window"
)

// maxTitle bounds the title passed to OnTitle, in bytes.
const maxTitle = 256

// exitGrace is how long output may still be read after a started
// program exits.
const exitGrace = 300 * time.Millisecond

// maxInput bounds the input (keys, pastes, replies) waiting to be
// written to the program; past it more is dropped.
const maxInput = 4 << 20

// isMac picks the macOS shortcuts (Command+C and Command+V).
var isMac = runtime.GOOS == "darwin"

// View is an interactive terminal: it draws a program's screen, sends
// it the keys, text, pastes and mouse input it receives, and answers its
// queries. Connect it to a program with Start (a new pseudo-terminal)
// or Attach (any stream).
//
// Every key goes to the program except these: Ctrl+Shift+C and
// Ctrl+Shift+V copy and paste (Command+C and Command+V on macOS),
// Shift+Page Up and Shift+Page Down scroll the history, Primary+Shift+F
// is left for a widget.FindBar around the View, and on macOS other
// Command shortcuts are left to the app. While the program takes the
// mouse, Shift+drag still selects. The middle button pastes the primary
// selection where there is one. On macOS, Option types characters (as
// Terminal.app's default does); there is no "Option as Alt" setting.
//
// Keys are encoded through package vt/keys from the logical key: a
// layout whose letters are not Latin may send nothing for Ctrl+letter
// on macOS and Windows. Kitty's "report alternate keys" is not sent.
//
// The cursor has the shape the program asks for (DECSCUSR), and blinks
// when it asks for that and the View has the focus.
//
// A program may also give the pointer a shape over the View (OSC 22), by
// its CSS name (window.CursorByName); an empty or unknown name means the
// View's own shape. The View's own shape also stays on the scroll bar,
// on a link with Primary held, while the mouse selects and once the
// program has ended.
//
// Copied text includes concealed text (SGR 8) that is not drawn, as in
// other terminals.
//
// Make one with NewView; the zero View is not usable. The callbacks run
// on the UI goroutine. Call Close when the View is removed for good: a
// View out of a window takes no output, so its program would block. In a
// background or auto-hidden tab of a dock.Dock it is still in the window:
// the program's output is taken and its queries are answered.
type View struct {
	widget.Base
	// OnTitle is called when the program sets the window title (at
	// most 256 bytes are passed).
	OnTitle func(title string)
	// OnBell is called when the program rings the bell, at most once a
	// frame.
	OnBell func()
	// OnNotify is called when the program asks for a desktop
	// notification (OSC 9, 99, 777). Its text is untrusted, and a
	// program can ask many times a second: rate-limit what is shown.
	OnNotify func(n vt.Notification)
	// OnResize is called after the grid changes size. A pty from
	// Start is resized by the View itself.
	OnResize func(cols, rows int)
	// OnPixels is called after the grid's size in device pixels
	// (PixelSize) changes: after OnResize, and on its own when a zoom
	// or a move to another monitor changes the cells but not the
	// columns and rows. A caller of Attach that passes sizes on, as an
	// SSH window-change request does, needs only OnPixels: it reads the
	// columns and rows with Size.
	//
	// Experimental: new in 0.3.
	OnPixels func(width, height int)
	// OnExit is called once the stream has ended: the program closed
	// it or exited (EOF, or EIO from a pty), or Close was called. err is
	// the error that ended it, nil for a normal end; after Start it is
	// the error from the command's Wait (an *exec.ExitError for a
	// non-zero exit). The View has closed the stream by then. After
	// Start, the program's exit ends the stream within a moment even
	// when a process it left running keeps the terminal open.
	OnExit func(err error)
	// OnClipboard is called when the program asks to set the clipboard
	// or the primary selection (OSC 52). Return true to allow it. Nil
	// refuses. It must decide at once (it runs while output is parsed),
	// so it cannot ask the user and wait; to ask, return false and offer
	// the text another way. A program can never read the clipboard.
	OnClipboard func(text string) bool

	c *core
	q *inbox

	rw     io.ReadWriteCloser
	ptyF   *os.File
	cmd    *exec.Cmd
	waited chan error // the command's Wait result, after Start
	out    *sender
	ended  bool // the reader is done (under q.mu)
	exitd  bool // OnExit has run

	title    string
	pointed  string  // the last OSC 22 pointer shape seen
	dropText bool    // drop the next TextEvent: its key was encoded
	mouseBtn int     // the button held for mouse reports, -1 none
	wheelAcc float64 // touchpad scrolling not yet a whole line
	clipData string  // the last OSC 52 text decided in this write
	clipOK   bool    // and the decision
	// altGr is what a Ctrl+Alt text key sends on Windows unless a
	// TextEvent follows before its release: Windows reports AltGr as
	// Ctrl+Alt, and then the character is what the user typed.
	altGr []byte
	// exitAt is set (UnixNano) once a started program has exited.
	exitAt  atomic.Int64
	blocked time.Duration // reader time spent waiting on the screen after exitAt
	closed  bool          // the stream is closed (UI goroutine)
	// kitty is a printable key press held under kitty's "all keys as
	// escapes" until its TextEvent says what the layout typed.
	kitty    *keys.Key
	kittyFlg uint8
	kittyLay bool // its code came from a KeyLayout
	// kpKey is a keypad digit or decimal key whose press may still get a
	// TextEvent, and kpCode the kitty codes the keypad keys were pressed
	// as, for their releases. presses counts key presses.
	kpKey    window.Key
	kpMods   window.Mods // held at that press
	kpCode   map[window.Key]rune
	presses  uint64
	lastCell [2]int // the last cell a motion report was sent for
	sz       ptySizer
}

// NewView returns a View with no program. opt may be nil.
func NewView(opt *Options) *View {
	v := &View{mouseBtn: -1}
	v.c = newCore(v, &v.Base, opt, &vt.Options{
		OnReply: func(b []byte) { v.Send(b) },
		PointerShapeKnown: func(name string) bool {
			_, ok := window.CursorByName(name)
			return ok
		},
	})
	v.c.sendsKeys, v.c.showCursor = true, true
	v.q = newInbox(v.c, maxPending(opt), nil)
	v.c.onResize = v.resized
	v.c.hold = v.holdSize
	v.c.onWrote = v.sizeAnswered
	v.c.onPixels = v.pixelsChanged
	v.c.afterWrite = v.afterWrite
	v.c.scr.SetClipboardHandler(v.clipboard)
	treehook.OnPark(v, func() {
		if r := v.c.parked(); r != nil {
			v.q.attached(r)
		}
	})
	v.SetLabel("Terminal")
	return v
}

// Screen returns the screen model, for what the View does not wrap
// (prompt marks, user variables, the working directory). Use it on the
// UI goroutine only, and do not call its Write, Resize or ClearDirty:
// the View repaints the rows that Dirty reports.
func (v *View) Screen() *vt.Screen { return v.c.scr }

// Size returns the grid's columns and rows.
func (v *View) Size() (cols, rows int) { return v.c.cols, v.c.rows }

// PixelSize returns the grid's size in device pixels, the Root's UI
// scale included: the pixel sizes a pty from Start is given. It is 0, 0
// before the first layout.
//
// Experimental: new in 0.3.
func (v *View) PixelSize() (width, height int) {
	if v.c.cw <= 0 {
		return 0, 0
	}
	s := v.winsize()
	return int(s.Xpixel), int(s.Ypixel)
}

// Start runs cmd on a new pseudo-terminal (package sys/pty) of the
// View's size and connects it; the View keeps the pty's size in step
// with its own. If cmd.Env is nil it is the process's environment;
// TERM=xterm-256color and COLORTERM=truecolor are set either way.
// Errors from sys/pty are returned as they are (pty.ErrUnsupported
// where there is no pty). Start, like Attach, connects one stream per
// View.
func (v *View) Start(cmd *exec.Cmd) error {
	if v.rw != nil {
		return errors.New("terminal: View already connected")
	}
	env := cmd.Env
	if env == nil {
		env = os.Environ()
	}
	cmd.Env = append(env[:len(env):len(env)], "TERM=xterm-256color", "COLORTERM=truecolor")
	f, err := pty.Start(cmd, &pty.Options{Size: v.winsize()})
	if err != nil {
		return err
	}
	v.ptyF, v.cmd = f, cmd
	v.sz.given = v.winsize()
	v.c.scr.SetRepaintsOnResize(conPTY)
	v.connect(f)
	return nil
}

// Attach connects any stream: the View reads rw on a goroutine of its
// own and writes input and replies to it from another. The caller sends
// size changes (OnResize, or OnPixels for the pixel sizes too) itself. Attach panics if the View is already
// connected.
func (v *View) Attach(rw io.ReadWriteCloser) {
	if v.rw != nil {
		panic("terminal: View already connected")
	}
	v.connect(rw)
}

func (v *View) connect(rw io.ReadWriteCloser) {
	v.rw = rw
	v.out = newSender(rw)
	if v.cmd != nil {
		// The program's exit ends the stream even when a process it
		// left behind keeps the terminal open: what is left to read
		// gets a moment, then the reader stops.
		v.waited = make(chan error, 1)
		go func() {
			err := v.cmd.Wait()
			v.exitAt.Store(time.Now().UnixNano())
			v.waited <- err
			if runtime.GOOS != "windows" {
				if f, ok := rw.(*os.File); ok {
					f.SetReadDeadline(time.Now().Add(exitGrace))
				}
			}
		}()
	}
	go v.read()
}

// graceDeadline gives reads exitGrace more once the started program has
// exited, counted from now, so time spent waiting for the screen to take
// output does not count. Windows needs none: ConPTY ends the stream when
// the program exits.
func (v *View) graceDeadline() {
	at := v.exitAt.Load()
	if runtime.GOOS == "windows" || at == 0 {
		return
	}
	if f, ok := v.rw.(*os.File); ok {
		f.SetReadDeadline(time.Unix(0, at).Add(exitGrace + v.blocked))
	}
}

// read copies the program's output to the screen until the stream
// ends, then reports the end once that output is on the screen.
func (v *View) read() {
	buf := make([]byte, 64<<10)
	var err error
	for {
		var n int
		v.graceDeadline()
		n, err = v.rw.Read(buf)
		if n > 0 {
			t0 := time.Now()
			_, ok := v.q.put(buf[:n], func() bool { return v.ended })
			if v.exitAt.Load() != 0 {
				v.blocked += time.Since(t0)
			}
			if !ok {
				break
			}
		}
		if err != nil {
			break
		}
	}
	if errors.Is(err, io.EOF) || errors.Is(err, syscall.EIO) || errors.Is(err, os.ErrClosed) ||
		errors.Is(err, os.ErrDeadlineExceeded) {
		err = nil
	}
	if v.waited != nil {
		if werr := <-v.waited; werr != nil {
			err = werr
		}
	}
	v.q.finish(func() { v.exited(err) })
}

// exited runs OnExit once. UI goroutine.
func (v *View) exited(err error) {
	if v.exitd {
		return
	}
	v.exitd = true
	v.cursorChanged() // the program's pointer shape and mouse end with it
	v.out.close()
	if !v.closed {
		v.closed = true
		v.rw.Close() // the reader is done; free the pty
	}
	if v.OnExit != nil {
		v.OnExit(err)
	}
}

// Close closes the stream, and for Start kills the program; OnExit
// follows once the reader has stopped. It returns the error from closing
// the stream.
func (v *View) Close() error {
	if v.rw == nil || v.closed {
		return nil
	}
	v.closed = true
	v.q.mu.Lock()
	v.ended = true
	v.q.mu.Unlock()
	v.q.broadcast()
	v.out.close()
	err := v.rw.Close()
	if v.cmd != nil && v.cmd.Process != nil {
		v.cmd.Process.Kill()
	}
	return err
}

// Send writes raw bytes to the program. It never blocks: a goroutine
// writes them, and past 4 MiB waiting, more is dropped. Nothing is sent
// before Start or Attach.
func (v *View) Send(p []byte) {
	if v.out != nil && len(p) > 0 {
		v.out.send(p)
	}
}

// Paste sends s as a paste: line breaks become carriage returns,
// control characters other than tab are removed (so a paste cannot
// carry escape sequences or end bracketed paste early), and when the
// program asked for bracketed paste it is wrapped in ESC [200~ and
// ESC [201~.
func (v *View) Paste(s string) {
	if s == "" {
		return
	}
	s = strings.ReplaceAll(s, "\r\n", "\r")
	s = strings.ReplaceAll(s, "\n", "\r")
	s = pasteSafe(s)
	if v.c.scr.Modes().BracketedPaste {
		s = "\x1b[200~" + s + "\x1b[201~"
	}
	v.input()
	v.Send([]byte(s))
}

// pasteSafe removes the control characters other than tab and carriage
// return (C0, DEL and C1), as xterm does by default, so pasted text
// cannot carry keys or escape sequences.
func pasteSafe(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\t' || r == '\r' {
			return r
		}
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) {
			return -1
		}
		return r
	}, s)
}

// SelectedText returns the selected text, or "".
func (v *View) SelectedText() string { return v.c.selectedText() }

// Copy puts the selected text on the clipboard.
func (v *View) Copy() { v.c.copy() }

// px rounds a size in device pixels for a pty.Winsize field.
func px(v float64) uint16 { return uint16(min(math.Round(v), math.MaxUint16)) }

// winsize is the grid's size for the pty, its pixel sizes in device
// pixels (the Root's UI scale included).
func (v *View) winsize() pty.Winsize { return v.winsizeOf(v.c.cols, v.c.rows) }

// winsizeOf is winsize for a grid of cols by rows.
func (v *View) winsizeOf(cols, rows int) pty.Winsize {
	s := v.c.mScale
	if s <= 0 {
		s = 1
	}
	return pty.Winsize{
		Col: uint16(cols), Row: uint16(rows),
		Xpixel: px(float64(cols) * v.c.cw * s), Ypixel: px(float64(rows) * v.c.ch * s),
	}
}

// pixelsChanged tells the program the grid's new size in pixels when
// a zoom changed the cells' device pixels but not the columns and rows.
func (v *View) pixelsChanged() {
	if !v.sz.awaiting { // else the pty has a newer size than the grid
		v.givePtySize()
	}
	v.c.scr.ReportSize()
	if v.OnPixels != nil {
		v.OnPixels(v.PixelSize())
	}
}

func (v *View) resized(cols, rows int) {
	v.givePtySize()
	v.c.scr.ReportSize()
	if v.OnResize != nil {
		v.OnResize(cols, rows)
	}
	if v.OnPixels != nil {
		v.OnPixels(v.PixelSize())
	}
}

// afterWrite passes on what the program asked for.
func (v *View) afterWrite() {
	s := v.c.scr
	v.clipData, v.clipOK = "", false
	if t := s.Title(); t != v.title {
		v.title = t
		t = strings.ToValidUTF8(t, "\uFFFD")
		if len(t) > maxTitle {
			t = t[:maxTitle]
			for !utf8.ValidString(t) {
				t = t[:len(t)-1]
			}
		}
		if v.OnTitle != nil {
			v.OnTitle(t)
		}
	}
	if p := s.PointerShape(); p != v.pointed {
		v.pointed = p
		v.cursorChanged()
	}
	if s.TakeBell() && v.OnBell != nil {
		v.OnBell()
	}
	for _, n := range s.TakeNotifications() {
		if v.OnNotify != nil {
			v.OnNotify(n)
		}
	}
}

// clipboard answers OSC 52: setting through OnClipboard, reading never.
func (v *View) clipboard(req vt.ClipboardRequest) {
	if req.Query || v.OnClipboard == nil {
		return
	}
	text := string(req.Data)
	// One request for both selections (OSC 52 ; cp) asks once.
	if v.clipData == "" || text != v.clipData {
		v.clipData, v.clipOK = text, v.OnClipboard(text)
	}
	if !v.clipOK {
		return
	}
	r := v.c.root()
	if r == nil {
		return
	}
	if req.Primary {
		r.SetPrimarySelection(text)
	} else {
		r.SetClipboard(text)
	}
}

// input is called before input goes to the program: the view follows
// the screen again and the selection is cleared.
func (v *View) input() {
	if !v.c.follow {
		v.c.setFollow(true)
	}
}

// Attached starts showing output that arrived before the View was in a
// window.
func (v *View) Attached() {
	v.c.attached()
	v.sizeAttached()
	v.q.attached(v.Root())
}

// ThemeChanged follows the theme's colours and fonts, and tells a
// program that asked (mode 2031) when it turns dark or light.
func (v *View) ThemeChanged() { v.c.metrics() }

// Measure takes the space it is given, at least a few cells.
func (v *View) Measure(c widget.Constraints) widget.Size { return v.c.measure(c) }

// Arrange fits the grid, and the program's terminal, to the View's size.
func (v *View) Arrange() { v.c.arrange() }

// Paint draws the screen, the cursor and the input method's preedit.
func (v *View) Paint(p *widget.Painter) { v.c.paint(p) }

// cursorChanged has the Root read Cursor again if the pointer is over
// the View, as the answer may differ with the pointer at rest.
func (v *View) cursorChanged() {
	if r := v.Root(); r != nil && v.Hovered() {
		r.CursorChanged()
	}
}

// Cursor is the pointer shape the program asked for (see View). Without
// one it is an I-beam over text, a hand over a link with Primary held,
// and the arrow on the scroll bar and while the program takes the mouse.
func (v *View) Cursor() window.Cursor {
	if !v.exitd {
		if c, ok := v.c.programCursor(); ok {
			return c
		}
	}
	if v.reportsMouse(0) {
		return window.CursorDefault
	}
	return v.c.cursor()
}

// Access describes the View as an editable terminal: its visible rows,
// one line per row, with the caret at the cursor.
func (v *View) Access(ac *widget.AccessContext) { v.c.access(ac, true) }

// AccessRequest carries out an assistive technology request
// (widget.AccessActor): it scrolls through the scrollback.
func (v *View) AccessRequest(key int, r a11y.Request) bool {
	return v.c.accessRequest(key, r)
}

// TextInputSpec puts the input method's window at the cursor.
func (v *View) TextInputSpec() window.TextInputSpec {
	cx, cy := v.c.scr.Cursor()
	r := v.c.cellRect(v.c.scr.LastLine()-int64(v.c.rows)+1+int64(cy), cx)
	wr := v.WindowRect()
	return window.TextInputSpec{CaretX: wr.X + r.X, CaretY: wr.Y + r.Y, CaretW: 1, CaretH: r.H, Multiline: true, Terminal: true}
}

// IME shows the input method's preedit at the cursor and sends what it
// commits.
func (v *View) IME(e window.IMEEvent) {
	if e.Commit != "" {
		v.input()
		v.Send([]byte(e.Commit))
	}
	if e.Preedit != v.c.preedit {
		v.c.preedit = e.Preedit
		v.c.refresh()
	}
}

// Event sends keys, text and the mouse to the program, after the View's
// own shortcuts.
func (v *View) Event(e widget.Event) bool {
	switch e := e.(type) {
	case *widget.KeyEvent:
		if !e.Pressed {
			if isModKey(e.Key) {
				v.c.hoverFromRoot()
			}
			return v.keyRelease(e)
		}
		return v.key(e)
	case *widget.TextEvent:
		if v.dropText {
			v.dropText = false
			return true
		}
		v.altGr = nil // AltGr typed a character: send that
		v.keypadText(e.Text)
		if v.kitty != nil {
			v.flushKitty(e.Text)
			return true
		}
		if e.Text == "" {
			return false
		}
		v.input()
		v.Send([]byte(e.Text))
		return true
	case *widget.FocusEvent:
		if v.c.scr.Modes().FocusReport {
			if e.Focused {
				v.Send([]byte("\x1b[I"))
			} else {
				v.Send([]byte("\x1b[O"))
			}
		}
		v.c.refresh()
		return false
	case *widget.PointerEvent:
		return v.pointer(e)
	}
	return false
}

func isModKey(k window.Key) bool {
	switch k {
	case window.KeyLeftCtrl, window.KeyRightCtrl, window.KeyLeftSuper, window.KeyRightSuper,
		window.KeyLeftShift, window.KeyRightShift, window.KeyLeftAlt, window.KeyRightAlt:
		return true
	}
	return false
}

// flushKitty sends a held kitty key press with the text the layout
// typed (text, "" when no TextEvent came), and its code from that text
// when it is one character. A keypad key keeps its own code, and so does
// one whose KeyLayout gave it.
func (v *View) flushKitty(text string) {
	k := v.kitty
	if k == nil {
		return
	}
	v.kitty = nil
	if text != "" {
		k.Text = text
		if r, n := utf8.DecodeRuneInString(text); n == len(text) && r != utf8.RuneError && !v.kittyLay && keys.KittyKeypadText(k.Code) == "" {
			k.Code = unicode.ToLower(r)
		}
	}
	if b, ok := keys.EncodeKitty(*k, v.kittyFlg); ok {
		v.Send(b)
	}
}

// keypadText notes that the keypad key just pressed types text: it is a
// digit or the decimal key, not a navigation key, and a decimal key that
// types "," is KP_Separator.
func (v *View) keypadText(text string) {
	if v.kpKey == window.KeyUnknown {
		return
	}
	code := keys.KittyKey(evdevOf(v.kpKey), keys.Mods{}).Code
	if v.kpKey == window.KeyKPDecimal && text == "," {
		code = keys.KittyKPSeparator
	}
	v.kpCode[v.kpKey] = code
	v.kpKey = window.KeyUnknown
	if m := v.c.scr.Modes(); v.kitty == nil && m.KeyFlags&vt.KeyAllAsEscapes != 0 {
		v.kitty, v.kittyFlg, v.kittyLay = &keys.Key{Mods: keyMods(v.kpMods)}, m.KeyFlags, false
	}
	if v.kitty != nil {
		v.kitty.Code = code
	}
}

// navKey handles the press of a keypad key that navigates: Num Lock is
// off, or Shift turns it off. Some layouts type a character even so (Shift
// alone in the French ones, always with the option numpad:mac). Its
// TextEvent is then next in the queue, so the key is sent after that.
func (v *View) navKey(e *widget.KeyEvent, m vt.Modes) {
	v.kpCode[e.Key] = keypadNav[e.Key].kitty
	v.input()
	v.c.clearSel()
	v.altGr = encodeNav(e, m)
	r := v.Root()
	if r == nil {
		v.flushAltGr()
		return
	}
	n := v.presses
	r.Post(func() {
		if v.presses == n {
			v.flushAltGr()
		}
	})
}

// flushAltGr sends a held key that typed no character after all: Ctrl+Alt
// or the keypad's navigation.
func (v *View) flushAltGr() {
	if v.altGr != nil {
		b := v.altGr
		v.altGr = nil
		v.Send(b)
	}
}

// key handles a key press.
func (v *View) key(e *widget.KeyEvent) bool {
	v.flushAltGr()
	v.flushKitty("")
	v.dropText = false
	v.presses++
	v.kpKey = window.KeyUnknown
	if isModKey(e.Key) {
		v.c.hoverFromRoot()
	}
	copyMods, pasteMods := window.ModCtrl|window.ModShift, window.ModCtrl|window.ModShift
	if isMac {
		copyMods, pasteMods = window.ModSuper, window.ModSuper
	}
	page := max(1, v.c.rows-1)
	nav := *e // Shift+Page Up on the keypad too, with Num Lock off
	if !e.Mods.Has(window.ModNumLock) {
		nav.Key = e.NavKey()
	}
	switch {
	case e.Shortcut(copyMods, window.KeyC):
		v.Copy()
		return true
	case e.Shortcut(pasteMods, window.KeyV):
		clipwait.PasteText(v, false, v.Paste)
		return true
	case nav.Shortcut(window.ModShift, window.KeyPageUp):
		v.c.scrollLines(-page)
		return true
	case nav.Shortcut(window.ModShift, window.KeyPageDown):
		v.c.scrollLines(page)
		return true
	case e.Shortcut(window.ModPrimary|window.ModShift, window.KeyF):
		return false // the FindBar's
	case isMac && e.Mods.Has(window.ModSuper):
		return false // the app's shortcuts
	}
	m := v.c.scr.Modes()
	if _, ok := keypadNav[e.Key]; ok {
		if v.kpCode == nil {
			v.kpCode = map[window.Key]rune{}
		}
		delete(v.kpCode, e.Key)
		v.kpKey, v.kpMods = e.Key, e.Mods
		// A Mac's keypad has no Num Lock and always types.
		if !isMac && (!e.Mods.Has(window.ModNumLock) || e.Mods.Has(window.ModShift)) {
			v.navKey(e, m)
			return true
		}
	}
	char, macOption := isChar(e), isMac && e.Mods.Has(window.ModAlt)
	mods := keyMods(e.Mods)
	if char {
		mods = charMods(e, macOption)
	} else if isMac {
		mods.Alt = false
	}
	if code := evdevOf(e.Key); m.KeyFlags&vt.KeyAllAsEscapes != 0 && (char || typesText(code)) &&
		!mods.Ctrl && !mods.Alt && !mods.Super {
		// The layout's character comes with the TextEvent: hold the
		// press until then (or until the key's release).
		var k keys.Key
		if char {
			k = charKitty(e, mods)
		} else {
			k = keys.KittyKey(code, mods)
			k.Shifted, k.Base = 0, 0
			if e.Repeat {
				k.Event = keys.Repeat
			}
		}
		v.kitty, v.kittyFlg, v.kittyLay = &k, m.KeyFlags, char
		v.input()
		v.c.clearSel()
		return true
	}
	out, drop := encodeKey(e, m, macOption)
	if out == nil && !drop {
		// Plain typing comes as a TextEvent; anything else sends
		// nothing but is still the program's key.
		return (char || evdevOf(e.Key) != 0) && !isModKey(e.Key)
	}
	v.dropText = drop
	v.input()
	v.c.clearSel()
	if runtime.GOOS == "windows" && !char && drop && e.Mods.Has(window.ModCtrl) && e.Mods.Has(window.ModAlt) {
		v.altGr, v.dropText = out, false
		return true
	}
	v.Send(out)
	return true
}

// keyRelease sends releases when the kitty protocol asked for them.
func (v *View) keyRelease(e *widget.KeyEvent) bool {
	v.flushAltGr()
	v.flushKitty("")
	v.dropText = false // its text would have come before the release
	v.kpKey = window.KeyUnknown
	kp := v.kpCode[e.Key]
	delete(v.kpCode, e.Key)
	m := v.c.scr.Modes()
	if m.KeyFlags&vt.KeyEventTypes == 0 {
		return false
	}
	code := evdevOf(e.Key)
	if code == 0 && !isChar(e) {
		return false
	}
	k := keys.KittyKey(code, keyMods(e.Mods))
	k.Shifted, k.Base = 0, 0 // not known without a KeyLayout
	if isChar(e) {
		k = charKitty(e, keyMods(e.Mods))
	}
	if kp != 0 {
		k.Code = kp
		if kp == keypadNav[e.Key].kitty {
			k.Mods = navMods(e.Mods)
		}
	}
	k.Event = keys.Release
	if b, ok := keys.EncodeKitty(k, m.KeyFlags); ok && len(b) > 0 {
		v.Send(b)
		return true
	}
	return false
}

// sender writes input to the program on a goroutine of its own, so a
// program that does not read cannot block the UI.
type sender struct {
	w      io.Writer
	mu     sync.Mutex
	cond   *sync.Cond
	buf    []byte
	closed bool
}

func newSender(w io.Writer) *sender {
	s := &sender{w: w}
	s.cond = sync.NewCond(&s.mu)
	go s.run()
	return s
}

func (s *sender) send(p []byte) {
	s.mu.Lock()
	if !s.closed && len(s.buf)+len(p) <= maxInput {
		s.buf = append(s.buf, p...)
		s.cond.Signal()
	}
	s.mu.Unlock()
}

func (s *sender) close() {
	s.mu.Lock()
	s.closed = true
	s.buf = nil
	s.cond.Signal()
	s.mu.Unlock()
}

func (s *sender) run() {
	for {
		s.mu.Lock()
		for !s.closed && len(s.buf) == 0 {
			s.cond.Wait()
		}
		if s.closed {
			s.mu.Unlock()
			return
		}
		b := s.buf
		s.buf = nil
		s.mu.Unlock()
		if _, err := s.w.Write(b); err != nil {
			s.close()
			return
		}
	}
}
