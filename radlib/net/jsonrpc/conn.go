package jsonrpc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"sync"
	"sync/atomic"
)

// Conn is a JSON-RPC 2.0 connection over a byte stream. Create one with
// New. Its methods are safe for concurrent use.
type Conn struct {
	rwc    io.ReadWriteCloser
	opt    Options
	reader *frameReader

	nextID atomic.Int64

	wsem chan struct{} // a one-slot semaphore that serializes writes
	wbuf []byte

	mu          sync.Mutex
	cond        *sync.Cond // signals queue space and shutdown
	pending     map[string]chan *wireMsg
	inflight    map[string]context.CancelFunc
	queue       []*work
	queuedBytes int
	running     int
	closed      bool
	cause       error // why the connection ended

	baseCtx    context.Context
	baseCancel context.CancelFunc
	closing    chan struct{} // closed when the connection starts to end
	done       chan struct{} // closed when every goroutine has returned
	wg         sync.WaitGroup
}

// wireMsg is any JSON-RPC message as read from the wire.
type wireMsg struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  *string         `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
}

// outRequest is an outgoing request or notification.
type outRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      *int64          `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// outResponse is an outgoing response. ID is always written (null when
// the request's ID could not be read).
type outResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
}

// work is a queued incoming request, notification or batch.
type work struct {
	reqs   []*Request
	ctxs   []context.Context
	errs   []outResponse // responses already decided (invalid elements)
	batch  bool
	size   int // counted against MaxQueuedBytes
	cancel []context.CancelFunc
	owns   []bool // whether reqs[i] holds its ID's inflight entry
}

// queuedOverhead is about what a queued request, or an answer to an
// invalid element of a batch, takes in memory beside its JSON text.
const queuedOverhead = 512

var jsonNull = json.RawMessage("null")

// New returns a connection over rwc and starts reading from it. opt may be
// nil for the defaults; New copies it. The Conn owns rwc and closes it
// when the connection ends.
func New(rwc io.ReadWriteCloser, opt *Options) *Conn {
	c := &Conn{
		rwc:      rwc,
		pending:  make(map[string]chan *wireMsg),
		inflight: make(map[string]context.CancelFunc),
		closing:  make(chan struct{}),
		done:     make(chan struct{}),
		wsem:     make(chan struct{}, 1),
	}
	if opt != nil {
		c.opt = *opt
	}
	c.opt.MaxMessageSize = limit(c.opt.MaxMessageSize, DefaultMaxMessageSize)
	c.opt.MaxBatch = limit(c.opt.MaxBatch, DefaultMaxBatch)
	c.opt.MaxConcurrent = limit(c.opt.MaxConcurrent, DefaultMaxConcurrent)
	c.opt.MaxQueuedBytes = limit(c.opt.MaxQueuedBytes, DefaultMaxQueuedBytes)
	c.cond = sync.NewCond(&c.mu)
	c.baseCtx, c.baseCancel = context.WithCancel(context.Background())
	c.reader = newFrameReader(rwc, c.opt.Framing, c.opt.MaxMessageSize)
	go c.readLoop()
	return c
}

// Close ends the connection: it closes the stream, fails calls that are
// waiting with ErrClosed and cancels the contexts of running handlers.
// It does not wait for handlers to return (a handler may call Close);
// wait on Done for that. Close returns the stream's Close error, or nil
// when the connection had already ended.
func (c *Conn) Close() error {
	return c.shutdown(ErrClosed)
}

// Done returns a channel that is closed when the connection has ended and
// its reading goroutine, all handlers and any cancel notifications being
// sent have returned.
func (c *Conn) Done() <-chan struct{} { return c.done }

// Err returns nil while the connection is open, and afterwards why it
// ended: ErrClosed after Close, io.EOF when the peer closed the stream
// cleanly, an error wrapping ErrTooLarge when a message was over the
// limit, or the read or write error.
func (c *Conn) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cause
}

// closedErr is the error returned to callers once the connection ended.
func (c *Conn) closedErr() error {
	cause := c.Err()
	if cause == nil || errors.Is(cause, ErrClosed) {
		return ErrClosed
	}
	return fmt.Errorf("%w: %w", ErrClosed, cause)
}

