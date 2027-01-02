package lspedit

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"git.radon.win/radon/radgo/radlib/net/lsp"
	"git.radon.win/radon/radgo/radui/widget"
)

// Status is the state of a Workspace's server.
type Status int

// The states a Workspace reports through WorkspaceOptions.OnStatus.
const (
	StatusStarting   Status = iota // the server is starting
	StatusReady                    // the server is running
	StatusCrashed                  // the server stopped or failed to start; detail has why
	StatusRestarting               // the server starts again after a pause
	StatusStopped                  // the server stopped for good: Close, or too many crashes
	// StatusNotInstalled is a start that failed with exec.ErrNotFound.
	// It is not tried again until Restart.
	//
	// Experimental: new in 0.4.
	StatusNotInstalled
)

// String returns the status in words, such as "ready".
func (s Status) String() string {
	switch s {
	case StatusStarting:
		return "starting"
	case StatusReady:
		return "ready"
	case StatusCrashed:
		return "crashed"
	case StatusRestarting:
		return "restarting"
	case StatusStopped:
		return "stopped"
	case StatusNotInstalled:
		return "not installed"
	}
	return fmt.Sprintf("Status(%d)", int(s))
}

// Restart policy: at most restartMax restarts in restartWindow, the
// first after restartDelay, each next one twice as late.
const (
	restartMax    = 3
	restartWindow = 3 * time.Minute
	restartDelay  = time.Second
)

// WorkspaceOptions configures a Workspace. The zero value (or nil) is
// valid.
type WorkspaceOptions struct {
	// OnStatus, if set, is told on the UI goroutine when the server's
	// state changes. detail is the reason for StatusCrashed (an error,
	// and the end of the server's standard error), StatusStopped and
	// StatusNotInstalled.
	OnStatus func(s Status, detail string)
	// EditFolders are the folders in which rename, code actions and the
	// server's own edits (workspace/applyEdit) may change files that no
	// editor holds; they replace each Binding's Options.EditFolders.
	// Nil refuses every file that is not open. Files in .git, .hg,
	// .svn and .jj folders are never changed (see the package comment).
	EditFolders []string
}

// Workspace owns one language server for a set of editors. It starts the
// server, opens each attached editor's document with it, applies the
// server's own edits (workspace/applyEdit), and starts the server again
// after a crash, at most 3 times in 3 minutes, 1, 2 and 4 seconds
// later, opening every document again. Its methods must be called on
// the UI goroutine.
type Workspace struct {
	r     *widget.Root
	start func(ctx context.Context, opt *lsp.Options) (*lsp.Client, error)
	opt   WorkspaceOptions

	ctx    context.Context
	cancel context.CancelFunc

	c        *lsp.Client // nil while the server is not running
	bindings []*Binding
	crashes  []time.Time
	gen      int // counts starts, to drop a start that was overtaken
	closed   bool
	closing  chan struct{} // closed by Close, before it waits for the server
	timer    func()
	commands commands // that run now

	state  Status
	detail string
	// The latest start: startCancel ends its context, and startedC holds
	// its client once start has returned. wg counts the starts and the
	// closes that Close waits for.
	startCancel context.CancelFunc
	startedC    *atomic.Pointer[lsp.Client]
	wg          sync.WaitGroup
	root        string // the project Servers found, "" for none or NewWorkspace
	// rescan makes the next start of Servers read the shell's
	// environment again.
	rescan atomic.Bool
}

// NewWorkspace starts a server with start, off the UI goroutine. start
// gets the Options the workspace needs (OnApplyEdit) with Snippets and
// PullDiagnostics set, as the bindings handle both, fills in its own
// fields, such as RootURI and ClientName, and returns lsp.Start (or
// lsp.NewClient) with them. It may clear those two to turn them off. It is
// called again for each restart.
func NewWorkspace(r *widget.Root, start func(ctx context.Context, opt *lsp.Options) (*lsp.Client, error), opt *WorkspaceOptions) *Workspace {
	w := newWorkspace(r, start, opt)
	w.launch()
	return w
}

// newWorkspace is NewWorkspace before the first start.
func newWorkspace(r *widget.Root, start func(ctx context.Context, opt *lsp.Options) (*lsp.Client, error), opt *WorkspaceOptions) *Workspace {
	w := &Workspace{r: r, start: start, closing: make(chan struct{})}
	if opt != nil {
		w.opt = *opt
	}
	w.ctx, w.cancel = context.WithCancel(context.Background())
	return w
}

// Client returns the running server's client, or nil.
func (w *Workspace) Client() *lsp.Client { return w.c }

// Status returns the server's state, and the reason of the last failure:
// it is kept while the server is restarting or stopped, and cleared when
// a start begins.
//
// Experimental: new in 0.4.
func (w *Workspace) Status() (Status, string) { return w.state, w.detail }

