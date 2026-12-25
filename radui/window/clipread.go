package window

import (
	"context"
	"errors"
	"slices"
	"time"
)

// ClipboardRequest says what Window.RequestClipboard reads. The zero
// value reads the clipboard's text.
//
// Experimental: new in 0.6.
type ClipboardRequest struct {
	// Types are the MIME types wanted, best first; the first one that
	// the clipboard has is read. Empty means MimeText, which gives the
	// text as UTF-8 whatever form the owner offers it in.
	Types []string
	// Primary reads the primary selection instead of the clipboard. It
	// holds text only.
	Primary bool
	// Stall is how long the clipboard's owner may send nothing before
	// the read fails with ErrClipboardStalled; an owner that keeps
	// sending has all the time it needs. Zero means
	// DefaultClipboardStall, and a negative value no limit, which leaves
	// the end to CancelClipboard. Linux only: see RequestClipboard.
	Stall time.Duration
}

// DefaultClipboardStall is ClipboardRequest.Stall's default.
//
// Experimental: new in 0.6.
const DefaultClipboardStall = 10 * time.Second

// ClipboardEvent is the answer to Window.RequestClipboard.
//
// Experimental: new in 0.6.
type ClipboardEvent struct {
	// Window is the window that asked, ID what RequestClipboard returned
	// and Primary the request's.
	Window  *Window
	ID      int
	Primary bool
	// Type is the one of the request's types that was read, and Data its
	// contents, which can be empty and are the app's to keep.
	Type string
	Data []byte
	// Err is nil when the read worked, ErrNoClipboardData when the
	// clipboard has none of the types, ErrClipboardStalled when its owner
	// stopped sending, ErrClipboardTooLarge when it sent more than 64
	// MiB, or another error. ErrClipboardStalled comes on Linux only. Data
	// is nil then: a part is not reported.
	Err error

	read *clipRead
}

// Target returns the window the event is for (Event).
func (e ClipboardEvent) Target() *Window { return e.Window }

// Errors a ClipboardEvent carries.
//
// Experimental: new in 0.6.
var (
	ErrNoClipboardData   = errors.New("window: the clipboard has nothing of the types asked for")
	ErrClipboardStalled  = errors.New("window: the clipboard's owner stopped sending")
	ErrClipboardTooLarge = errors.New("window: the clipboard's data is over 64 MiB")
)

// clipRead is a read that has not been answered yet. The app's goroutine
// owns it.
type clipRead struct {
	id     int
	win    *Window
	cancel context.CancelFunc
	over   bool // answered or cancelled: an event still queued is dropped
}

// clipJob waits for another program's clipboard data. It runs on a
// goroutine of its own and returns soon after ctx ends.
type clipJob func(ctx context.Context) (typ string, data []byte, err error)

// clipRequester is a backend that can read another program's clipboard
// without stopping the app. startClipboardRead looks at what is known on
// the app's goroutine, without waiting: the answer, or the job that gets
// it. q has its defaults filled in.
type clipRequester interface {
	startClipboardRead(q ClipboardRequest) (typ string, data []byte, err error, job clipJob)
}

// RequestClipboard asks for the clipboard's contents and returns at once.
// The answer comes as a ClipboardEvent with the returned ID, also when
// there is nothing to read; meanwhile the window goes on drawing and
// taking input, whatever the program that owns the clipboard does.
// Clipboard and ClipboardData wait for that program instead, and give up
// after a few seconds in all.
//
// What the user types after asking for a paste can so arrive before the
// data: note where the paste goes when asking for it.
//
// Several requests can run at once, and are answered in any order.
// CancelClipboard ends one, and closing the window all of its own.
//
// Only Wayland and X11 read in the background. On Windows and macOS the
// contents are read during the call, as ClipboardData does, and the event
// is queued then: there the data is as a rule with the system already.
//
// On a closed window nothing is read and no answer comes. IDs start at
// 1, so an app can use 0 for none.
//
// Experimental: new in 0.6.
func (w *Window) RequestClipboard(q ClipboardRequest) int {
	a := w.app
	a.clipID++
	id := a.clipID
	if w.closed || a.closed {
		return id // nobody is left to answer
	}
	q.Types = slices.Clone(q.Types)
	if len(q.Types) == 0 {
		q.Types = []string{MimeText}
	}
	if q.Stall == 0 {
		q.Stall = DefaultClipboardStall
	}
	ctx, cancel := context.WithCancel(context.Background())
	r := &clipRead{id: id, win: w, cancel: cancel}
	a.clipReads = append(a.clipReads, r)
	answer := func(typ string, data []byte, err error) ClipboardEvent {
		if err != nil {
			typ, data = "", nil
		}
		return ClipboardEvent{Window: w, ID: id, Primary: q.Primary, Type: typ, Data: data, Err: err, read: r}
	}
	var typ string
	var data []byte
	var err error
	var job clipJob
	switch cr, ok := a.be.(clipRequester); {
	case a.err != nil:
		err = a.err
	case a.be == nil:
		err = ErrUnsupported
	case ok:
		typ, data, err, job = cr.startClipboardRead(q)
	default:
		typ, data, err = a.readClipboardNow(q)
	}
	if job == nil {
		a.push(answer(typ, data, err))
		return id
	}
	go func() {
		typ, data, err := job(ctx)
		if ctx.Err() == nil {
			a.Post(answer(typ, data, err))
		}
	}()
	return id
}

// CancelClipboard ends a read that RequestClipboard began; no
// ClipboardEvent comes for it any more. It does nothing for an ID that
// was answered, or that is another window's.
//
// Experimental: new in 0.6.
func (w *Window) CancelClipboard(id int) {
	w.app.endClipReads(func(r *clipRead) bool { return r.id == id && r.win == w })
}

// endClipReads ends the reads that match picks, without an answer.
func (a *App) endClipReads(match func(*clipRead) bool) {
	a.clipReads = slices.DeleteFunc(a.clipReads, func(r *clipRead) bool {
		if !match(r) {
			return false
		}
		r.over = true
		r.cancel()
		return true
	})
}

// clipAnswered reports whether the app still waits for e, which it is
// about to be given, and takes the read as done.
func (a *App) clipAnswered(e ClipboardEvent) bool {
	if e.read == nil {
		return true // the app's own (Post)
	}
	if e.read.over {
		return false
	}
	a.endClipReads(func(r *clipRead) bool { return r == e.read })
	return true
}

// clipboardData is ClipboardData with the reason when there is none, from
// a backend that knows it (clipboardReader).
func (a *App) clipboardData(mime string) ([]byte, error) {
	if r, ok := a.be.(clipboardReader); ok && a.err == nil && !a.closed && mime != "" {
		return r.readClipboardData(mime)
	}
	d, ok := a.ClipboardData(mime)
	if !ok {
		return nil, ErrNoClipboardData
	}
	return d, nil
}

// readClipboardNow is RequestClipboard on a backend that has the data at
// hand.
func (a *App) readClipboardNow(q ClipboardRequest) (string, []byte, error) {
	for _, m := range q.Types {
		if !q.Primary {
			switch d, err := a.clipboardData(m); {
			case errors.Is(err, ErrClipboardTooLarge) || len(d) > maxClipboardData:
				return "", nil, ErrClipboardTooLarge
			case err == nil:
				return m, d, nil
			}
		} else if m == MimeText {
			if s, ok := a.PrimarySelection(); ok {
				return m, []byte(s), nil
			}
		}
	}
	return "", nil, ErrNoClipboardData
}
