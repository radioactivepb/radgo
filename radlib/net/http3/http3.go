// Package http3 is an HTTP/3 client (RFC 9114) over radlib-go/net/quic.
// [ClientConn] sends header fields in the order given and returns them in
// the order received; [Transport], which takes an http.Header (a map),
// sends them sorted by name.
//
// # When to use it
//
// Use [Transport] as the RoundTripper of a net/http.Client to talk to a
// server you know speaks HTTP/3. Use [AltSvcTransport] when you don't
// know: it starts on HTTP/1.1 or HTTP/2 through net/http's own transport,
// learns HTTP/3 endpoints from Alt-Svc response fields, switches to them,
// and falls back when UDP is blocked, as browsers do. Use [ClientConn]
// directly only when you need exact control of header field order or
// pseudo-headers and are willing to dial the QUIC connection yourself.
//
// Do not use this package for plain http URLs (HTTP/3 is https only), for
// a server (there is none here), or when plain net/http over HTTP/1.1 and
// HTTP/2 is enough: net/http needs no UDP and works through proxies.
// Extended CONNECT (RFC 9220) and server push are not supported.
//
// # Quick start
//
//	client := &http.Client{Transport: &http3.AltSvcTransport{}}
//	resp, err := client.Get("https://example.com/")
//	if err != nil {
//		// handle err
//	}
//	defer resp.Body.Close()
//	// resp.Proto is "HTTP/3.0" once the server has advertised h3, and
//	// resp.TLS.NegotiatedProtocol is then "h3".
//
// Responses from [Transport] are ordinary *http.Response values: Body
// must be closed, Trailer is filled after Body returns io.EOF, and TLS
// holds the connection's TLS state.
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package http3

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"strconv"
	"sync"

	"git.radon.win/radon/radgo/radlib/net/qpack"
	"git.radon.win/radon/radgo/radlib/net/quic"
)

// HTTP/3 error codes (RFC 9114 8.1).
const (
	ErrCodeNoError              = 0x100
	ErrCodeGeneralProtocol      = 0x101
	ErrCodeInternal             = 0x102
	ErrCodeStreamCreation       = 0x103
	ErrCodeClosedCriticalStream = 0x104
	ErrCodeFrameUnexpected      = 0x105
	ErrCodeFrameError           = 0x106
	ErrCodeExcessiveLoad        = 0x107
	ErrCodeIDError              = 0x108
	ErrCodeSettingsError        = 0x109
	ErrCodeMissingSettings      = 0x10a
	ErrCodeRequestRejected      = 0x10b
	ErrCodeRequestCancelled     = 0x10c
	ErrCodeRequestIncomplete    = 0x10d
	ErrCodeMessageError         = 0x10e
)

const (
	frameData     = 0x00
	frameHeaders  = 0x01
	frameSettings = 0x04
	frameGoAway   = 0x07

	maxFieldSection = 1 << 20

	// maxInterim caps the 1xx responses RoundTrip keeps for one request;
	// their fields together are also capped at maxFieldSection (#308).
	maxInterim = 100
)

// HeaderField is one header field: Name (lower case for HTTP/3) and Value.
// It is the qpack package's type, so the two packages share it.
type HeaderField = qpack.HeaderField

// ErrGoAway is returned by [ClientConn.RoundTrip] when the connection had
// already received GOAWAY from the server before the request's stream was
// opened; nothing was sent, so the request may be retried on a new
// connection. A request the server refuses after sending GOAWAY (a stream
// reset with H3_REQUEST_REJECTED) fails with that stream error instead.
var ErrGoAway = errors.New("http3: server sent GOAWAY")

// ClientConn is the client side of one HTTP/3 connection over a QUIC
// connection. Its methods are safe for concurrent use; requests are
// multiplexed on their own streams. Make one with [NewClientConn]; the
// zero value is not usable. It lives until [ClientConn.Close], a
// connection error or the peer closes the QUIC connection, after which
// [ClientConn.Usable] reports false and requests fail.
type ClientConn struct {
	qc *quic.Conn

	mu         sync.Mutex
	goaway     bool
	gotControl bool
	err        error
}