// Restart starts the server again: after it was not installed or stopped
// for good, or to apply new settings to a running one. It forgets earlier
// crashes. It does nothing after Close.
//
// Experimental: new in 0.4.
func (w *Workspace) Restart() {
	if w.closed {
		return
	}
	if w.timer != nil {
		w.timer()
	}
	w.crashes = nil
	w.launch()
}

// drop ends the latest start and stops its server, without waiting.
func (w *Workspace) drop() {
	if w.startCancel != nil {
		w.startCancel()
	}
	var started *lsp.Client
	if w.startedC != nil {
		started, w.startedC = w.startedC.Load(), nil
	}
	c := w.c
	if c != nil {
		w.c = nil
		for _, b := range w.bindings {
			b.lost()
		}
		w.closeAsync(c)
	}
	if started != nil && started != c {
		w.closeAsync(started)
	}
}

func (w *Workspace) closeAsync(c *lsp.Client) {
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		c.Close()
	}()
}

func (w *Workspace) status(s Status, detail string) {
	w.state = s
	if detail != "" || s == StatusStarting || s == StatusReady {
		w.detail = detail
	}
	if w.opt.OnStatus != nil {
		w.opt.OnStatus(s, detail)
	}
}

// launch starts the server.
func (w *Workspace) launch() {
	w.timer = nil
	if w.closed {
		return
	}
	w.drop()
	w.gen++
	gen := w.gen
	w.status(StatusStarting, "")
	if w.closed || gen != w.gen {
		return // OnStatus closed or restarted
	}
	cur := new(atomic.Pointer[lsp.Client]) // this start's client, once start returns
	opt := &lsp.Options{Snippets: true, PullDiagnostics: true,
		OnApplyEdit: func(ctx context.Context, label string, e *lsp.WorkspaceEdit) error {
			return w.applyEdit(ctx, gen, cur.Load(), e)
		}}
	ctx, cancel := context.WithCancel(w.ctx)
	w.startCancel, w.startedC = cancel, cur
	w.wg.Add(1)
	go func() {
		c, err := w.start(ctx, opt)
		if c != nil {
			cur.Store(c)
			shareServer(c, workspaceFolders(w.root, opt))
			// A client that is never handed over (the workspace closed
			// first, even after the UI loop ended) still stops.
			context.AfterFunc(ctx, func() { c.Close() })
			if ctx.Err() != nil {
				c.Close() // overtaken: Close waits for this too
			}
		}
		w.wg.Done()
		w.r.Post(func() {
			if w.closed || gen != w.gen {
				return // drop or Close stops the client
			}
			if errors.Is(err, exec.ErrNotFound) {
				w.status(StatusNotInstalled, err.Error())
				return
			}
			if err != nil {
				w.crashed("the server did not start: " + err.Error())
				return
			}
			w.c = c
			for _, b := range w.bindings {
				if err := b.open(c); err != nil && !errors.Is(err, lsp.ErrClosed) {
					b.toast("The language server cannot open the file: " + errText(err))
				}
			}
			w.status(StatusReady, "")
			go func() {
				<-c.Done()
				w.r.Post(func() {
					if w.c == c {
						w.died(c)
					}
				})
			}()
		})
	}()
}

// died handles a server that stopped on its own.
func (w *Workspace) died(c *lsp.Client) {
	w.c = nil
	for _, b := range w.bindings {
		b.lost()
	}
	detail := "the server stopped"
	if err := c.Err(); err != nil && !errors.Is(err, lsp.ErrClosed) {
		detail = err.Error()
	}
	if tail := tail(c.Stderr(), 2000); tail != "" {
		detail += "\n" + tail
	}
	w.crashed(detail)
}

// crashed reports a crash and restarts the server, unless it crashed too
// often.
func (w *Workspace) crashed(detail string) {
	gen := w.gen
	w.status(StatusCrashed, detail)
	if w.closed || gen != w.gen {
		return // OnStatus closed or restarted
	}
	now := time.Now()
	kept := w.crashes[:0]
	for _, t := range w.crashes {
		if now.Sub(t) < restartWindow {
			kept = append(kept, t)
		}
	}
	w.crashes = append(kept, now)
	n := len(w.crashes)
	if n > restartMax {
		w.status(StatusStopped, fmt.Sprintf("the server stopped %d times in %v", n, restartWindow))
		return
	}
	w.status(StatusRestarting, "")
	if w.closed || gen != w.gen {
		return
	}
	w.timer = w.after(restartDelay<<(n-1), w.launch)
}

