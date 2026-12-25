// Package websocket implements WebSocket (RFC 6455) with permessage-deflate
// compression (RFC 7692): a client (Dialer) and a server side (Upgrader,
// for net/http handlers). The client's opening handshake goes through a
// net/http RoundTripper, so proxies, TLS and dialing are whatever that
// transport does.
//
// A Conn supports one concurrent reader and any number of concurrent
// writers. Pings are answered automatically while reading.
//
// # Quick start
//
//	c, _, err := websocket.Dial(ctx, "wss://example.com/chat")
//	if err != nil { ... }
//	defer c.CloseNow()
//	c.WriteMessage(websocket.Text, []byte("hello"))
//	typ, msg, err := c.ReadMessage()
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
package websocket

import (
	"bufio"
	"bytes"
	"compress/flate"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/internal/redact"
)

// MessageType is the kind of a data message.
type MessageType int

// Message types: Text holds UTF-8, Binary any bytes.
const (
	Text   MessageType = 1
	Binary MessageType = 2
)

const (
	opContinuation = 0x0
	opText         = 0x1
	opBinary       = 0x2
	opClose        = 0x8
	opPing         = 0x9
	opPong         = 0xa
)

// Close status codes (RFC 6455 7.4.1).
const (
	StatusNormal          = 1000
	StatusGoingAway       = 1001
	StatusProtocolError   = 1002
	StatusUnsupportedData = 1003
	StatusNoStatus        = 1005 // never sent; no code in the close frame
	StatusAbnormal        = 1006 // never sent; connection dropped
	StatusInvalidPayload  = 1007
	StatusPolicyViolation = 1008
	StatusTooBig          = 1009
	StatusMandatoryExt    = 1010
	StatusInternalError   = 1011
)

// CloseError is returned by reads after the peer closed the connection.
type CloseError struct {
	Code   int
	Reason string
}

// Error returns the error message.
func (e *CloseError) Error() string {
	if e.Reason == "" {
		return "websocket: closed: " + strconv.Itoa(e.Code)
	}
	return "websocket: closed: " + strconv.Itoa(e.Code) + " " + e.Reason
}

// ErrClosed is returned when writing after Close, and when reading after
// the connection was closed locally. It also matches net.ErrClosed, so
// errors.Is(err, net.ErrClosed) works as it does for a net.Conn.
var ErrClosed error = closedError{}

// closedError is ErrClosed's type. It keeps ErrClosed's message and
// identity (err == ErrClosed still holds) while matching net.ErrClosed.
type closedError struct{}

func (closedError) Error() string        { return "websocket: connection closed" }
func (closedError) Is(target error) bool { return target == net.ErrClosed }

// ErrBadHandshake is wrapped by Dial when the server's response is not a
// valid WebSocket handshake; the response is returned alongside.
var ErrBadHandshake = errors.New("websocket: bad handshake")

const guid = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

// AcceptKey computes Sec-WebSocket-Accept for a key.
func AcceptKey(key string) string {
	h := sha1.Sum([]byte(key + guid))
	return base64.StdEncoding.EncodeToString(h[:])
}

// Dialer opens WebSocket connections. The zero value is usable.
type Dialer struct {
	// Transport performs the opening handshake. It must return the
	// connection in the Body of a 101 response, as *http.Transport does.
	// Default http.DefaultTransport.
	Transport http.RoundTripper
	// Jar, if set, supplies cookies for the handshake and stores the ones
	// it sets.
	Jar http.CookieJar
	// Header is added to the handshake request (for example Origin).
	Header http.Header
	// Subprotocols are offered in Sec-WebSocket-Protocol.
	Subprotocols []string
	// Compression offers permessage-deflate.
	Compression bool
	// CompressionLevel for outgoing messages (compress/flate levels).
	// Default flate.BestSpeed.
	CompressionLevel int
	// MaxMessageSize bounds a received message after decompression, in
	// bytes; a larger one gives ErrTooLarge. Zero means 32 MiB. A negative value means no limit, for a
	// trusted peer only: a peer can then send one message, or a
	// compressed message of a few KiB, that ReadMessage holds in memory
	// until the process runs out.
	MaxMessageSize int64
	// HandshakeTimeout bounds the opening handshake. Default 30s.
	HandshakeTimeout time.Duration
}