// NewClientConn sets up HTTP/3 on qc, a QUIC connection whose handshake
// has completed with ALPN "h3": it opens the control stream, sends
// SETTINGS and starts reading the server's streams in the background.
// ctx bounds only this setup.
//
// On success the ClientConn owns qc and closes it on [ClientConn.Close]
// or on a protocol error. On error (qc could not open or write the
// control stream, or ctx ended) qc is left open and the caller must close
// it.
func NewClientConn(ctx context.Context, qc *quic.Conn) (*ClientConn, error) {
	cc := &ClientConn{qc: qc}
	ctrl, err := qc.OpenUniStream(ctx)
	if err != nil {
		return nil, err
	}
	// Stream type control, then SETTINGS: QPACK_MAX_TABLE_CAPACITY=0,
	// QPACK_BLOCKED_STREAMS=0, MAX_FIELD_SECTION_SIZE.
	var settings []byte
	settings = quic.AppendVarint(settings, 0x01)
	settings = quic.AppendVarint(settings, 0)
	settings = quic.AppendVarint(settings, 0x07)
	settings = quic.AppendVarint(settings, 0)
	settings = quic.AppendVarint(settings, 0x06)
	settings = quic.AppendVarint(settings, maxFieldSection)
	b := []byte{0x00}
	b = appendFrame(b, frameSettings, settings)
	if _, err := ctrl.Write(b); err != nil {
		return nil, err
	}
	go cc.acceptLoop()
	return cc, nil
}

func appendFrame(b []byte, typ uint64, payload []byte) []byte {
	b = quic.AppendVarint(b, typ)
	b = quic.AppendVarint(b, uint64(len(payload)))
	return append(b, payload...)
}

func (cc *ClientConn) fail(code uint64, err error) {
	cc.mu.Lock()
	if cc.err == nil {
		cc.err = err
	}
	cc.mu.Unlock()
	cc.qc.CloseWithError(code, err.Error())
}

func (cc *ClientConn) acceptLoop() {
	ctx := context.Background()
	for {
		s, err := cc.qc.AcceptUniStream(ctx)
		if err != nil {
			return
		}
		// Each stream gets its own goroutine so that a stream whose type
		// has not arrived yet cannot hold up the others (their number is
		// bounded by the QUIC stream limit).
		go cc.handleUniStream(s)
	}
}

func (cc *ClientConn) handleUniStream(s *quic.Stream) {
	br := bufio.NewReader(s)
	typ, err := readVarint(br)
	if err != nil {
		s.CancelRead(ErrCodeStreamCreation)
		return
	}
	switch typ {
	case 0x00:
		cc.mu.Lock()
		dup := cc.gotControl
		cc.gotControl = true
		cc.mu.Unlock()
		if dup {
			cc.fail(ErrCodeStreamCreation, errors.New("http3: second control stream"))
			return
		}
		cc.readControl(br)
	case 0x01: // push stream: we never send MAX_PUSH_ID (RFC 9114 6.2.2)
		cc.fail(ErrCodeIDError, errors.New("http3: server opened a push stream"))
	case 0x02, 0x03: // QPACK encoder/decoder streams: nothing to track at capacity 0
		io.Copy(io.Discard, br)
	default: // unknown types
		s.CancelRead(ErrCodeStreamCreation)
	}
}

func (cc *ClientConn) readControl(br *bufio.Reader) {
	first := true
	for {
		typ, payload, err := readFrame(br, 1<<16)
		if err != nil {
			cc.fail(ErrCodeClosedCriticalStream, fmt.Errorf("http3: control stream: %w", err))
			return
		}
		if first && typ != frameSettings {
			cc.fail(ErrCodeMissingSettings, errors.New("http3: control stream did not start with SETTINGS"))
			return
		}
		switch typ {
		case frameSettings:
			if !first {
				cc.fail(ErrCodeFrameUnexpected, errors.New("http3: duplicate SETTINGS"))
				return
			}
		case frameGoAway:
			cc.mu.Lock()
			cc.goaway = true
			cc.mu.Unlock()
		case frameData, frameHeaders, 0x05:
			cc.fail(ErrCodeFrameUnexpected, fmt.Errorf("http3: frame type 0x%x on control stream", typ))
			return
		}
		_ = payload
		first = false
	}
}

func readVarint(br *bufio.Reader) (uint64, error) {
	b0, err := br.ReadByte()
	if err != nil {
		return 0, err
	}
	n := 1 << (b0 >> 6)
	v := uint64(b0 & 0x3f)
	for i := 1; i < n; i++ {
		b, err := br.ReadByte()
		if err != nil {
			return 0, midFrame(err)
		}
		v = v<<8 | uint64(b)
	}
	return v, nil
}

// midFrame turns a clean end of stream inside a frame into
// io.ErrUnexpectedEOF and keeps every other error (stream resets,
// connection errors) as it is.
func midFrame(err error) error {
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}

