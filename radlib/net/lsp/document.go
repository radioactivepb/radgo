package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"

	"git.radon.win/radon/radgo/radlib/net/jsonrpc"
	"git.radon.win/radon/radgo/radlib/net/lsp/internal/docsync"
	"git.radon.win/radon/radgo/radlib/text/buffer"
)

// DocumentOptions configures a Document. The zero value (or nil) is
// valid.
type DocumentOptions struct {
	// OnDiagnostics receives the server's diagnostics for the document,
	// on the client's dispatch goroutine. With Options.PullDiagnostics it
	// receives the pulled ones too, and those calls come from another
	// goroutine; no callback runs while another does. Each Diagnostic's
	// Span holds
	// byte offsets in the text of version: the version the server named,
	// or else the version last sent to it. ok is false, and the Spans
	// zero, when that text is no longer kept (Options.MaxHistory); use
	// Document.MapOffset to move Spans to the current text.
	OnDiagnostics func(version int32, ok bool, diags []Diagnostic)
	// OnSemanticTokensRefresh runs on the client's dispatch goroutine
	// when the server says that the semantic tokens it gave may be out
	// of date (workspace/semanticTokens/refresh), such as after it has
	// read the rest of the project. Ask again with
	// Document.SemanticTokensDelta or SemanticTokensRange. A server may
	// send it often, so join refreshes that come close together.
	//
	// Experimental: new in 0.4.
	OnSemanticTokensRefresh func()
	// OnDiagnosticsRefresh, OnInlayHintRefresh and OnCodeLensRefresh run
	// on the client's dispatch goroutine when the server says that
	// diagnostics pulled, inlay hints or code lenses it gave may be out
	// of date (workspace/diagnostic/refresh, workspace/inlayHint/refresh
	// and workspace/codeLens/refresh), as OnSemanticTokensRefresh does
	// for tokens. Ask again. Servers are told of OnDiagnosticsRefresh
	// only with Options.PullDiagnostics.
	//
	// Experimental: new in 0.6.
	OnDiagnosticsRefresh, OnInlayHintRefresh, OnCodeLensRefresh func()
}

// Document is one open text document whose text is a buffer.Buffer. The
// client follows the buffer's edits (Buffer.WatchEdits) and tells the
// server about them, each edit call making a new version.
//
// Close, Saved, MapOffset, Apply and the request methods must be called
// on the goroutine that edits the buffer (in radui, the UI goroutine):
// they read the buffer and never block. Pending.Wait may be called from
// any goroutine.
type Document struct {
	c       *Client
	uri     URI
	key     URI // uri.Normalize()
	b       *buffer.Buffer
	sync    *docsync.Doc
	opt     DocumentOptions
	unwatch func()
	closed  atomic.Bool
	none    bool // the server wants no changes (SyncNone)

	diagMu sync.Mutex
	diag   diagState
}

// Open opens the document uri, whose text is b, with the server: it sends
// didOpen and from then on didChange for every edit of b, until Close.
// languageID is the LSP language identifier, such as "go" or "cpp". A URI
// can be open once at a time.
func (c *Client) Open(uri URI, languageID string, b *buffer.Buffer, opt *DocumentOptions) (*Document, error) {
	key := uri.Normalize()
	d := &Document{c: c, uri: uri, key: key, b: b}
	if opt != nil {
		d.opt = *opt
	}
	caps := c.caps
	d.none = caps.Change == SyncNone
	d.sync = docsync.New(b.Snapshot(), 1, docsync.Options{Full: caps.Change == SyncFull, MaxHistory: c.opt.MaxHistory})
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, c.closedErr()
	}
	if c.docs[key] != nil {
		c.mu.Unlock()
		return nil, fmt.Errorf("lsp: open %s: already open", uri)
	}
	c.docs[key] = d
	c.mu.Unlock()
	text := b.String()
	if caps.OpenClose {
		c.enqueue(func(conn *jsonrpc.Conn) {
			conn.Notify(c.baseCtx, "textDocument/didOpen", map[string]any{"textDocument": map[string]any{
				"uri": uri, "languageId": languageID, "version": 1, "text": text,
			}})
		})
	}
	d.unwatch = b.WatchEdits(d.edited)
	return d, nil
}

// Documents returns the documents open now, in no particular order.
func (c *Client) Documents() []*Document {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]*Document, 0, len(c.docs))
	for _, d := range c.docs {
		out = append(out, d)
	}
	return out
}

// doc returns the open document for uri, or nil.
func (c *Client) doc(uri URI) *Document {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.docs[uri.Normalize()]
}

