package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"git.radon.win/radon/radgo/radlib/net/jsonrpc"
)

// Defaults for the Options fields left zero.
const (
	DefaultInitTimeout     = 30 * time.Second
	DefaultShutdownTimeout = 3 * time.Second
	DefaultMaxStderrBytes  = 64 << 10
	DefaultMaxItems        = 10000
	DefaultMaxHistory      = 256
	// DefaultMaxSemanticTokens is enough for a file of about 15,000
	// lines of code.
	//
	// Experimental: new in 0.4.
	DefaultMaxSemanticTokens = 100_000
)

// Options configures a Client. The zero value (or nil) is valid.
type Options struct {
	// ClientName and ClientVersion are sent as clientInfo; an empty
	// name sends none.
	ClientName, ClientVersion string
	// RootURI is the workspace root; empty means none (single files).
	RootURI URI
	// WorkspaceFolders are the workspace's folders; nil means RootURI
	// alone, if it is set.
	WorkspaceFolders []WorkspaceFolder
	// InitializationOptions is sent as is; nil sends none.
	InitializationOptions any
	// Locale is a BCP 47 tag such as "en-US"; empty sends none.
	Locale string

	// Snippets tells the server that completion may answer with snippets
	// (CompletionItem.InsertTextFormat 2), for a program that handles them
	// with CompletionItem.Snippet or ParseSnippet. CompletionItem.Text
	// removes the placeholders.
	//
	// Experimental: new in 0.6.
	Snippets bool
	// PullDiagnostics tells the server that the program asks for
	// diagnostics (Document.PullDiagnostics). Some servers then stop
	// sending them on their own, so set it only in a program that pulls.
	// DocumentOptions.OnDiagnostics then receives both kinds: each call
	// has what the server sent last and what was pulled last together,
	// without doubles. Options.OnDiagnostics, for documents not open,
	// also gets those a pull's answer names as related, not joined with
	// what was sent. Calls for pulled ones come from another goroutine
	// than the dispatch goroutine, but no callback runs while another
	// does.
	//
	// Experimental: new in 0.6.
	PullDiagnostics bool

	// Settings answers workspace/configuration for one item: the
	// settings of section (empty for all) for the document or folder
	// scope (empty for none). Nil answers null for every item. It runs
	// on the dispatch goroutine.
	Settings func(scope URI, section string) any

	// The callbacks below run one at a time, in arrival order, on the
	// client's dispatch goroutine (but see PullDiagnostics). They must
	// not block for long: later server messages wait behind them. Nil
	// means ignored.

	// OnDiagnostics receives diagnostics for documents not opened with
	// Open. version is the document version the server gave; ok is
	// false when it gave none. Their Spans are zero.
	OnDiagnostics func(uri URI, version int32, ok bool, diags []Diagnostic)
	// OnMessage receives window/logMessage, window/showMessage and
	// window/showMessageRequest (answered with no action chosen).
	OnMessage func(m Message)
	// OnProgress receives work-done progress ($/progress).
	OnProgress func(p Progress)
	// OnApplyEdit answers workspace/applyEdit, which servers send from
	// code actions and commands. It may block until the edit is applied
	// (on the UI goroutine); ctx ends when the client stops. Nil refuses
	// every request.
	OnApplyEdit func(ctx context.Context, label string, e *WorkspaceEdit) error

	// InitTimeout bounds initialize. Zero or negative means
	// DefaultInitTimeout.
	InitTimeout time.Duration
	// ShutdownTimeout bounds Shutdown's shutdown request and the wait for
	// the server to exit after it, before the server is stopped by
	// force. Zero or negative means DefaultShutdownTimeout.
	ShutdownTimeout time.Duration
	// MaxStderrBytes is how much of the end of the server's standard
	// error Start keeps. Zero or negative means DefaultMaxStderrBytes.
	MaxStderrBytes int
	// MaxMessageSize bounds an incoming message. Zero or negative means
	// jsonrpc.DefaultMaxMessageSize; unlike in jsonrpc, the limit cannot
	// be turned off.
	MaxMessageSize int
	// MaxItems bounds the completion items, locations, diagnostics,
	// edits, inlay hints, folding ranges, code lenses and symbols of one
	// answer; past it the answer fails with ErrTooLarge
	// (diagnostics are cut instead). Zero or negative means
	// DefaultMaxItems.
	MaxItems int
	// MaxSemanticTokens bounds the semantic tokens of one document or
	// answer; past it the answer fails with ErrTooLarge. Zero or negative
	// means DefaultMaxSemanticTokens.
	//
	// Experimental: new in 0.4.
	MaxSemanticTokens int
	// MaxHistory is how many versions of each document are kept to move
	// an older answer's offsets to the current text (Document.MapOffset).
	// A request whose changes were folded into a newer whole text, more
	// than MaxHistory versions later, fails with ErrContentModified.
	// Zero or negative means DefaultMaxHistory.
	MaxHistory int
}