func readFrame(br *bufio.Reader, max uint64) (uint64, []byte, error) {
	typ, err := readVarint(br)
	if err != nil {
		return 0, nil, err
	}
	l, err := readVarint(br)
	if err != nil {
		return 0, nil, midFrame(err)
	}
	if l > max {
		return 0, nil, fmt.Errorf("http3: frame of %d bytes too large", l)
	}
	p := make([]byte, l)
	if _, err := io.ReadFull(br, p); err != nil {
		return 0, nil, midFrame(err)
	}
	return typ, p, nil
}

// Request is an HTTP/3 request for [ClientConn.RoundTrip].
type Request struct {
	// Fields holds the pseudo-headers (":method", ":scheme",
	// ":authority", ":path") followed by the regular fields, with
	// lower-case names, in wire order. They are sent as given and are not
	// validated; the caller must supply a well-formed RFC 9114 4.3.1
	// request ([Transport] builds and checks them for http.Request).
	Fields []HeaderField
	// Body is the request content, or nil for none. It is read by a
	// goroutine that may still be running after RoundTrip returns, until
	// Body returns io.EOF or an error, the response Body is closed, or the
	// context ends. It is never closed; a Body that is also an io.Closer
	// is the caller's to close once done.
	Body io.Reader
}

// Response is an HTTP/3 response from [ClientConn.RoundTrip].
type Response struct {
	// Status is the numeric status code from ":status", 200-999 for a
	// final response and 100-199 for an interim one.
	Status int
	// Fields are the regular fields in received order (pseudo-headers
	// are removed).
	Fields []HeaderField
	// Interim are the 1xx responses received before this one, in order;
	// their Body is nil. RoundTrip fails if there are more than 100 or
	// their fields total over 1 MiB.
	Interim []*Response
	// Body is the content. The caller must read it to io.EOF or Close
	// it, or the stream stays open until the request's context ends.
	Body *Body
}

// Close closes the QUIC connection with H3_NO_ERROR, aborting any requests
// in flight. It returns nil, and closing twice is harmless.
func (cc *ClientConn) Close() error {
	return cc.qc.CloseWithError(ErrCodeNoError, "")
}

// ConnectionState returns the TLS state of the underlying QUIC
// connection: the negotiated protocol ("h3"), TLS version (always 1.3),
// cipher suite and the peer's certificates. A ClientConn exists only once
// the QUIC handshake has completed, so the state is always that of a
// finished handshake, and it stays readable after the connection closes.
//
// It never fails and is safe to call concurrently with requests. The
// returned value is a copy, but its slices (PeerCertificates,
// VerifiedChains and the like) are shared with the connection and must not
// be modified. A ClientConn must come from [NewClientConn]; the zero value
// is not usable.
func (cc *ClientConn) ConnectionState() tls.ConnectionState {
	return cc.qc.ConnectionState()
}

// Usable reports whether new requests may be sent: the connection is open,
// has had no protocol error and has not received GOAWAY.
func (cc *ClientConn) Usable() bool {
	cc.mu.Lock()
	defer cc.mu.Unlock()
	select {
	case <-cc.qc.Done():
		return false
	default:
	}
	return !cc.goaway && cc.err == nil
}

// RoundTrip sends req on a new stream and waits for the final response
// head, collecting 1xx responses into Interim. ctx covers the whole
// exchange, including sending req.Body and reading the response Body:
// when it ends, the stream is reset and RoundTrip or Body.Read returns
// ctx.Err() or the stream error. It is safe for concurrent use.
//
// It returns [ErrGoAway] if GOAWAY had already been received; otherwise
// errors are QUIC stream or connection errors, io.ErrUnexpectedEOF for a
// truncated response, or a protocol error for a malformed one (no or bad
// ":status", DATA before HEADERS, a forbidden frame). See [Request] for
// how req.Body is read.
func (cc *ClientConn) RoundTrip(ctx context.Context, req *Request) (*Response, error) {
	cc.mu.Lock()
	if cc.goaway {
		cc.mu.Unlock()
		return nil, ErrGoAway
	}
	cc.mu.Unlock()
	s, err := cc.qc.OpenStream(ctx)
	if err != nil {
		return nil, err
	}
	return roundTrip(ctx, s, req)
}

// reqStream is the part of *quic.Stream that a request uses. Tests put a
// fake in its place.
type reqStream interface {
	io.Reader
	io.Writer
	Close() error // ends the send side with a FIN
	CancelWrite(code uint64)
	CancelRead(code uint64)
}

// sendState is shared by a response Body and the goroutine that sends the
// request body. That goroutine can outlive the response: a server may
// answer in full before it has read the request (RFC 9114 4.1). ctx must
// keep its hold on the stream until both are finished, and Body.Close
// must be able to tell whether there is still an upload to stop (#527).
type sendState struct {
	mu       sync.Mutex
	sending  bool // the goroutine has not ended the send side yet
	respDone bool // the response was read to io.EOF
}