// edited records an edit call and queues its didChange.
func (d *Document) edited(cs []buffer.Change) {
	d.sync.Edit(cs, d.b.Snapshot())
	if d.none {
		return
	}
	v := d.sync.Version()
	d.c.enqueue(func(conn *jsonrpc.Conn) { d.flush(conn, v) })
}

// flush sends the changes up to version v, on the writer goroutine.
func (d *Document) flush(conn *jsonrpc.Conn, v int32) {
	sent, changes, ok := d.sync.Take(v)
	if !ok || d.none {
		return
	}
	conn.Notify(d.c.baseCtx, "textDocument/didChange", map[string]any{
		"textDocument":   map[string]any{"uri": d.uri, "version": sent},
		"contentChanges": changes,
	})
}

// URI returns the document's URI.
func (d *Document) URI() URI { return d.uri }

// Version returns the version of the buffer's current text.
func (d *Document) Version() int32 { return d.sync.Version() }

// Close stops following the buffer and sends didClose. Requests made
// before it still get their answers.
func (d *Document) Close() error {
	if !d.closed.CompareAndSwap(false, true) {
		return nil
	}
	d.unwatch()
	c := d.c
	c.mu.Lock()
	if c.docs[d.key] == d {
		delete(c.docs, d.key)
	}
	c.mu.Unlock()
	if c.caps.OpenClose {
		if !c.enqueue(func(conn *jsonrpc.Conn) {
			conn.Notify(c.baseCtx, "textDocument/didClose", map[string]any{"textDocument": map[string]any{"uri": d.uri}})
		}) {
			return c.closedErr()
		}
	}
	return nil
}

// Saved sends didSave, if the server wants it, after the document was
// saved. The text goes with it when the server asked for it or
// includeText is true.
func (d *Document) Saved(includeText bool) {
	c := d.c
	if d.closed.Load() || !c.caps.Save {
		return
	}
	p := map[string]any{"textDocument": map[string]any{"uri": d.uri}}
	if includeText || c.caps.SaveText {
		p["text"] = d.b.String()
	}
	c.enqueue(func(conn *jsonrpc.Conn) { conn.Notify(c.baseCtx, "textDocument/didSave", p) })
}

// MapOffset moves off, a byte offset in the text of version from, to the
// buffer's current text, as a buffer.Mark with the given bias would have
// moved. ok is false when from is older than the kept history
// (Options.MaxHistory) or newer than the current version.
func (d *Document) MapOffset(from int32, off int, bias buffer.Bias) (n int, ok bool) {
	return d.sync.MapOffset(from, off, bias)
}

// textAt returns the converter for version v.
func (d *Document) textAt(v int32) (*docsync.Text, bool) { return d.sync.At(v) }

// diagnostics converts and hands diagnostics to OnDiagnostics.
func (d *Document) diagnostics(version int32, ok bool, diags []Diagnostic) {
	if d.opt.OnDiagnostics == nil {
		return
	}
	if !ok {
		version = d.sync.Sent()
	}
	t, kept := d.textAt(version)
	if kept {
		jobs := make([]spanJob, len(diags))
		for i := range diags {
			jobs[i] = spanJob{diags[i].Range, &diags[i].Span}
		}
		fillSpans(t, jobs)
	}
	if d.c.opt.PullDiagnostics {
		d.diagMu.Lock()
		d.diag.pushed = diagSet{has: true, kept: kept, version: version, diags: diags}
		d.diagMu.Unlock()
		d.deliverDiagnostics()
		return
	}
	d.opt.OnDiagnostics(version, kept, diags)
}

// spanOf converts a range to byte offsets in t, clamped to the text.
func spanOf(t *docsync.Text, r Range) Span {
	s, e := t.Offset(docsync.Position(r.Start)), t.Offset(docsync.Position(r.End))
	return Span{Start: s, End: max(s, e)}
}

// Pending is a request a Document made, queued in order after the
// document's earlier changes. Its methods are safe for concurrent use.
type Pending[T any] struct {
	version atomic.Int32
	done    chan struct{}
	once    sync.Once
	res     T
	err     error
	cancel  context.CancelFunc
}

func newPending[T any](v int32) *Pending[T] {
	p := &Pending[T]{done: make(chan struct{}), cancel: func() {}}
	p.version.Store(v)
	return p
}

// failed returns a Pending that is already done with err.
func failed[T any](v int32, err error) *Pending[T] {
	p := newPending[T](v)
	p.finish(*new(T), err)
	return p
}

func (p *Pending[T]) finish(res T, err error) {
	p.once.Do(func() {
		p.res, p.err = res, err
		close(p.done)
	})
}

