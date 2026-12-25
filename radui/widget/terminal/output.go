package terminal

import (
	"bytes"
	"io"
	"strings"

	"git.radon.win/radon/radgo/radlib/text/vt"
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/internal/treehook"
	"git.radon.win/radon/radgo/radui/window"
)

// Output is a read-only view of ANSI-coloured output, such as a build
// log or the output of a command run without a pseudo-terminal. Line
// feeds also return the carriage (as a terminal's ONLCR setting does),
// so such output lines up. It follows new output while scrolled to the
// end; scrolling up stops following until the user scrolls back to the
// end.
//
// Feed it with Write on the UI goroutine, or with a Writer from any
// goroutine (cmd.Stdout, cmd.Stderr). Queries in the output are not
// answered: nothing reads the answers.
//
// Keys: Primary+C copies the selection, Primary+A selects everything,
// Page Up, Page Down, the arrows, Home and End scroll. A widget.FindBar
// over an Output searches the history and the screen.
//
// Make one with NewOutput; the zero Output is not usable.
type Output struct {
	widget.Base
	// OnFollow is called when following starts or stops.
	OnFollow func(following bool)

	c *core
	q *inbox
}

// NewOutput returns an empty Output. opt may be nil.
func NewOutput(opt *Options) *Output {
	o := &Output{}
	o.c = newCore(o, &o.Base, opt, nil)
	o.c.onFollow = func(on bool) {
		if o.OnFollow != nil {
			o.OnFollow(on)
		}
	}
	o.q = newInbox(o.c, maxPending(opt), onlcr)
	treehook.OnPark(o, func() {
		if r := o.c.parked(); r != nil {
			o.q.attached(r)
		}
	})
	o.SetLabel("Output")
	return o
}

// onlcr converts each line feed to a carriage return and line feed.
func onlcr(p []byte) []byte {
	if bytes.IndexByte(p, '\n') < 0 {
		return p
	}
	return bytes.ReplaceAll(p, []byte{'\n'}, []byte{'\r', '\n'})
}

// Write feeds p to the screen: at once when it is short, otherwise
// over the next frames within the same per-frame budget as writers, and
// always after output from writers the screen has taken but not yet
// shown, so it keeps its place. It is for the UI goroutine; from another goroutine use
// Writer. It never fails.
func (o *Output) Write(p []byte) (int, error) {
	if len(o.c.queue) > 0 || len(p) > feedPiece || o.c.scr.Waiting() {
		o.c.enqueue(onlcr(bytes.Clone(p)), nil)
	} else {
		o.c.write(onlcr(p))
	}
	return len(p), nil
}

// WriteString is Write for a string.
func (o *Output) WriteString(s string) (int, error) {
	return o.Write([]byte(s))
}

// Writer returns a writer for any goroutine but the UI goroutine, such
// as a command's Stdout and Stderr. Writes are copied and shown over
// the next frames. Together the Output's writers queue at most
// Options.MaxPending bytes (DefaultMaxPending); past that, Write blocks
// until the view has taken some, so a fast producer cannot grow memory
// without bound. Never write to it on the UI goroutine: it would wait on
// itself. Close ends the writer; Write then returns ErrClosed, and a
// Write blocked on the queue returns at once. Output from writers is
// taken only while the Output is in a window: while it is not (removed
// from the tree, or its window closed), writes block once the queue is
// full, until it is shown again or the writer is closed. In a background
// or auto-hidden tab of a dock.Dock it is still in the window, and takes
// output.
func (o *Output) Writer() io.WriteCloser { return &outWriter{o: o} }

// outWriter is a writer of an Output.
type outWriter struct {
	o      *Output
	closed bool // under o.q.mu
}

func (w *outWriter) Write(p []byte) (int, error) {
	n, ok := w.o.q.put(p, func() bool { return w.closed })
	if !ok {
		return n, ErrClosed
	}
	return n, nil
}

func (w *outWriter) Close() error {
	w.o.q.mu.Lock()
	w.closed = true
	w.o.q.mu.Unlock()
	w.o.q.broadcast()
	return nil
}

// Attached starts showing output that writers queued before the
// Output was in a window.
func (o *Output) Attached() {
	o.c.attached()
	o.q.attached(o.Root())
}

// ThemeChanged follows the theme's colours and fonts.
func (o *Output) ThemeChanged() { o.c.metrics() }

// Clear empties the screen and the history. It gives up a large picture
// that is being decoded, and does not wait for it. Of a lot of output at
// once, which is shown over several frames, it first lets through what the
// screen has taken; what is still queued from writers is shown after it.
func (o *Output) Clear() {
	o.c.clearSel()
	if o.c.scr.Waiting() {
		o.c.scr.CancelWait()
		o.c.feed()
	}
	o.Write([]byte("\x1b[0m\x1b[H\x1b[2J\x1b[3J"))
	o.c.setFollow(true)
}