func (c *Conn) shutdown(cause error) error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	c.cause = cause
	c.queue = nil
	c.queuedBytes = 0
	c.cond.Broadcast()
	c.mu.Unlock()
	close(c.closing)
	c.baseCancel()
	return c.rwc.Close()
}

// Call sends a request and waits for its response. params is encoded with
// encoding/json and must encode to a JSON array or object; nil sends no
// params. When result is not nil the response's result is decoded into
// it.
//
// Call returns the peer's *Error when it answered with one, an error
// wrapping ctx.Err() when ctx is done first (sending Options.CancelMethod
// if set), or an error wrapping ErrClosed when the connection ends.
//
// ctx is also watched while the request waits behind another message
// being written. Once its own write has started, though, a stream that
// does not take the bytes (a peer that stopped reading) blocks Call, and
// every later write, until the write fails or Close is called: Close is
// the way out, as with any blocking io.Writer.
func (c *Conn) Call(ctx context.Context, method string, params, result any) error {
	calls := []BatchCall{{Method: method, Params: params, Result: result}}
	if err := c.send(ctx, calls, false); err != nil {
		return err
	}
	return calls[0].Err
}

// Notify sends a notification. params is as for Call. It returns nil once
// the message is written, an error wrapping ctx.Err() if ctx is done
// before its write starts (also while it waits behind another write), or
// an error wrapping ErrClosed. Once the write has started, ctx is no
// longer watched; see Call for a stream that does not take the bytes.
func (c *Conn) Notify(ctx context.Context, method string, params any) error {
	return c.send(ctx, []BatchCall{{Method: method, Params: params, Notify: true}}, false)
}

// Batch sends calls as one JSON-RPC batch and waits for every response.
// Each element's outcome is stored in its Err field (and Result). Batch
// itself returns an error only when the batch could not be sent or ctx
// ended or the connection closed before all responses arrived; elements
// still waiting then get the same error in Err. An empty batch sends
// nothing.
func (c *Conn) Batch(ctx context.Context, calls []BatchCall) error {
	if len(calls) == 0 {
		return nil
	}
	return c.send(ctx, calls, true)
}

func marshalParams(p any) (json.RawMessage, error) {
	if p == nil {
		return nil, nil
	}
	b, err := json.Marshal(p)
	if err != nil {
		return nil, fmt.Errorf("jsonrpc: encoding params: %w", err)
	}
	if bytes.Equal(b, jsonNull) {
		return nil, nil
	}
	if b[0] != '[' && b[0] != '{' {
		return nil, errors.New("jsonrpc: params must encode to a JSON array or object")
	}
	return b, nil
}

func (c *Conn) send(ctx context.Context, calls []BatchCall, batch bool) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("jsonrpc: %w", err)
	}
	msgs := make([]outRequest, len(calls))
	keys := make([]string, len(calls))
	chans := make([]chan *wireMsg, len(calls))
	for i := range calls {
		p, err := marshalParams(calls[i].Params)
		if err != nil {
			return err
		}
		msgs[i] = outRequest{JSONRPC: "2.0", Method: calls[i].Method, Params: p}
		if !calls[i].Notify {
			id := c.nextID.Add(1)
			msgs[i].ID = &id
			keys[i] = strconv.FormatInt(id, 10)
		}
	}
	var body []byte
	var err error
	if batch {
		body, err = json.Marshal(msgs)
	} else {
		body, err = json.Marshal(msgs[0])
	}
	if err != nil {
		return fmt.Errorf("jsonrpc: encoding request: %w", err)
	}

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return c.closedErr()
	}
	for i := range calls {
		if keys[i] != "" {
			chans[i] = make(chan *wireMsg, 1)
			c.pending[keys[i]] = chans[i]
		}
	}
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		for _, k := range keys {
			if k != "" {
				delete(c.pending, k)
			}
		}
		c.mu.Unlock()
	}()

	if err := c.write(ctx, body); err != nil {
		return err
	}
	for i := range calls {
		if chans[i] == nil {
			continue
		}
		select {
		case m := <-chans[i]:
			calls[i].Err = decodeResult(m, calls[i].Result)
		case <-ctx.Done():
			err := fmt.Errorf("jsonrpc: %s: %w", calls[i].Method, ctx.Err())
			c.abandon(calls[i:], keys[i:], chans[i:], err)
			return err
		case <-c.closing:
			err := c.closedErr()
			c.abandon(calls[i:], keys[i:], chans[i:], err)
			return err
		}
	}
	return nil
}