// after runs fn once d has passed, on the Root of NewWorkspace or of a
// window that an editor is in: a closed window drops its timers, and the
// Workspace may outlive the one it was made in. It returns a function
// that cancels it.
func (w *Workspace) after(d time.Duration, fn func()) (stop func()) {
	roots := []*widget.Root{w.r}
	for _, b := range w.bindings {
		if r := b.ui(); !slices.Contains(roots, r) {
			roots = append(roots, r)
		}
	}
	stops := make([]func(), len(roots))
	stop = func() {
		for _, s := range stops {
			s()
		}
	}
	for i, r := range roots {
		stops[i] = r.After(d, func() { stop(); fn() })
	}
	return stop
}

// Attach binds ed, whose buffer holds the document uri, to the
// workspace's server, as the function Attach does. While the server is
// not running the binding waits, and it opens the document when the
// server starts.
func (w *Workspace) Attach(ed *widget.CodeEditor, uri lsp.URI, languageID string, opt *Options) (*Binding, error) {
	if w.closed {
		return nil, lsp.ErrClosed
	}
	key := fileKey(uri)
	for _, o := range w.bindings {
		if fileKey(o.uri) == key {
			return nil, fmt.Errorf("lspedit: %s is already attached", uri)
		}
	}
	b := newBinding(w.r, ed, uri, languageID, opt)
	b.ws = w
	if w.c != nil {
		// A server that has just stopped, with died still to run, is one
		// that is not running: the binding waits for the next start.
		if err := b.open(w.c); err != nil && !errors.Is(err, lsp.ErrClosed) {
			b.cancel()
			return nil, err
		}
	}
	w.bindings = append(w.bindings, b)
	b.hook()
	return b, nil
}

// remove forgets a detached binding.
func (w *Workspace) remove(b *Binding) {
	for i, x := range w.bindings {
		if x == b {
			w.bindings = append(w.bindings[:i], w.bindings[i+1:]...)
			return
		}
	}
}

// applyEdit answers workspace/applyEdit from the server of start gen:
// it applies the edit on the UI goroutine and waits for that.
func (w *Workspace) applyEdit(ctx context.Context, gen int, c *lsp.Client, e *lsp.WorkspaceEdit) error {
	// Taken as the request arrives: the edit is not for changes made
	// while it waits for the UI. A server that has not been handed over
	// yet has read no document.
	asked := map[*lsp.Document]int32{}
	if c != nil {
		asked = w.commands.askedBy(c)
	}
	done := make(chan error, 1)
	var run func()
	run = func() {
		switch {
		case ctx.Err() != nil:
			done <- ctx.Err() // cancelled, or the server stopped: not applied
		case w.closed || gen != w.gen || c != nil && w.c != nil && w.c != c:
			done <- lsp.ErrClosed // a server that is gone or going
		case w.c == nil:
			// The server is still starting: look again shortly, without
			// keeping the UI busy.
			w.r.After(50*time.Millisecond, run)
		default:
			before := versions(w.c)
			err := applyEdit(e, w.c, nil, 0, asked, w.bindings, w.opt.EditFolders)
			if err == nil {
				w.commands.applied(before)
			}
			done <- err
		}
	}
	w.r.Post(run)
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	case <-w.closing:
		return lsp.ErrClosed
	}
}

// Close stops the server (shutdown and exit, then by force after
// lsp.Options.ShutdownTimeout or when ctx ends) and detaches every
// binding. It blocks until the server has stopped, also one that is
// still starting.
func (w *Workspace) Close(ctx context.Context) error {
	stop := w.shut()
	if stop == nil {
		return nil
	}
	err := stop(ctx)
	w.status(StatusStopped, "")
	return err
}

// shut is the part of Close for the UI goroutine. It returns the part
// that waits for the server, which any goroutine may run, or nil when
// the workspace was closed before.
func (w *Workspace) shut() func(context.Context) error {
	if w.closed {
		return nil
	}
	w.closed = true
	close(w.closing)
	if w.timer != nil {
		w.timer()
	}
	for _, b := range append([]*Binding(nil), w.bindings...) {
		b.Detach()
	}
	// A running server is shut down in order, so its context ends only
	// after that. A start that is under way is ended now.
	c := w.c
	w.c = nil
	if c == nil {
		w.drop()
		w.cancel()
	}
	return func(ctx context.Context) error {
		var err error
		if c != nil {
			err = c.Shutdown(ctx)
			w.cancel()
		}
		done := make(chan struct{})
		go func() {
			w.wg.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-ctx.Done():
			if err == nil {
				err = ctx.Err()
			}
		}
		return err
	}
}

// tail returns about the last n bytes of b, from a line start, trimmed.
func tail(b []byte, n int) string {
	if len(b) > n {
		b = b[len(b)-n:]
		if i := bytes.IndexByte(b, '\n'); i >= 0 {
			b = b[i+1:]
		}
	}
	return strings.TrimSpace(strings.ToValidUTF8(string(b), "\uFFFD"))
}