// roundTrip is RoundTrip on the request stream s, which it owns.
func roundTrip(ctx context.Context, s reqStream, req *Request) (*Response, error) {
	stop := context.AfterFunc(ctx, func() {
		s.CancelWrite(ErrCodeRequestCancelled)
		s.CancelRead(ErrCodeRequestCancelled)
	})
	fail := func(err error) (*Response, error) {
		stop()
		s.CancelWrite(ErrCodeRequestCancelled)
		s.CancelRead(ErrCodeRequestCancelled)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	head := appendFrame(nil, frameHeaders, qpack.AppendFieldSection(nil, req.Fields))
	if _, err := s.Write(head); err != nil {
		return fail(err)
	}
	var snd *sendState // nil: no request body goroutine
	if req.Body == nil {
		s.Close()
	} else {
		snd = &sendState{sending: true}
		// finish ends the send side, with a FIN if the whole body was
		// sent, and lets go of ctx if the response is finished too. The
		// FIN is sent under the lock so that Body.Close never resets a
		// request that was just sent in full.
		finish := func(fin bool) {
			snd.mu.Lock()
			if fin {
				s.Close()
			}
			snd.sending = false
			if snd.respDone {
				stop()
			}
			snd.mu.Unlock()
		}
		go func() {
			buf := make([]byte, 32<<10)
			for {
				n, err := req.Body.Read(buf)
				if n > 0 {
					f := quic.AppendVarint(nil, frameData)
					f = quic.AppendVarint(f, uint64(n))
					if _, werr := s.Write(append(f, buf[:n]...)); werr != nil {
						finish(false)
						return
					}
				}
				if err == io.EOF {
					finish(true)
					return
				}
				if err != nil {
					s.CancelWrite(ErrCodeRequestCancelled)
					finish(false)
					return
				}
			}
		}()
	}
	br := bufio.NewReaderSize(s, 32<<10)
	resp, err := readResponseHead(br)
	if err != nil {
		return fail(err)
	}
	body := &Body{s: s, br: br, stop: stop, snd: snd}
	if !noResponseBody(firstField(req.Fields, ":method"), resp.Status) {
		body.expect(firstField(resp.Fields, "content-length"))
	}
	resp.Body = body
	return resp, nil
}

// readResponseHead reads frames up to the final response's HEADERS and
// returns that response with its 1xx responses in Interim.
func readResponseHead(br *bufio.Reader) (*Response, error) {
	var interim []*Response
	interimSize := 0
	for {
		typ, payload, err := readFrame(br, maxFieldSection)
		if err != nil {
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return nil, err
		}
		switch typ {
		case frameHeaders:
		case frameData:
			return nil, errors.New("http3: DATA frame before HEADERS")
		case 0x03, 0x04, 0x07, 0x0d, 0x02, 0x06, 0x08, 0x09, 0x05:
			return nil, fmt.Errorf("http3: unexpected frame type 0x%x on request stream", typ)
		default:
			continue
		}
		fields, err := qpack.DecodeFieldSection(payload, maxFieldSection)
		if err != nil {
			return nil, err
		}
		resp := &Response{}
		for _, f := range fields {
			if f.Name == ":status" {
				if resp.Status != 0 || len(f.Value) != 3 {
					return nil, errors.New("http3: malformed :status")
				}
				resp.Status, err = strconv.Atoi(f.Value)
				if err != nil {
					return nil, errors.New("http3: malformed :status")
				}
				continue
			}
			if len(f.Name) > 0 && f.Name[0] == ':' {
				return nil, fmt.Errorf("http3: unexpected pseudo-header %q", f.Name)
			}
			resp.Fields = append(resp.Fields, f)
		}
		if resp.Status < 100 {
			return nil, errors.New("http3: response without :status")
		}
		if resp.Status < 200 {
			for _, f := range resp.Fields {
				interimSize += len(f.Name) + len(f.Value) + 32
			}
			if len(interim) >= maxInterim || interimSize > maxFieldSection {
				return nil, errors.New("http3: too many interim (1xx) responses")
			}
			interim = append(interim, resp)
			continue
		}
		resp.Interim = interim
		return resp, nil
	}
}

// Body is a response body, from [Response]. It is not safe for concurrent
// use. Trailer is set once Read has returned io.EOF.
type Body struct {
	s       reqStream
	br      *bufio.Reader
	left    uint64
	err     error
	stop    func() bool // removes the context's hold on the stream
	snd     *sendState  // nil when there is no request body goroutine
	Trailer []HeaderField

	// want is the declared Content-Length when checked is set; got counts
	// the DATA bytes read so far (RFC 9114 section 4.1.2, #367).
	want, got int64
	checked   bool
}

// expect makes Read compare the DATA bytes with the Content-Length field
// value v. An absent or unparsable value disables the check.
func (b *Body) expect(v string) {
	if v == "" {
		return
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 0 {
		return
	}
	b.want, b.checked = n, true
}

// cancel resets the stream for a malformed response.
func (b *Body) cancel(code uint64) {
	if b.s != nil {
		b.s.CancelRead(code)
	}
}

// firstField returns the value of the first field named name.
func firstField(fields []HeaderField, name string) string {
	for _, f := range fields {
		if f.Name == name {
			return f.Value
		}
	}
	return ""
}

// noResponseBody reports whether a response to method with status has no
// content, whatever its Content-Length says.
func noResponseBody(method string, status int) bool {
	return method == "HEAD" || status == 204 || status == 304
}

// Read implements io.Reader. It returns io.EOF at the clean end of the
// body, io.ErrUnexpectedEOF if the stream ends mid-frame, and otherwise
// the stream or connection error (a reset, the context ending) or a
// protocol error.
func (b *Body) Read(p []byte) (int, error) {
	for b.left == 0 {
		if b.err != nil {
			return 0, b.err
		}
		typ, err := readVarint(b.br)
		if err != nil {
			if err == io.EOF {
				if b.checked && b.got < b.want {
					// The stream ended at a frame boundary before the
					// declared length: a truncated response.
					b.err = io.ErrUnexpectedEOF
					b.cancel(ErrCodeMessageError)
					continue
				}
				b.err = io.EOF
				b.release()
			} else {
				b.err = err
			}
			continue
		}
		l, err := readVarint(b.br)
		if err != nil {
			b.err = midFrame(err)
			continue
		}
		switch typ {
		case frameData:
			if b.checked && l > uint64(b.want-b.got) {
				b.err = errors.New("http3: response body longer than its Content-Length")
				b.cancel(ErrCodeMessageError)
				continue
			}
			b.left = l
		case frameHeaders:
			if l > maxFieldSection {
				b.err = errors.New("http3: trailer section too large")
				continue
			}
			p := make([]byte, l)
			if _, err := io.ReadFull(b.br, p); err != nil {
				b.err = midFrame(err)
				continue
			}
			t, err := qpack.DecodeFieldSection(p, maxFieldSection)
			if err != nil {
				b.err = err
				continue
			}
			b.Trailer = t
		case 0x03, 0x04, 0x07, 0x0d, 0x02, 0x06, 0x08, 0x09, 0x05:
			b.err = fmt.Errorf("http3: unexpected frame type 0x%x on request stream", typ)
		default:
			if _, err := io.CopyN(io.Discard, b.br, int64(l)); err != nil {
				b.err = midFrame(err)
			}
		}
	}
	if uint64(len(p)) > b.left {
		p = p[:b.left]
	}
	n, err := b.br.Read(p)
	b.left -= uint64(n)
	b.got += int64(n)
	if err == io.EOF {
		err = io.ErrUnexpectedEOF
	}
	if err != nil {
		b.err = err
	}
	return n, err
}

// release is called when the response has been read to io.EOF: the
// context lets go of the stream, unless the request body is still being
// sent. Then the context keeps covering the upload, and the sending
// goroutine removes the hold when it ends.
func (b *Body) release() {
	if b.snd == nil {
		b.stop()
		return
	}
	b.snd.mu.Lock()
	b.snd.respDone = true
	if !b.snd.sending {
		b.stop()
	}
	b.snd.mu.Unlock()
}

// Close releases the body. If it was not read to io.EOF, the rest is
// abandoned: the stream is reset in both directions, which also stops
// sending the request body. If it was read to io.EOF while the request
// body is still being sent (the server answered before it had read the
// whole request), Close stops that upload by resetting the send side with
// H3_REQUEST_CANCELLED; a request already sent in full is left alone.
// Close always returns nil and may be called more than once.
func (b *Body) Close() error {
	// After Close there is nothing left for the context to cancel.
	b.stop()
	if b.err != io.EOF {
		b.s.CancelRead(ErrCodeRequestCancelled)
		b.s.CancelWrite(ErrCodeRequestCancelled)
	} else if b.snd != nil {
		b.snd.mu.Lock()
		if b.snd.sending {
			b.s.CancelWrite(ErrCodeRequestCancelled)
		}
		b.snd.mu.Unlock()
	}
	return nil
}