// Following reports whether the Output follows new output.
func (o *Output) Following() bool { return o.c.follow }

// SetFollowing starts following, which scrolls to the end, or stops.
func (o *Output) SetFollowing(on bool) {
	o.c.setFollow(on)
	o.c.syncBar()
	o.c.refresh()
}

// Text returns all the text, history first, as plain text: soft-wrapped
// rows joined, trailing blanks and empty last lines dropped.
func (o *Output) Text() string { return string(o.c.textMap().text) }

// SelectedText returns the selected text, or "".
func (o *Output) SelectedText() string { return o.c.selectedText() }

// SelectAll selects all the text.
func (o *Output) SelectAll() { o.c.selectAll() }

// Copy puts the selected text on the clipboard. It does nothing when
// nothing is selected.
func (o *Output) Copy() { o.c.copy() }

// Measure takes the space it is given, at least a few cells.
func (o *Output) Measure(c widget.Constraints) widget.Size { return o.c.measure(c) }

// Arrange fits the grid to the Output's size.
func (o *Output) Arrange() { o.c.arrange() }

// Paint draws the text.
func (o *Output) Paint(p *widget.Painter) {
	o.c.paint(p)
	if o.Focused() {
		p.FocusRing(o.Bounds().Inset(p.Theme.FocusWidth), 0)
	}
}

// Cursor is an I-beam over text, a hand over a link with Primary held.
func (o *Output) Cursor() window.Cursor { return o.c.cursor() }

// Event handles the mouse and the keys named in the type's doc.
func (o *Output) Event(e widget.Event) bool {
	switch e := e.(type) {
	case *widget.PointerEvent:
		if o.c.pointer(e) {
			return true
		}
		if e.Kind == widget.PointerScroll {
			return o.c.wheel(e)
		}
	case *widget.KeyEvent:
		if !e.Pressed {
			if e.Key == window.KeyLeftCtrl || e.Key == window.KeyRightCtrl || e.Key == window.KeyLeftSuper || e.Key == window.KeyRightSuper {
				o.c.hoverFromRoot()
			}
			return false
		}
		return o.key(e)
	}
	return false
}

// key handles a key press.
func (o *Output) key(e *widget.KeyEvent) bool {
	c := o.c
	o.c.hoverFromRoot()
	page := max(1, c.rows-1)
	switch {
	case e.Shortcut(window.ModPrimary, window.KeyC):
		o.Copy()
	case e.Shortcut(window.ModPrimary, window.KeyA):
		o.SelectAll()
	case e.Shortcut(0, window.KeyPageUp), e.Shortcut(window.ModShift, window.KeyPageUp):
		c.scrollLines(-page)
	case e.Shortcut(0, window.KeyPageDown), e.Shortcut(window.ModShift, window.KeyPageDown):
		c.scrollLines(page)
	case e.Shortcut(0, window.KeyUp):
		c.scrollLines(-1)
	case e.Shortcut(0, window.KeyDown):
		c.scrollLines(1)
	case e.Shortcut(0, window.KeyHome), e.Shortcut(window.ModPrimary, window.KeyHome):
		c.setFollow(false)
		c.top, c.frac = vt.Pos{Line: c.scr.FirstLine()}, 0
		c.syncBar()
		c.refresh()
	case e.Shortcut(0, window.KeyEnd), e.Shortcut(window.ModPrimary, window.KeyEnd):
		o.SetFollowing(true)
	case e.Shortcut(0, window.KeyEscape) && !c.sel.empty():
		c.clearSel()
	default:
		return false
	}
	return true
}

// Access describes the Output as a read-only terminal: its visible
// rows, one line per row. It has no cursor, so screen readers read it when
// asked, not as it grows.
func (o *Output) Access(ac *widget.AccessContext) { o.c.access(ac, false) }

// AccessRequest carries out an assistive technology request
// (widget.AccessActor): it scrolls through the scrollback.
func (o *Output) AccessRequest(key int, r a11y.Request) bool {
	return o.c.accessRequest(key, r)
}

// accessRows is the text of the visible rows, one line per row, with
// trailing blanks dropped; trim also drops empty rows at the end.
func (c *core) accessRows(trim bool) string {
	var b strings.Builder
	first := c.firstShown()
	var row []byte
	for i := range c.rows {
		if i > 0 {
			b.WriteByte('\n')
		}
		row = c.rowText(row[:0], c.scr.AbsLine(first+int64(i)), false)
		b.Write(row)
	}
	if !trim {
		return b.String()
	}
	return strings.TrimRight(b.String(), "\n")
}