// Client is a connection to one language server. Its methods are safe for
// concurrent use.
type Client struct {
	opt    Options
	conn   *jsonrpc.Conn
	proc   process // nil for NewClient
	stderr *tail
	info   ServerInfo
	caps   *ServerCapabilities

	stopping atomic.Bool   // Shutdown or Close was called: an exit is expected
	readEnd  *readEnd      // tells when the server's output has ended
	kill     chan struct{} // closed to make the monitor stop the server
	killOnce sync.Once
	baseCtx  context.Context // ends when the client ends
	cancel   context.CancelFunc

	mu      sync.Mutex
	cond    *sync.Cond
	queue   []func(*jsonrpc.Conn)
	closed  bool // no more messages are taken
	err     error
	docs    map[URI]*Document // open documents by normalized URI
	writing chan struct{}     // closed when the writer has returned

	// cbMu is held while a callback runs, so that those for pulled
	// diagnostics, which come from other goroutines, do not run beside
	// the dispatch goroutine's. ended, under it, stops them.
	cbMu  sync.Mutex
	ended bool

	// pullSeq numbers the pulls of all documents in the order they were
	// made. The rest, under pullMu, is what deliverPulled has yet to hand
	// to callbacks: one goroutine does it, so that an older answer never
	// follows a newer one.
	pullSeq     atomic.Uint64
	pullMu      sync.Mutex
	pulledDocs  map[*Document]bool
	pulledOther map[URI][]Diagnostic // of documents not open
	delivering  bool

	monitorDone chan struct{}
	done        chan struct{}
}