// Wait waits for the answer. When ctx ends first it cancels the request
// ($/cancelRequest) and returns an error wrapping ErrCancelled. Answers
// with Spans refer to the text of Version.
func (p *Pending[T]) Wait(ctx context.Context) (T, error) {
	select {
	case <-p.done:
		return p.res, p.err
	case <-ctx.Done():
		p.Cancel()
		return *new(T), fmt.Errorf("%w: %w", ErrCancelled, ctx.Err())
	}
}

// Done returns a channel that is closed when Wait would not block.
func (p *Pending[T]) Done() <-chan struct{} { return p.done }

// Cancel cancels the request; Wait then returns an error wrapping
// ErrCancelled, unless the answer came first.
func (p *Pending[T]) Cancel() {
	p.cancel()
	p.finish(*new(T), ErrCancelled)
}

// Version returns the document version whose text the answer's Spans
// refer to. It is the version the request was made at, unless the
// server had already been sent a newer text when the request went out
// (the client sends whole texts to a server that falls behind or wants
// them): then the request's offsets were moved to that text, as a
// buffer.Mark with bias After moves, and Version is the newer version.
// Read it once Done is closed.
func (p *Pending[T]) Version() int32 { return p.version.Load() }

// request queues a request about the document at its current version.
// params builds the request's parameters on the writer goroutine; its
// argument at turns a byte offset in the text of the request's version
// into a position in the text the server has. decode turns the raw
// answer into a T, given the text that answer's positions refer to and
// its version.
func request[T any](d *Document, method string, params func(at func(off int) Position) any, decode func(raw json.RawMessage, t *docsync.Text, v int32) (T, error)) *Pending[T] {
	return requestWith(d, method, params, false, decode)
}

// requestWith is request; with must set, an answer of null is an error
// and not the zero value.
func requestWith[T any](d *Document, method string, params func(at func(off int) Position) any, must bool, decode func(raw json.RawMessage, t *docsync.Text, v int32) (T, error)) *Pending[T] {
	v := d.sync.Version()
	if d.closed.Load() {
		return failed[T](v, ErrClosed)
	}
	tv, _ := d.textAt(v) // the current version is always kept
	c := d.c
	ctx, cancel := context.WithCancel(c.baseCtx)
	p := newPending[T](v)
	p.cancel = cancel
	if !c.enqueue(func(conn *jsonrpc.Conn) {
		if ctx.Err() != nil {
			p.finish(*new(T), ErrCancelled)
			return
		}
		w, t, lost := v, tv, false
		if s := d.sync.Sent(); !d.none && s > v {
			// The changes were folded into a newer whole text.
			w = s
			t, _ = d.textAt(w)
			lost = t == nil
		}
		at := func(off int) Position {
			if w != v {
				var ok bool
				if off, ok = d.sync.MapOffsetTo(v, w, off, buffer.After); !ok {
					lost = true
				}
			}
			if t == nil {
				return Position{}
			}
			return Position(t.Pos(off))
		}
		ps := params(at)
		if lost {
			// The text the offsets refer to is no longer kept.
			p.finish(*new(T), ErrContentModified)
			return
		}
		p.version.Store(w)
		var raw json.RawMessage
		jp, err := conn.Start(ctx, method, ps, &raw)
		if err != nil {
			cancel()
			p.finish(*new(T), mapErr(err))
			return
		}
		go func() {
			defer cancel()
			if err := jp.Wait(); err != nil {
				p.finish(*new(T), mapErr(err))
				return
			}
			if isNull(raw) {
				var err error
				if must {
					err = fmt.Errorf("lsp: %s: the server answered null", method)
				}
				p.finish(*new(T), err)
				return
			}
			res, err := decode(raw, t, w)
			if err != nil && !errors.Is(err, ErrTooLarge) {
				err = fmt.Errorf("lsp: %s: decoding the answer: %w", method, err)
			}
			p.finish(res, err)
		}()
	}) {
		cancel()
		p.finish(*new(T), c.closedErr())
	}
	return p
}

// posParams returns a params function for TextDocumentPositionParams at
// byte offset off, plus the given extra fields.
func (d *Document) posParams(off int, extra map[string]any) func(at func(int) Position) any {
	return func(at func(int) Position) any {
		p := map[string]any{"textDocument": map[string]any{"uri": d.uri}, "position": at(off)}
		for k, v := range extra {
			p[k] = v
		}
		return p
	}
}

// docDiagnostics hands diagnostics to an open document; it reports
// whether there was one.
func (c *Client) docDiagnostics(uri URI, version int32, ok bool, diags []Diagnostic) bool {
	d := c.doc(uri)
	if d == nil {
		return false
	}
	d.diagnostics(version, ok, diags)
	return true
}