// abandon sets err on the calls not yet answered and, when ctx ended,
// tells the peer through CancelMethod.
func (c *Conn) abandon(calls []BatchCall, keys []string, chans []chan *wireMsg, err error) {
	var cancelIDs []string
	for i := range calls {
		if chans[i] == nil {
			continue
		}
		select {
		case m := <-chans[i]:
			calls[i].Err = decodeResult(m, calls[i].Result)
		default:
			calls[i].Err = err
			cancelIDs = append(cancelIDs, keys[i])
		}
	}
	if c.opt.CancelMethod == "" || errors.Is(err, ErrClosed) || len(cancelIDs) == 0 {
		return
	}
	// Best effort, off the caller's goroutine so Call returns promptly; the
	// write fails at once if the connection ends. Counted in wg (only
	// while open, so never after Done's Wait has begun).
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.wg.Add(1)
	c.mu.Unlock()
	go func() {
		defer c.wg.Done()
		for _, id := range cancelIDs {
			params := map[string]json.RawMessage{"id": json.RawMessage(id)}
			if c.Notify(context.Background(), c.opt.CancelMethod, params) != nil {
				return
			}
		}
	}()
}

func decodeResult(m *wireMsg, result any) error {
	if m.Error != nil {
		return m.Error
	}
	if result == nil {
		return nil
	}
	if err := json.Unmarshal(m.Result, result); err != nil {
		return fmt.Errorf("jsonrpc: decoding result: %w", err)
	}
	return nil
}

// write frames and writes one message, first waiting for the writes
// ahead of it unless ctx ends or the connection closes. A write error
// ends the connection.
func (c *Conn) write(ctx context.Context, msg []byte) error {
	select {
	case c.wsem <- struct{}{}:
	case <-ctx.Done():
		return fmt.Errorf("jsonrpc: %w", ctx.Err())
	case <-c.closing:
		return c.closedErr()
	}
	defer func() { <-c.wsem }()
	select {
	case <-c.closing:
		return c.closedErr()
	default:
	}
	c.wbuf = appendFrame(c.wbuf[:0], c.opt.Framing, msg)
	_, err := c.rwc.Write(c.wbuf)
	if cap(c.wbuf) > 64<<10 {
		c.wbuf = nil // do not pin a large buffer
	}
	if err != nil {
		c.shutdown(fmt.Errorf("jsonrpc: write: %w", err))
		return c.closedErr()
	}
	return nil
}

func (c *Conn) writeJSON(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		// Only outResponse values reach here, whose fields are raw JSON
		// already validated or produced by json.Marshal.
		b, _ = json.Marshal(outResponse{JSONRPC: "2.0", ID: jsonNull,
			Error: &Error{Code: CodeInternalError, Message: "jsonrpc: encoding response failed"}})
	}
	c.write(context.Background(), b) // a failure has ended the connection
}

func (c *Conn) readLoop() {
	defer func() {
		c.wg.Wait()
		close(c.done)
	}()
	for {
		msg, err := c.reader.next()
		if err != nil {
			if errors.Is(err, ErrTooLarge) {
				err = fmt.Errorf("jsonrpc: reading message: %w", err)
			}
			c.shutdown(err)
			return
		}
		if !c.handleMessage(msg) {
			return
		}
	}
}

func errResponse(id json.RawMessage, code int64, msg string) outResponse {
	if id == nil {
		id = jsonNull
	}
	return outResponse{JSONRPC: "2.0", ID: id, Error: &Error{Code: code, Message: msg}}
}