// Dial opens a connection to a ws:// or wss:// URL. On a failed handshake
// the response, if any, is returned with its body read and closed.
func (d *Dialer) Dial(ctx context.Context, rawURL string) (*Conn, *http.Response, error) {
	u, err := redact.Parse(rawURL)
	if err != nil {
		return nil, nil, err
	}
	switch u.Scheme {
	case "ws":
		u.Scheme = "http"
	case "wss":
		u.Scheme = "https"
	case "http", "https":
	default:
		return nil, nil, fmt.Errorf("websocket: unsupported scheme %q", u.Scheme)
	}
	if u.Fragment != "" {
		return nil, nil, errors.New("websocket: URL must not have a fragment")
	}
	timeout := d.HandshakeTimeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	hctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var keyRaw [16]byte
	rand.Read(keyRaw[:])
	key := base64.StdEncoding.EncodeToString(keyRaw[:])
	req, err := http.NewRequestWithContext(hctx, "GET", u.String(), nil)
	if err != nil {
		return nil, nil, err
	}
	for k, vs := range d.Header {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Sec-WebSocket-Key", key)
	req.Header.Set("Sec-WebSocket-Version", "13")
	if len(d.Subprotocols) > 0 {
		req.Header.Set("Sec-WebSocket-Protocol", strings.Join(d.Subprotocols, ", "))
	}
	if d.Compression {
		req.Header.Set("Sec-WebSocket-Extensions", "permessage-deflate; client_no_context_takeover")
	}
	if d.Jar != nil {
		for _, c := range d.Jar.Cookies(u) {
			req.AddCookie(c)
		}
	}
	tr := d.Transport
	if tr == nil {
		tr = http.DefaultTransport
	}
	resp, err := tr.RoundTrip(req)
	if err != nil {
		return nil, nil, err
	}
	if d.Jar != nil {
		if rc := resp.Cookies(); len(rc) > 0 {
			d.Jar.SetCookies(u, rc)
		}
	}
	fail := func(format string, args ...any) (*Conn, *http.Response, error) {
		if resp.StatusCode != http.StatusSwitchingProtocols {
			io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		}
		resp.Body.Close()
		return nil, resp, fmt.Errorf("%w: %s", ErrBadHandshake, fmt.Sprintf(format, args...))
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		return fail("status %d %s", resp.StatusCode, http.StatusText(resp.StatusCode))
	}
	if !tokenListContains(resp.Header.Values("Upgrade"), "websocket") {
		return fail("missing Upgrade: websocket")
	}
	if !tokenListContains(resp.Header.Values("Connection"), "upgrade") {
		return fail("missing Connection: upgrade")
	}
	if resp.Header.Get("Sec-WebSocket-Accept") != AcceptKey(key) {
		return fail("wrong Sec-WebSocket-Accept")
	}
	proto := resp.Header.Get("Sec-WebSocket-Protocol")
	if proto != "" {
		ok := false
		for _, p := range d.Subprotocols {
			ok = ok || p == proto
		}
		if !ok {
			return fail("server chose subprotocol %q that was not offered", proto)
		}
	}
	var ext *deflateParams
	if exts := resp.Header.Values("Sec-WebSocket-Extensions"); len(exts) > 0 {
		ext, err = parseExtensions(exts, d.Compression)
		if err != nil {
			return fail("%v", err)
		}
	}
	rwc, ok := resp.Body.(io.ReadWriteCloser)
	if !ok {
		return fail("transport did not return a writable body for 101")
	}
	c := newConn(rwc, true, proto, ext, d.CompressionLevel, d.MaxMessageSize)
	return c, resp, nil
}

// Dial opens a connection with the zero Dialer.
func Dial(ctx context.Context, url string) (*Conn, *http.Response, error) {
	var d Dialer
	return d.Dial(ctx, url)
}

func tokenListContains(vs []string, tok string) bool {
	for _, v := range vs {
		for _, part := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(part), tok) {
				return true
			}
		}
	}
	return false
}

type deflateParams struct {
	serverNoContext bool
	clientNoContext bool
	windowBits      int // server_max_window_bits below 15 that a server agreed to
}