// NewClient runs initialize over an existing stream, such as a socket, or
// net.Pipe in tests, and returns a ready Client. The Client owns rwc and
// closes it when it ends. ctx bounds initialize only.
func NewClient(ctx context.Context, rwc io.ReadWriteCloser, opt *Options) (*Client, error) {
	c := newClient(rwc, opt, nil, nil)
	if err := c.initialize(ctx); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

func newClient(rwc io.ReadWriteCloser, opt *Options, p process, stderr *tail) *Client {
	c := &Client{
		proc:        p,
		stderr:      stderr,
		kill:        make(chan struct{}),
		docs:        map[URI]*Document{},
		writing:     make(chan struct{}),
		monitorDone: make(chan struct{}),
		done:        make(chan struct{}),
	}
	if opt != nil {
		c.opt = *opt
	}
	o := &c.opt
	if o.InitTimeout <= 0 {
		o.InitTimeout = DefaultInitTimeout
	}
	if o.ShutdownTimeout <= 0 {
		o.ShutdownTimeout = DefaultShutdownTimeout
	}
	if o.MaxStderrBytes <= 0 {
		o.MaxStderrBytes = DefaultMaxStderrBytes
	}
	if o.MaxMessageSize <= 0 {
		o.MaxMessageSize = jsonrpc.DefaultMaxMessageSize
	}
	if o.MaxItems <= 0 {
		o.MaxItems = DefaultMaxItems
	}
	if o.MaxSemanticTokens <= 0 {
		o.MaxSemanticTokens = DefaultMaxSemanticTokens
	}
	if o.MaxHistory <= 0 {
		o.MaxHistory = DefaultMaxHistory
	}
	c.cond = sync.NewCond(&c.mu)
	c.baseCtx, c.cancel = context.WithCancel(context.Background())
	c.readEnd = &readEnd{ReadWriteCloser: rwc, ended: make(chan struct{})}
	c.conn = jsonrpc.New(c.readEnd, &jsonrpc.Options{
		Handler:        jsonrpc.HandlerFunc(c.handle),
		MaxMessageSize: o.MaxMessageSize,
		MaxConcurrent:  1, // server messages are handled in arrival order
		CancelMethod:   "$/cancelRequest",
	})
	go c.writer()
	if p != nil {
		go c.monitor()
	} else {
		close(c.monitorDone)
	}
	go c.finish()
	return c
}

// initialize runs the initialize handshake.
func (c *Client) initialize(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, c.opt.InitTimeout)
	defer cancel()
	params := map[string]any{
		"processId":    os.Getpid(),
		"capabilities": offered(&c.opt),
		"trace":        "off",
	}
	if c.opt.ClientName != "" {
		params["clientInfo"] = ServerInfo{Name: c.opt.ClientName, Version: c.opt.ClientVersion}
	}
	if c.opt.Locale != "" {
		params["locale"] = c.opt.Locale
	}
	if c.opt.RootURI != "" {
		params["rootUri"] = c.opt.RootURI
		if p, err := c.opt.RootURI.Path(); err == nil {
			params["rootPath"] = p
		}
	} else {
		params["rootUri"] = nil
	}
	folders := c.opt.WorkspaceFolders
	if folders == nil && c.opt.RootURI != "" {
		folders = []WorkspaceFolder{{URI: c.opt.RootURI, Name: baseName(c.opt.RootURI)}}
	}
	if folders != nil {
		params["workspaceFolders"] = folders
	}
	if c.opt.InitializationOptions != nil {
		params["initializationOptions"] = c.opt.InitializationOptions
	}
	var res struct {
		Capabilities json.RawMessage `json:"capabilities"`
		ServerInfo   *ServerInfo     `json:"serverInfo"`
	}
	if err := c.Call(ctx, "initialize", params, &res); err != nil {
		ie := &InitError{Err: err}
		var je *jsonrpc.Error
		if errors.As(err, &je) {
			var d struct {
				Retry bool `json:"retry"`
			}
			json.Unmarshal(je.Data, &d)
			ie.Retry = d.Retry
		}
		if c.proc != nil {
			select { // a server that died: say why
			case <-c.done:
				if e := c.Err(); e != nil && !errors.Is(e, ErrClosed) {
					ie.Err = fmt.Errorf("%w (%w)", err, e)
				}
			case <-time.After(100 * time.Millisecond):
			}
		}
		return ie
	}
	if isNull(res.Capabilities) {
		return &InitError{Err: errors.New("no capabilities in the answer")}
	}
	c.caps = decodeCapabilities(res.Capabilities)
	if res.ServerInfo != nil {
		c.info = *res.ServerInfo
	}
	if err := c.Notify(ctx, "initialized", struct{}{}); err != nil {
		return &InitError{Err: err}
	}
	return nil
}

// baseName returns the last element of a URI's path, for a folder name.
func baseName(u URI) string {
	s := string(u)
	for len(s) > 1 && s[len(s)-1] == '/' {
		s = s[:len(s)-1]
	}
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == '/' {
			return s[i+1:]
		}
	}
	return s
}

// Server returns the server's name and version from initialize.
func (c *Client) Server() ServerInfo { return c.info }

// Capabilities returns what the server said it supports. Do not modify
// it.
func (c *Client) Capabilities() *ServerCapabilities { return c.caps }

// enqueue adds a message to the writer's queue. It returns false once the
// client has stopped taking messages.
func (c *Client) enqueue(op func(*jsonrpc.Conn)) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return false
	}
	c.queue = append(c.queue, op)
	c.cond.Signal()
	return true
}

// writer writes the queued messages in order. Every queued message is
// run, also after the connection ended (it then fails at once), so that
// whoever waits on one is told.
func (c *Client) writer() {
	defer close(c.writing)
	for {
		c.mu.Lock()
		for len(c.queue) == 0 && !c.closed {
			c.cond.Wait()
		}
		if len(c.queue) == 0 {
			c.mu.Unlock()
			return
		}
		op := c.queue[0]
		c.queue[0] = nil
		c.queue = c.queue[1:]
		if len(c.queue) == 0 {
			c.queue = nil // let the backing array go
		}
		c.mu.Unlock()
		op(c.conn)
	}
}

// op is a queued message that a caller may abandon before the writer
// takes it, so that nothing touches the caller's params or result after
// the caller gave up.
type op struct {
	state atomic.Int32 // opQueued, opTaken or opAbandoned
	done  chan struct{}
}

const (
	opQueued int32 = iota
	opTaken
	opAbandoned
)