// handleMessage routes one message. It returns false once the
// connection has ended.
func (c *Conn) handleMessage(msg []byte) bool {
	trimmed := bytes.TrimLeft(msg, " \t\r\n")
	if len(trimmed) > 0 && trimmed[0] == '[' {
		return c.handleBatch(msg)
	}
	var m wireMsg
	if err := json.Unmarshal(msg, &m); err != nil {
		var se *json.SyntaxError
		if errors.As(err, &se) || len(trimmed) == 0 {
			c.writeJSON(errResponse(nil, CodeParseError, "parse error"))
		} else {
			c.writeJSON(errResponse(nil, CodeInvalidRequest, "invalid request"))
		}
		return true
	}
	req, resp := c.classify(&m)
	if req == nil {
		if resp != nil {
			c.writeJSON(resp)
		}
		return true
	}
	return c.enqueue(&work{reqs: []*Request{req}, size: len(msg)})
}

// handleBatch reads a batch array element by element, so the element
// count is checked before the elements are held in memory.
func (c *Conn) handleBatch(msg []byte) bool {
	dec := json.NewDecoder(bytes.NewReader(msg))
	if _, err := dec.Token(); err != nil {
		c.writeJSON(errResponse(nil, CodeParseError, "parse error"))
		return true
	}
	w := &work{batch: true, size: len(msg)}
	n := 0
	for dec.More() {
		n++
		if n > c.opt.MaxBatch {
			c.writeJSON(errResponse(nil, CodeInvalidRequest, "batch too large"))
			return true
		}
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			c.writeJSON(errResponse(nil, CodeParseError, "parse error"))
			return true
		}
		var m wireMsg
		if err := json.Unmarshal(raw, &m); err != nil {
			w.errs = append(w.errs, errResponse(nil, CodeInvalidRequest, "invalid request"))
			continue
		}
		req, resp := c.classify(&m)
		if req != nil {
			w.reqs = append(w.reqs, req)
		} else if resp != nil {
			w.errs = append(w.errs, *resp)
		}
	}
	if _, err := dec.Token(); err != nil || dec.More() {
		c.writeJSON(errResponse(nil, CodeParseError, "parse error"))
		return true
	}
	if _, err := dec.Token(); err != io.EOF {
		c.writeJSON(errResponse(nil, CodeParseError, "parse error"))
		return true
	}
	if n == 0 {
		c.writeJSON(errResponse(nil, CodeInvalidRequest, "empty batch"))
		return true
	}
	if len(w.reqs) == 0 && len(w.errs) == 0 {
		return true // only responses
	}
	return c.enqueue(w)
}

// validID reports whether raw is a JSON string, number or null.
func validID(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	switch raw[0] {
	case '"', 'n', '-', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		return true
	}
	return false
}

// classify turns a decoded message into a request to run, or delivers a
// response to its waiting call. For an invalid request it returns the
// error response to send.
func (c *Conn) classify(m *wireMsg) (*Request, *outResponse) {
	if m.Method == nil {
		if m.Result == nil && m.Error == nil {
			r := errResponse(nil, CodeInvalidRequest, "invalid request")
			if validID(m.ID) {
				r.ID = m.ID
			}
			return nil, &r
		}
		c.deliver(m)
		return nil, nil
	}
	if m.ID != nil && !validID(m.ID) {
		r := errResponse(nil, CodeInvalidRequest, "invalid request id")
		return nil, &r
	}
	// encoding/json hands "params": null to RawMessage as "null". Take it
	// as no params, before the check that params is structured: some
	// clients (LSP shutdown and exit) send it (#568).
	if bytes.Equal(m.Params, jsonNull) {
		m.Params = nil
	}
	if m.JSONRPC != "2.0" || (m.Params != nil && m.Params[0] != '[' && m.Params[0] != '{') {
		if m.ID == nil {
			return nil, nil // invalid notification: nothing to answer
		}
		r := errResponse(m.ID, CodeInvalidRequest, "invalid request")
		return nil, &r
	}
	req := &Request{Method: *m.Method, Params: m.Params, ID: m.ID, conn: c}
	if req.ID == nil && c.opt.CancelMethod != "" && req.Method == c.opt.CancelMethod {
		c.cancelInflight(req.Params)
		return nil, nil
	}
	return req, nil
}

// idKey is the key for an ID in the pending and inflight maps: its JSON
// text as received (a decoded string or number holds no white space), so
// 1 and 1.0 are different IDs.
func idKey(raw json.RawMessage) string { return string(raw) }