func parseExtensions(vs []string, offered bool) (*deflateParams, error) {
	var p *deflateParams
	for _, v := range vs {
		for _, ext := range strings.Split(v, ",") {
			parts := strings.Split(ext, ";")
			name := strings.TrimSpace(parts[0])
			if name == "" {
				continue
			}
			if name != "permessage-deflate" || !offered {
				return nil, fmt.Errorf("server accepted extension %q that was not offered", name)
			}
			if p != nil {
				return nil, errors.New("permessage-deflate accepted twice")
			}
			p = &deflateParams{clientNoContext: true}
			seen := map[string]bool{}
			for _, param := range parts[1:] {
				k, val, hasVal := strings.Cut(strings.TrimSpace(param), "=")
				k = strings.TrimSpace(k)
				val = strings.Trim(strings.TrimSpace(val), `"`)
				if seen[k] {
					return nil, fmt.Errorf("duplicate parameter %q", k)
				}
				seen[k] = true
				switch k {
				case "server_no_context_takeover":
					if hasVal {
						return nil, errors.New("server_no_context_takeover takes no value")
					}
					p.serverNoContext = true
				case "client_no_context_takeover":
					if hasVal {
						return nil, errors.New("client_no_context_takeover takes no value")
					}
				case "server_max_window_bits":
					n, err := strconv.Atoi(val)
					if err != nil || n < 8 || n > 15 {
						return nil, errors.New("bad server_max_window_bits")
					}
					// Any window up to 15 bits decodes with a 32 KiB window.
				case "client_max_window_bits":
					// We did not offer it, so the server must not send it.
					return nil, errors.New("client_max_window_bits was not offered")
				default:
					return nil, fmt.Errorf("unknown permessage-deflate parameter %q", k)
				}
			}
		}
	}
	return p, nil
}

// Conn is a WebSocket connection. Close takes a status code and reason,
// so Conn is not an io.Closer; use CloseNow where one is needed.
type Conn struct {
	rwc      io.ReadWriteCloser
	br       *bufio.Reader
	client   bool
	protocol string
	maxMsg   int64

	deflate *deflateParams
	comp    *compressor
	decomp  *decompressor

	wmu       sync.Mutex // serializes frames on the wire
	wbuf      []byte
	closeSent bool
	werr      error

	msgMu     sync.Mutex // held while a fragmented message is being written
	readMu    sync.Mutex
	reader    *messageReader // current message
	rerr      error
	closeOnce sync.Once
	closed    chan struct{}

	pongMu      sync.Mutex
	pongHandler func(data []byte)
	pingHandler func(data []byte)
}

func newConn(rwc io.ReadWriteCloser, client bool, protocol string, ext *deflateParams, level int, maxMsg int64) *Conn {
	switch {
	case maxMsg == 0:
		maxMsg = 32 << 20
	case maxMsg < 0:
		maxMsg = math.MaxInt64 // no limit
	}
	c := &Conn{rwc: rwc, br: bufio.NewReaderSize(rwc, 16<<10), client: client, protocol: protocol, maxMsg: maxMsg, deflate: ext, closed: make(chan struct{})}
	if ext != nil {
		outTakeover, inTakeover := !ext.serverNoContext, !ext.clientNoContext
		if client {
			outTakeover, inTakeover = inTakeover, outTakeover
		}
		if ext.windowBits != 0 && !client {
			level = flate.HuffmanOnly
		}
		c.comp = newCompressor(level, outTakeover)
		c.decomp = newDecompressor(inTakeover)
	}
	return c
}

// Subprotocol returns the subprotocol the server chose, or "".
func (c *Conn) Subprotocol() string { return c.protocol }

// Compressed reports whether permessage-deflate was negotiated.
func (c *Conn) Compressed() bool { return c.deflate != nil }

// SetPongHandler sets a function called with the payload of each pong.
func (c *Conn) SetPongHandler(h func(data []byte)) {
	c.pongMu.Lock()
	c.pongHandler = h
	c.pongMu.Unlock()
}

// SetPingHandler replaces the default ping handling (an automatic pong).
// The handler runs on the reading goroutine.
func (c *Conn) SetPingHandler(h func(data []byte)) {
	c.pongMu.Lock()
	c.pingHandler = h
	c.pongMu.Unlock()
}

func maskBytes(key [4]byte, pos int, b []byte) int {
	// Word at a time once aligned to the key.
	i := 0
	for ; i < len(b) && (pos+i)&3 != 0; i++ {
		b[i] ^= key[(pos+i)&3]
	}
	k := uint64(binary.LittleEndian.Uint32(key[:]))
	k |= k << 32
	for ; i+8 <= len(b); i += 8 {
		v := binary.LittleEndian.Uint64(b[i:])
		binary.LittleEndian.PutUint64(b[i:], v^k)
	}
	for ; i < len(b); i++ {
		b[i] ^= key[(pos+i)&3]
	}
	return pos + len(b)
}