// run queues f as a message and waits until it has run. When ctx ends
// before the writer took it, it is dropped and run returns false.
func (c *Client) run(ctx context.Context, f func(*jsonrpc.Conn)) (ran bool, err error) {
	o := &op{done: make(chan struct{})}
	if !c.enqueue(func(conn *jsonrpc.Conn) {
		if o.state.CompareAndSwap(opQueued, opTaken) {
			f(conn)
			close(o.done)
		}
	}) {
		return false, c.closedErr()
	}
	select {
	case <-o.done:
		return true, nil
	case <-ctx.Done():
		if o.state.CompareAndSwap(opQueued, opAbandoned) {
			return false, mapErr(fmt.Errorf("lsp: %w", ctx.Err()))
		}
		<-o.done // the write has started: its own ctx check decides
		return true, nil
	}
}

// Call sends any request, in order after the messages sent before it,
// and waits for the answer, which is decoded into result when it is not
// nil. ctx ending cancels the request ($/cancelRequest). Once Call has
// returned, the client no longer reads params or writes result. As with
// net/jsonrpc, ctx does not interrupt a write that has started: a server
// that stops reading its input blocks it until Close.
func (c *Client) Call(ctx context.Context, method string, params, result any) error {
	var p *jsonrpc.Pending
	var serr error
	if _, err := c.run(ctx, func(conn *jsonrpc.Conn) {
		p, serr = conn.Start(ctx, method, params, result)
	}); err != nil {
		return err
	}
	if serr != nil {
		return mapErr(serr)
	}
	return mapErr(p.Wait())
}

// Notify sends any notification, in order after the messages sent before
// it, and returns once it is written. An error means it was not sent.
// ctx does not interrupt a write that has started (see Call).
func (c *Client) Notify(ctx context.Context, method string, params any) error {
	var nerr error
	if _, err := c.run(ctx, func(conn *jsonrpc.Conn) {
		nerr = conn.Notify(ctx, method, params)
	}); err != nil {
		return err
	}
	return mapErr(nerr)
}

// ExecuteCommand runs a server command (workspace/executeCommand) and
// returns its result as JSON text (null for none).
func (c *Client) ExecuteCommand(ctx context.Context, cmd Command) (json.RawMessage, error) {
	var res json.RawMessage
	p := map[string]any{"command": cmd.Command}
	if cmd.Arguments != nil {
		p["arguments"] = cmd.Arguments
	}
	if err := c.Call(ctx, "workspace/executeCommand", p, &res); err != nil {
		return nil, err
	}
	return res, nil
}

// SetSettings sends workspace/didChangeConfiguration with settings.
func (c *Client) SetSettings(ctx context.Context, settings any) error {
	return c.Notify(ctx, "workspace/didChangeConfiguration", map[string]any{"settings": settings})
}

// Shutdown stops the server politely: it sends shutdown and exit, waits
// for the server to end, and stops it by force (with everything it
// started) when Options.ShutdownTimeout passes first. It returns nil once
// the server has ended, or an error wrapping ctx.Err() if ctx ends
// first; the server is then still stopped by force.
func (c *Client) Shutdown(ctx context.Context) error {
	if !c.stopping.CompareAndSwap(false, true) {
		return c.wait(ctx)
	}
	tctx, cancel := context.WithTimeout(ctx, c.opt.ShutdownTimeout)
	defer cancel()
	if c.Call(tctx, "shutdown", nil, nil) == nil {
		c.Notify(tctx, "exit", nil)
	}
	c.stopTaking()
	// The server ends after exit: its process, or for NewClient its end
	// of the stream.
	var ended <-chan struct{} = c.readEnd.ended
	if c.proc != nil {
		ended = c.proc.done()
	}
	select {
	case <-ended:
	case <-tctx.Done():
	}
	c.stopNow()
	return c.wait(ctx)
}

// Close stops the server by force at once, with everything it started,
// and waits until the client has ended (Done). Close and Shutdown wait
// for a running callback to return, so a callback must not call them
// itself: it can start a goroutine that does.
func (c *Client) Close() error {
	c.stopping.Store(true)
	c.stopTaking()
	c.stopNow()
	<-c.done
	return nil
}

// wait waits until the server has been stopped.
func (c *Client) wait(ctx context.Context) error {
	select {
	case <-c.done:
		return nil
	case <-ctx.Done():
		c.stopNow()
		return fmt.Errorf("lsp: shutdown: %w", ctx.Err())
	}
}

// stopTaking makes the client refuse further messages.
func (c *Client) stopTaking() {
	c.mu.Lock()
	c.closed = true
	c.cond.Broadcast()
	c.mu.Unlock()
}