func (c *Conn) deliver(m *wireMsg) {
	if m.ID == nil {
		return
	}
	k := idKey(m.ID)
	c.mu.Lock()
	ch := c.pending[k]
	delete(c.pending, k)
	c.mu.Unlock()
	if ch != nil {
		ch <- m // buffered; each pending entry receives at most once
	}
}

func (c *Conn) cancelInflight(params json.RawMessage) {
	var p struct {
		ID json.RawMessage `json:"id"`
	}
	if json.Unmarshal(params, &p) != nil || p.ID == nil {
		return
	}
	k := idKey(p.ID)
	c.mu.Lock()
	cancel := c.inflight[k]
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// enqueue queues w for a handler, waiting for queue space. It returns
// false once the connection has ended.
func (c *Conn) enqueue(w *work) bool {
	w.size += queuedOverhead * (len(w.reqs) + len(w.errs))
	c.mu.Lock()
	defer c.mu.Unlock()
	for !c.closed && c.queuedBytes > 0 && w.size > c.opt.MaxQueuedBytes-c.queuedBytes {
		c.cond.Wait()
	}
	if c.closed {
		return false
	}
	for _, r := range w.reqs {
		ctx, cancel := context.WithCancel(c.baseCtx)
		w.ctxs = append(w.ctxs, ctx)
		w.cancel = append(w.cancel, cancel)
		// With a duplicate ID (a peer error) the first request keeps
		// the entry, so a cancel reaches the earliest one.
		own := false
		if r.ID != nil {
			if _, dup := c.inflight[idKey(r.ID)]; !dup {
				c.inflight[idKey(r.ID)] = cancel
				own = true
			}
		}
		w.owns = append(w.owns, own)
	}
	c.queue = append(c.queue, w)
	c.queuedBytes += w.size
	if c.running < c.opt.MaxConcurrent {
		c.running++
		c.wg.Add(1)
		go c.worker()
	}
	return true
}

func (c *Conn) worker() {
	defer c.wg.Done()
	for {
		c.mu.Lock()
		if c.closed || len(c.queue) == 0 {
			c.running--
			c.mu.Unlock()
			return
		}
		w := c.queue[0]
		c.queue[0] = nil
		c.queue = c.queue[1:]
		c.queuedBytes -= w.size
		c.cond.Broadcast()
		c.mu.Unlock()
		c.run(w)
	}
}

func (c *Conn) run(w *work) {
	var out []outResponse
	for i, r := range w.reqs {
		resp, ok := c.call(w.ctxs[i], r)
		w.cancel[i]()
		if w.owns[i] {
			c.mu.Lock()
			delete(c.inflight, idKey(r.ID))
			c.mu.Unlock()
		}
		if ok {
			out = append(out, resp)
		}
	}
	out = append(out, w.errs...)
	if len(out) == 0 {
		return
	}
	if w.batch {
		c.writeJSON(out)
	} else {
		c.writeJSON(out[0])
	}
}

// call runs the handler for one request. ok is false for notifications.
func (c *Conn) call(ctx context.Context, r *Request) (resp outResponse, ok bool) {
	var result any
	var err error
	if c.opt.Handler != nil {
		result, err = c.opt.Handler.Handle(ctx, r)
	} else {
		err = &Error{Code: CodeMethodNotFound, Message: "method not found"}
	}
	if r.ID == nil {
		return outResponse{}, false
	}
	resp = outResponse{JSONRPC: "2.0", ID: r.ID}
	if err != nil {
		var e *Error
		if !errors.As(err, &e) {
			e = &Error{Code: CodeInternalError, Message: err.Error()}
		}
		resp.Error = e
		return resp, true
	}
	b, err := json.Marshal(result)
	if err != nil {
		resp.Error = &Error{Code: CodeInternalError, Message: "jsonrpc: encoding result: " + err.Error()}
		return resp, true
	}
	resp.Result = b
	return resp, true
}

// limit resolves a limit option: zero means def, a negative value no
// limit.
func limit(v, def int) int {
	switch {
	case v == 0:
		return def
	case v < 0:
		return math.MaxInt
	}
	return v
}