// writeFrame writes one frame. wmu must be held.
func (c *Conn) writeFrameLocked(fin bool, rsv1 bool, op byte, payload []byte) error {
	if c.werr != nil {
		return c.werr
	}
	if c.closeSent {
		return ErrClosed
	}
	b := c.wbuf[:0]
	h0 := op
	if fin {
		h0 |= 0x80
	}
	if rsv1 {
		h0 |= 0x40
	}
	b = append(b, h0)
	var m byte
	if c.client {
		m = 0x80
	}
	n := len(payload)
	switch {
	case n <= 125:
		b = append(b, m|byte(n))
	case n <= 0xffff:
		b = append(b, m|126, byte(n>>8), byte(n))
	default:
		b = append(b, m|127)
		b = binary.BigEndian.AppendUint64(b, uint64(n))
	}
	if c.client {
		var key [4]byte
		rand.Read(key[:])
		b = append(b, key[:]...)
		start := len(b)
		b = append(b, payload...)
		maskBytes(key, 0, b[start:])
	} else {
		b = append(b, payload...)
	}
	if cap(b) <= 64<<10 {
		c.wbuf = b
	}
	if _, err := c.rwc.Write(b); err != nil {
		c.werr = err
		return err
	}
	if op == opClose {
		c.closeSent = true
	}
	return nil
}