// stopNow ends the connection and has the monitor stop the server.
func (c *Client) stopNow() {
	c.killOnce.Do(func() { close(c.kill) })
	c.conn.Close()
}

// Done returns a channel that is closed when the client has ended: after
// Shutdown or Close, or when the server exited or the connection broke.
func (c *Client) Done() <-chan struct{} { return c.done }

// Err returns nil while the client runs. Once it has ended it returns
// ErrClosed after Shutdown or Close, an *ExitError when the server exited
// on its own, or the connection's error.
func (c *Client) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

func (c *Client) closedErr() error {
	c.mu.Lock()
	err := c.err
	c.mu.Unlock()
	if err == nil || errors.Is(err, ErrClosed) {
		return ErrClosed
	}
	return fmt.Errorf("%w: %w", ErrClosed, err)
}

// setErr records why the client ended; the first reason wins.
func (c *Client) setErr(err error) {
	c.mu.Lock()
	if c.err == nil {
		c.err = err
	}
	c.mu.Unlock()
}

// Stderr returns a copy of the kept tail of the server's standard error
// (nil for NewClient).
func (c *Client) Stderr() []byte {
	if c.stderr == nil {
		return nil
	}
	return c.stderr.bytes()
}

// monitor ends the server process: when it exits on its own, when the
// connection ends, or when Shutdown or Close ask.
func (c *Client) monitor() {
	defer close(c.monitorDone)
	p := c.proc
	select {
	case <-p.done():
		// Read what the server wrote before it exited (a response still
		// in the pipe). A notification read just before the end may
		// still be dropped: the connection ends at the end of input.
		t := time.NewTimer(c.opt.ShutdownTimeout)
		select {
		case <-c.readEnd.ended:
		case <-c.kill:
		case <-t.C:
		}
		t.Stop()
	case <-c.kill:
	case <-c.readEnd.ended:
		// The process usually exits at the same moment (its output
		// ended); give it a moment so its exit code is the reason.
		t := time.NewTimer(c.opt.ShutdownTimeout)
		select {
		case <-p.done():
		case <-c.kill:
		case <-t.C:
		}
		t.Stop()
	}
	if !c.stopping.Load() {
		select {
		case <-p.done():
			c.setErr(&ExitError{Code: p.exitCode(), Stderr: c.Stderr()})
		default:
			c.setErr(fmt.Errorf("lsp: connection: %w", mapErr(c.conn.Err())))
		}
	}
	c.conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	p.stop(ctx)
	cancel()
}

// finish closes Done once the connection, the process and the writer
// have all ended.
func (c *Client) finish() {
	<-c.conn.Done()
	if c.proc == nil && !c.stopping.Load() {
		c.setErr(fmt.Errorf("lsp: connection: %w", mapErr(c.conn.Err())))
	}
	<-c.monitorDone
	c.setErr(ErrClosed)
	c.cancel()
	c.stopTaking()
	<-c.writing
	c.cbMu.Lock()
	c.ended = true
	c.cbMu.Unlock()
	close(c.done)
}

// readEnd is the server stream, noting when reading from it fails (the
// server's output ended).
type readEnd struct {
	io.ReadWriteCloser
	once  sync.Once
	ended chan struct{}
}

// Close notes the end too: the connection closes the stream when it ends
// for any reason, also without a failed Read (a framing error).
func (r *readEnd) Close() error {
	r.once.Do(func() { close(r.ended) })
	return r.ReadWriteCloser.Close()
}

func (r *readEnd) Read(p []byte) (int, error) {
	n, err := r.ReadWriteCloser.Read(p)
	if err != nil {
		r.once.Do(func() { close(r.ended) })
	}
	return n, err
}

// tail keeps the last max bytes written to it.
type tail struct {
	mu  sync.Mutex
	max int
	buf []byte
}

func newTail(max int) *tail { return &tail{max: max} }

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	n := len(p)
	if len(p) >= t.max {
		t.buf = append(t.buf[:0], p[len(p)-t.max:]...)
		return n, nil
	}
	if over := len(t.buf) + len(p) - t.max; over > 0 {
		t.buf = append(t.buf[:0], t.buf[over:]...)
	}
	t.buf = append(t.buf, p...)
	return n, nil
}

func (t *tail) bytes() []byte {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]byte(nil), t.buf...)
}