// WriteMessage sends a whole message.
func (c *Conn) WriteMessage(typ MessageType, data []byte) error {
	if typ != Text && typ != Binary {
		return errors.New("websocket: bad message type")
	}
	if typ == Text && !utf8.Valid(data) {
		return errors.New("websocket: text message is not valid UTF-8")
	}
	c.msgMu.Lock()
	defer c.msgMu.Unlock()
	rsv1 := false
	if c.comp != nil && len(data) > 0 {
		data = c.comp.compress(data)
		rsv1 = true
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	return c.writeFrameLocked(true, rsv1, byte(typ), data)
}

// NextWriter returns a writer for a message sent in fragments: each Write
// becomes a frame, and Close sends the final one. Compressed connections
// buffer the message and send it on Close. Other writers wait until it is
// closed; control frames may still be sent between fragments.
func (c *Conn) NextWriter(typ MessageType) (io.WriteCloser, error) {
	if typ != Text && typ != Binary {
		return nil, errors.New("websocket: bad message type")
	}
	c.msgMu.Lock()
	return &messageWriter{c: c, op: byte(typ)}, nil
}

type messageWriter struct {
	c      *Conn
	op     byte
	buf    []byte // compressed connections buffer the message
	closed bool
	sent   bool
}

func (w *messageWriter) Write(p []byte) (int, error) {
	if w.closed {
		return 0, ErrClosed
	}
	if w.c.comp != nil || w.op == opText {
		// Text must be validated as a whole; compression needs the whole
		// message for one deflate stream.
		w.buf = append(w.buf, p...)
		if int64(len(w.buf)) > 1<<30 {
			return 0, errors.New("websocket: message too large to buffer")
		}
		return len(p), nil
	}
	op := w.op
	if w.sent {
		op = opContinuation
	}
	w.c.wmu.Lock()
	err := w.c.writeFrameLocked(false, false, op, p)
	w.c.wmu.Unlock()
	if err != nil {
		return 0, err
	}
	w.sent = true
	return len(p), nil
}

func (w *messageWriter) Close() error {
	if w.closed {
		return nil
	}
	w.closed = true
	defer w.c.msgMu.Unlock()
	if w.op == opText && !utf8.Valid(w.buf) {
		return errors.New("websocket: text message is not valid UTF-8")
	}
	data := w.buf
	rsv1 := false
	if w.c.comp != nil && len(data) > 0 {
		data = w.c.comp.compress(data)
		rsv1 = true
	}
	op := w.op
	if w.sent {
		op = opContinuation
	}
	w.c.wmu.Lock()
	defer w.c.wmu.Unlock()
	return w.c.writeFrameLocked(true, rsv1, op, data)
}

// Ping sends a ping with up to 125 bytes of data.
func (c *Conn) Ping(data []byte) error {
	if len(data) > 125 {
		return errors.New("websocket: ping payload over 125 bytes")
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	return c.writeFrameLocked(true, false, opPing, data)
}

func closePayload(code int, reason string) []byte {
	if code == StatusNoStatus || code == 0 {
		return nil
	}
	if len(reason) > 123 {
		reason = reason[:123]
		for !utf8.ValidString(reason) {
			reason = reason[:len(reason)-1]
		}
	}
	p := binary.BigEndian.AppendUint16(nil, uint16(code))
	return append(p, reason...)
}

// Close sends a close frame with code and reason, waits up to timeout for
// the peer's close frame (when no other goroutine is reading), and closes
// the connection.
func (c *Conn) Close(code int, reason string) error {
	return c.CloseTimeout(code, reason, 5*time.Second)
}

// closeJoinGrace bounds the wait for the draining goroutine after a
// timeout has shut the connection down.
const closeJoinGrace = 250 * time.Millisecond

// CloseTimeout is Close with an explicit wait for the peer's reply. When
// the wait times out the connection is closed and the draining read is
// waited for for a short grace period; this relies on closing the
// underlying connection unblocking its Read (true of net.Conn) and on a
// ping handler returning. A read that is still stuck after the grace
// period is left to finish alone and releases the read lock when it does.
func (c *Conn) CloseTimeout(code int, reason string, timeout time.Duration) error {
	if code != StatusNoStatus && !validSendCode(code) {
		return fmt.Errorf("websocket: invalid close code %d", code)
	}
	c.wmu.Lock()
	err := c.writeFrameLocked(true, false, opClose, closePayload(code, reason))
	c.wmu.Unlock()
	if err == nil && c.readMu.TryLock() {
		// Drain until the peer's close frame arrives. The goroutine owns
		// readMu from here and releases it when it leaves.
		done := make(chan struct{})
		go func() {
			defer c.readMu.Unlock()
			defer close(done)
			// The rest of a message the caller was reading comes first.
			// Its reader then reports ErrClosed, not io.EOF: the caller did
			// not get the whole message.
			mr := c.reader
			cut := mr != nil && !mr.done
			if err := c.finishReaderLocked(); err != nil {
				return
			}
			if cut {
				mr.err = ErrClosed
			}
			for {
				_, r, err := c.nextFrameMessage()
				if err != nil {
					return
				}
				// A data message that arrives while closing: discard its
				// payload, or the next read would take it for a header.
				if _, err := io.Copy(io.Discard, lockedReader{r.(*messageReader)}); err != nil {
					return
				}
			}
		}()
		t := time.NewTimer(timeout)
		select {
		case <-done:
		case <-t.C:
			// Closing the connection unblocks the reader. Wait for it to
			// leave, so no later reader races it, but not for long: a Close
			// that does not interrupt Read, or a blocked ping handler, must
			// not hang CloseTimeout. Then the goroutine still holds readMu
			// and releases it when it returns.
			c.shutdown()
			g := time.NewTimer(closeJoinGrace)
			select {
			case <-done:
			case <-g.C:
			}
			g.Stop()
		}
		t.Stop()
	}
	c.shutdown()
	if err == ErrClosed {
		return nil
	}
	return err
}

func (c *Conn) shutdown() {
	c.closeOnce.Do(func() {
		close(c.closed)
		c.rwc.Close()
	})
}

// CloseNow closes the connection without a closing handshake.
func (c *Conn) CloseNow() error {
	c.shutdown()
	return nil
}

func validSendCode(code int) bool {
	switch {
	case code >= 3000 && code <= 4999:
		return true
	case code >= 1000 && code <= 1014:
		return code != 1004 && code != 1005 && code != 1006
	}
	return false
}

func validRecvCode(code int) bool { return validSendCode(code) }

// ReadMessage reads a whole message.
func (c *Conn) ReadMessage() (MessageType, []byte, error) {
	typ, r, err := c.NextReader()
	if err != nil {
		return 0, nil, err
	}
	var buf bytes.Buffer
	_, err = buf.ReadFrom(r)
	return typ, buf.Bytes(), err
}

// NextReader returns a reader for the next message. The previous reader
// is invalidated. Control frames are handled while reading.
func (c *Conn) NextReader() (MessageType, io.Reader, error) {
	c.readMu.Lock()
	defer c.readMu.Unlock()
	if err := c.finishReaderLocked(); err != nil {
		return 0, nil, err
	}
	return c.nextFrameMessage()
}

// finishReaderLocked discards the rest of the message being read, so the
// next frame header is the next thing on the wire. readMu must be held.
func (c *Conn) finishReaderLocked() error {
	if c.reader != nil && !c.reader.done {
		if _, err := io.Copy(io.Discard, lockedReader{c.reader}); err != nil {
			return err
		}
	}
	return nil
}

// nextFrameMessage reads frames until a data frame starts a message.
// readMu must be held.
func (c *Conn) nextFrameMessage() (MessageType, io.Reader, error) {
	for {
		if c.rerr != nil {
			return 0, nil, c.rerr
		}
		h, err := c.readHeader()
		if err != nil {
			return 0, nil, c.failRead(err)
		}
		switch h.op {
		case opText, opBinary:
			mr := &messageReader{c: c, typ: MessageType(h.op), utf8: h.op == opText, left: h.length, fin: h.fin, compressed: h.rsv1, masked: h.masked, key: h.key}
			c.reader = mr
			if h.rsv1 {
				mr.src = &frameSource{mr: mr}
				mr.inflate = c.decomp.start(mr.src)
			}
			return mr.typ, mr, nil
		case opContinuation:
			return 0, nil, c.failRead(protocolError("continuation frame without a message"))
		default:
			if err := c.handleControl(h); err != nil {
				return 0, nil, c.failRead(err)
			}
		}
	}
}

type frameHeader struct {
	fin, rsv1 bool
	op        byte
	length    int64
	masked    bool
	key       [4]byte
}

type protocolError string

func (e protocolError) Error() string { return "websocket: protocol error: " + string(e) }

type payloadError string

func (e payloadError) Error() string { return "websocket: invalid payload: " + string(e) }

// ErrTooLarge is returned by ReadMessage and NextReader's reader for a
// message over the Dialer's or Upgrader's MaxMessageSize. The connection
// is closed with StatusTooBig.
var ErrTooLarge = errors.New("websocket: message too large")

func (c *Conn) readHeader() (frameHeader, error) {
	var h frameHeader
	var b [2]byte
	if _, err := io.ReadFull(c.br, b[:]); err != nil {
		return h, err
	}
	h.fin = b[0]&0x80 != 0
	h.rsv1 = b[0]&0x40 != 0
	h.op = b[0] & 0x0f
	if b[0]&0x30 != 0 {
		return h, protocolError("reserved bits set")
	}
	if h.rsv1 && (c.deflate == nil || (h.op != opText && h.op != opBinary)) {
		return h, protocolError("RSV1 set without permessage-deflate")
	}
	h.masked = b[1]&0x80 != 0
	if h.masked == c.client {
		if c.client {
			return h, protocolError("masked frame from server")
		}
		return h, protocolError("unmasked frame from client")
	}
	n := int64(b[1] & 0x7f)
	switch n {
	case 126:
		var e [2]byte
		if _, err := io.ReadFull(c.br, e[:]); err != nil {
			return h, unexpected(err)
		}
		n = int64(binary.BigEndian.Uint16(e[:]))
	case 127:
		var e [8]byte
		if _, err := io.ReadFull(c.br, e[:]); err != nil {
			return h, unexpected(err)
		}
		v := binary.BigEndian.Uint64(e[:])
		if v>>63 != 0 {
			return h, protocolError("frame length has the high bit set")
		}
		n = int64(v)
	}
	h.length = n
	if h.masked {
		if _, err := io.ReadFull(c.br, h.key[:]); err != nil {
			return h, unexpected(err)
		}
	}
	switch h.op {
	case opContinuation, opText, opBinary:
	case opClose, opPing, opPong:
		if !h.fin {
			return h, protocolError("fragmented control frame")
		}
		if n > 125 {
			return h, protocolError("control frame over 125 bytes")
		}
	default:
		return h, protocolError("unknown opcode " + strconv.Itoa(int(h.op)))
	}
	return h, nil
}

func unexpected(err error) error {
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}

func (c *Conn) readPayload(h frameHeader, n int64) ([]byte, error) {
	p := make([]byte, n)
	if _, err := io.ReadFull(c.br, p); err != nil {
		return nil, unexpected(err)
	}
	if h.masked {
		maskBytes(h.key, 0, p)
	}
	return p, nil
}

func (c *Conn) handleControl(h frameHeader) error {
	p, err := c.readPayload(h, h.length)
	if err != nil {
		return err
	}
	switch h.op {
	case opPing:
		c.pongMu.Lock()
		ph := c.pingHandler
		c.pongMu.Unlock()
		if ph != nil {
			ph(p)
			return nil
		}
		c.wmu.Lock()
		err := c.writeFrameLocked(true, false, opPong, p)
		c.wmu.Unlock()
		if err == ErrClosed {
			err = nil
		}
		return err
	case opPong:
		c.pongMu.Lock()
		ph := c.pongHandler
		c.pongMu.Unlock()
		if ph != nil {
			ph(p)
		}
		return nil
	case opClose:
		ce := &CloseError{Code: StatusNoStatus}
		switch {
		case len(p) == 1:
			return protocolError("close frame with 1-byte payload")
		case len(p) >= 2:
			ce.Code = int(binary.BigEndian.Uint16(p))
			if !validRecvCode(ce.Code) {
				return protocolError("invalid close code " + strconv.Itoa(ce.Code))
			}
			if !utf8.Valid(p[2:]) {
				return payloadError("close reason is not UTF-8")
			}
			ce.Reason = string(p[2:])
		}
		// Echo the close (RFC 6455 5.5.1) and drop the connection.
		c.wmu.Lock()
		reply := closePayload(ce.Code, "")
		if ce.Code == StatusNoStatus {
			reply = nil
		}
		c.writeFrameLocked(true, false, opClose, reply)
		c.wmu.Unlock()
		c.rerr = ce
		c.shutdown()
		return ce
	}
	return nil
}

// failRead records a read error, sends the matching close frame for
// protocol violations, and closes the connection.
func (c *Conn) failRead(err error) error {
	if c.rerr != nil {
		return c.rerr
	}
	var code int
	var pe protocolError
	var ye payloadError
	switch {
	case errors.As(err, &pe):
		code = StatusProtocolError
	case errors.As(err, &ye):
		code = StatusInvalidPayload
	case err == ErrTooLarge:
		code = StatusTooBig
	}
	if code != 0 {
		c.wmu.Lock()
		c.writeFrameLocked(true, false, opClose, closePayload(code, ""))
		c.wmu.Unlock()
	}
	if _, isClose := err.(*CloseError); !isClose && (err == io.EOF || err == io.ErrUnexpectedEOF) {
		err = &CloseError{Code: StatusAbnormal}
	}
	select {
	case <-c.closed:
		if _, isClose := err.(*CloseError); !isClose {
			err = ErrClosed
		}
	default:
	}
	c.rerr = err
	c.shutdown()
	return err
}

type messageReader struct {
	c          *Conn
	typ        MessageType
	utf8       bool
	left       int64 // bytes left in the current frame
	fin        bool  // current frame is the last
	compressed bool
	maskPos    int
	key        [4]byte
	masked     bool
	total      int64
	done       bool
	err        error
	partial    []byte // incomplete UTF-8 sequence carried between reads
	src        *frameSource
	inflate    io.Reader
}

// rawRead reads frame payload bytes of the message, crossing continuation
// frames and handling interleaved control frames. It returns io.EOF at
// the end of the message.
func (mr *messageReader) rawRead(p []byte) (int, error) {
	c := mr.c
	for mr.left == 0 {
		if mr.fin {
			return 0, io.EOF
		}
		h, err := c.readHeader()
		if err != nil {
			return 0, c.failRead(err)
		}
		switch h.op {
		case opContinuation:
			if h.rsv1 {
				return 0, c.failRead(protocolError("RSV1 on a continuation frame"))
			}
			mr.left, mr.fin, mr.masked, mr.key, mr.maskPos = h.length, h.fin, h.masked, h.key, 0
		case opText, opBinary:
			return 0, c.failRead(protocolError("new message before the previous one ended"))
		default:
			if err := c.handleControl(h); err != nil {
				return 0, c.failRead(err)
			}
		}
	}
	if int64(len(p)) > mr.left {
		p = p[:mr.left]
	}
	n, err := c.br.Read(p)
	if mr.masked {
		mr.maskPos = maskBytes(mr.key, mr.maskPos, p[:n])
	}
	mr.left -= int64(n)
	if err != nil {
		return n, c.failRead(unexpected(err))
	}
	return n, nil
}

// Read holds readMu, so CloseTimeout does not start draining c.br while
// a goroutine is in the middle of a message.
func (mr *messageReader) Read(p []byte) (int, error) {
	mr.c.readMu.Lock()
	defer mr.c.readMu.Unlock()
	return mr.readLocked(p)
}

// lockedReader reads a messageReader whose caller already holds readMu.
type lockedReader struct{ mr *messageReader }

func (r lockedReader) Read(p []byte) (int, error) { return r.mr.readLocked(p) }

// readLocked is Read; readMu must be held.
func (mr *messageReader) readLocked(p []byte) (int, error) {
	if mr.err != nil {
		return 0, mr.err
	}
	if mr.c.reader != mr {
		return 0, errors.New("websocket: reader used after NextReader")
	}
	var n int
	var err error
	if mr.compressed {
		n, err = mr.inflate.Read(p)
		if err == io.EOF {
			// A sender may end the deflate stream early (BFINAL); consume
			// the rest of the message's frames either way.
			if _, derr := io.Copy(io.Discard, mr.src); derr != nil {
				err = derr
			}
		} else if err != nil && mr.c.rerr == nil {
			err = mr.c.failRead(payloadError("bad deflate data: " + err.Error()))
		}
	} else {
		n, err = mr.rawRead(p)
	}
	mr.total += int64(n)
	if mr.total > mr.c.maxMsg {
		mr.err = mr.c.failRead(ErrTooLarge)
		return 0, mr.err
	}
	if mr.utf8 && n > 0 {
		if verr := mr.checkUTF8(p[:n], err == io.EOF); verr != nil {
			mr.err = mr.c.failRead(verr)
			return 0, mr.err
		}
	} else if mr.utf8 && err == io.EOF && len(mr.partial) > 0 {
		mr.err = mr.c.failRead(payloadError("text message is not UTF-8"))
		return 0, mr.err
	}
	if err != nil {
		mr.err = err
		if err == io.EOF {
			mr.done = true
		}
	}
	return n, err
}

// checkUTF8 validates text incrementally so invalid data fails fast.
func (mr *messageReader) checkUTF8(p []byte, final bool) error {
	b := append(mr.partial, p...)
	i := 0
	for i < len(b) {
		if b[i] < utf8.RuneSelf {
			i++
			continue
		}
		r, size := utf8.DecodeRune(b[i:])
		if r == utf8.RuneError && size <= 1 {
			if !final && !utf8.FullRune(b[i:]) && len(b)-i < 4 && validPrefix(b[i:]) {
				break
			}
			return payloadError("text message is not UTF-8")
		}
		i += size
	}
	mr.partial = append(mr.partial[:0], b[i:]...)
	if final && len(mr.partial) > 0 {
		return payloadError("text message is not UTF-8")
	}
	return nil
}

// validPrefix reports whether b could start a valid UTF-8 sequence.
func validPrefix(b []byte) bool {
	c := b[0]
	var need int
	lo, hi := byte(0x80), byte(0xbf)
	switch {
	case c >= 0xc2 && c <= 0xdf:
		need = 1
	case c == 0xe0:
		need, lo = 2, 0xa0
	case c >= 0xe1 && c <= 0xec, c == 0xee, c == 0xef:
		need = 2
	case c == 0xed:
		need, hi = 2, 0x9f
	case c == 0xf0:
		need, lo = 3, 0x90
	case c >= 0xf1 && c <= 0xf3:
		need = 3
	case c == 0xf4:
		need, hi = 3, 0x8f
	default:
		return false
	}
	if len(b) > need {
		return false
	}
	for i := 1; i < len(b); i++ {
		if i == 1 {
			if b[1] < lo || b[1] > hi {
				return false
			}
		} else if b[i] < 0x80 || b[i] > 0xbf {
			return false
		}
	}
	return true
}

// frameSource feeds the compressed message, then the deflate tail.
type frameSource struct {
	mr      *messageReader
	tailPos int
	eof     bool
}

var deflateTail = []byte{0x00, 0x00, 0xff, 0xff, 0x01, 0x00, 0x00, 0xff, 0xff}

func (s *frameSource) Read(p []byte) (int, error) {
	if !s.eof {
		n, err := s.mr.rawRead(p)
		if err == io.EOF {
			s.eof = true
			if n > 0 {
				return n, nil
			}
		} else {
			return n, err
		}
	}
	if s.tailPos >= len(deflateTail) {
		return 0, io.EOF
	}
	n := copy(p, deflateTail[s.tailPos:])
	s.tailPos += n
	return n, nil
}
