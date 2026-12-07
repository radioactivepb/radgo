// Package http1 is an HTTP/1.1 client connection (RFC 9112). It sends one
// request at a time on a net.Conn, keeps header fields in the order given
// and returns them in the order received.
//
// Requests use the same shape as radlib-go/net/http3 and net/http2: the
// pseudo-header fields :method, :scheme, :authority and :path first, then
// the regular fields with lower-case names. :authority becomes the Host
// header.
package http1

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"git.radon.win/radon/radlib-go/net/hpack"
)

// HeaderField is a name/value pair.
type HeaderField = hpack.HeaderField

// Limits on what a server may send. Exceeding one is an error.
const (
	DefaultMaxHeaderBytes = 256 << 10 // status line plus fields
	maxChunkLine          = 4096
	maxInterim            = 32
)

var (
	// ErrClosed is returned for requests on a closed or unusable connection.
	ErrClosed = errors.New("http1: connection closed")
	// ErrBusy is returned when RoundTrip is called while a previous
	// response body is still being read.
	ErrBusy = errors.New("http1: connection busy")
)

// Config tunes a connection. The zero value is usable.
type Config struct {
	// MaxHeaderBytes bounds the response head. Default 256 KiB.
	MaxHeaderBytes int
	// ContinueTimeout is how long to wait for "100 Continue" before
	// sending a body when the request has "expect: 100-continue".
	// Default 1s.
	ContinueTimeout time.Duration
	// Lenient accepts some malformed responses that browsers accept:
	// bare LF line endings, obsolete line folding, and spaces before the
	// colon. Default true when the zero Config is used through
	// NewClientConn(c, nil).
	Lenient bool
}

// ClientConn is an HTTP/1.1 connection. It is safe for concurrent use but
// runs one exchange at a time.
type ClientConn struct {
	c   net.Conn
	br  *bufio.Reader
	bw  *bufio.Writer
	cfg Config

	mu     sync.Mutex
	busy   bool
	closed bool
	reuse  bool
}

// NewClientConn wraps an established connection (plain TCP or TLS).
func NewClientConn(c net.Conn, cfg *Config) *ClientConn {
	var cc ClientConn
	if cfg == nil {
		cc.cfg.Lenient = true
	} else {
		cc.cfg = *cfg
	}
	if cc.cfg.MaxHeaderBytes <= 0 {
		cc.cfg.MaxHeaderBytes = DefaultMaxHeaderBytes
	}
	if cc.cfg.ContinueTimeout <= 0 {
		cc.cfg.ContinueTimeout = time.Second
	}
	cc.c = c
	cc.br = bufio.NewReaderSize(c, 16<<10)
	cc.bw = bufio.NewWriterSize(c, 16<<10)
	cc.reuse = true
	return &cc
}

// Request is an HTTP request.
type Request struct {
	// Fields holds :method, :scheme, :authority and :path, then the
	// regular fields with lower-case names, in wire order. For CONNECT,
	// :path is omitted and :authority is the target.
	Fields []HeaderField
	// Body is sent after the head. It may be nil.
	Body io.Reader
	// ContentLength is the body length, or -1 if unknown (the body is
	// then sent chunked). Ignored when Body is nil. A content-length or
	// transfer-encoding field in Fields overrides it.
	ContentLength int64
	// Trailer, if set, is called after a chunked body has been sent and
	// its fields are sent as the trailer section.
	Trailer func() []HeaderField
}

// Response is an HTTP response.
type Response struct {
	Status int
	Reason string
	Proto  string        // "HTTP/1.1" or "HTTP/1.0"
	Fields []HeaderField // received order, names lower-cased
	// Interim holds 1xx responses (such as 103 Early Hints) received
	// before this one.
	Interim []*Response
	// Body reads the response content, de-chunked. Trailers are in
	// Body.Trailer after Read returns io.EOF. For 101 Switching Protocols
	// and successful CONNECT, Body is nil and Stream is set.
	Body *Body
	// Stream is the raw bidirectional stream after a protocol switch (101)
	// or a successful CONNECT. The connection is no longer usable for
	// HTTP once Stream is set.
	Stream io.ReadWriteCloser
}

// Get returns the first value of the named field (lower-case name).
func (r *Response) Get(name string) string {
	for _, f := range r.Fields {
		if f.Name == name {
			return f.Value
		}
	}
	return ""
}

// Close closes the connection.
func (cc *ClientConn) Close() error {
	cc.mu.Lock()
	cc.closed = true
	cc.mu.Unlock()
	return cc.c.Close()
}

// Usable reports whether a new request may be sent now.
func (cc *ClientConn) Usable() bool {
	cc.mu.Lock()
	defer cc.mu.Unlock()
	return !cc.closed && !cc.busy && cc.reuse
}

// Idle reports whether the connection is open and no exchange is running.
// Unlike Usable it says nothing about whether the server will keep it.
func (cc *ClientConn) Idle() bool { return cc.Usable() }

// Conn returns the underlying connection.
func (cc *ClientConn) Conn() net.Conn { return cc.c }

func (cc *ClientConn) fail() {
	cc.mu.Lock()
	cc.reuse = false
	cc.closed = true
	cc.busy = false
	cc.mu.Unlock()
	cc.c.Close()
}

func (cc *ClientConn) done(reuse bool) {
	cc.mu.Lock()
	cc.busy = false
	if !reuse {
		cc.reuse = false
	}
	closeIt := !cc.reuse && !cc.closed
	if closeIt {
		cc.closed = true
	}
	cc.mu.Unlock()
	if closeIt {
		cc.c.Close()
	}
}

type reqHead struct {
	method, scheme, authority, path string
	te, cl                          string
	expectContinue, connClose       bool
}

func validToken(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isTchar(s[i]) {
			return false
		}
	}
	return true
}

func isTchar(c byte) bool {
	switch {
	case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9':
		return true
	}
	return strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0
}

func validValue(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\r' || c == '\n' || c == 0 {
			return false
		}
	}
	return true
}

func validTarget(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] <= ' ' || s[i] == 0x7f {
			return false
		}
	}
	return true
}

func parseReq(req *Request) (reqHead, error) {
	var h reqHead
	regular := false
	for _, f := range req.Fields {
		if strings.HasPrefix(f.Name, ":") {
			if regular {
				return h, errors.New("http1: pseudo-header after regular field")
			}
			switch f.Name {
			case ":method":
				h.method = f.Value
			case ":scheme":
				h.scheme = f.Value
			case ":authority":
				h.authority = f.Value
			case ":path":
				h.path = f.Value
			case ":protocol":
				return h, errors.New("http1: :protocol is HTTP/2 and HTTP/3 only")
			default:
				return h, fmt.Errorf("http1: unknown pseudo-header %q", f.Name)
			}
			continue
		}
		regular = true
		if !validToken(f.Name) {
			return h, fmt.Errorf("http1: invalid field name %q", f.Name)
		}
		if !validValue(f.Value) {
			return h, fmt.Errorf("http1: invalid value for field %q", f.Name)
		}
		switch strings.ToLower(f.Name) {
		case "host":
			return h, errors.New("http1: use :authority, not a host field")
		case "transfer-encoding":
			h.te = f.Value
		case "content-length":
			h.cl = f.Value
		case "expect":
			h.expectContinue = strings.EqualFold(strings.TrimSpace(f.Value), "100-continue")
		case "connection":
			if hasToken(f.Value, "close") {
				h.connClose = true
			}
		}
	}
	if !validToken(h.method) {
		return h, errors.New("http1: missing or invalid :method")
	}
	if h.method == "CONNECT" {
		if h.path != "" {
			return h, errors.New("http1: CONNECT must not have :path")
		}
		h.path = h.authority
	}
	if h.authority != "" && !validTarget(h.authority) {
		return h, errors.New("http1: invalid :authority")
	}
	if !validTarget(h.path) {
		return h, errors.New("http1: missing or invalid :path")
	}
	return h, nil
}

// hasToken reports whether the comma-separated list v contains tok,
// case-insensitively.
func hasToken(v, tok string) bool {
	for v != "" {
		var part string
		part, v, _ = strings.Cut(v, ",")
		if strings.EqualFold(strings.TrimSpace(part), tok) {
			return true
		}
	}
	return false
}

// lastToken returns the last element of a comma-separated list.
func lastToken(v string) string {
	if i := strings.LastIndexByte(v, ','); i >= 0 {
		v = v[i+1:]
	}
	return strings.ToLower(strings.TrimSpace(v))
}

// RoundTrip sends req and reads the response head. The context covers the
// whole exchange, including reading the body: cancelling it closes the
// connection. The caller must read Body to EOF or Close it before the
// connection can carry another request.
func (cc *ClientConn) RoundTrip(ctx context.Context, req *Request) (*Response, error) {
	h, err := parseReq(req)
	if err != nil {
		return nil, err
	}
	cc.mu.Lock()
	switch {
	case cc.closed || !cc.reuse:
		cc.mu.Unlock()
		return nil, ErrClosed
	case cc.busy:
		cc.mu.Unlock()
		return nil, ErrBusy
	}
	cc.busy = true
	cc.mu.Unlock()

	var ctxErr error
	var ctxMu sync.Mutex
	stop := context.AfterFunc(ctx, func() {
		ctxMu.Lock()
		ctxErr = ctx.Err()
		ctxMu.Unlock()
		cc.c.SetDeadline(time.Unix(1, 0))
	})
	wrap := func(err error) error {
		ctxMu.Lock()
		defer ctxMu.Unlock()
		if ctxErr != nil {
			return ctxErr
		}
		return err
	}

	resp, err := cc.exchange(req, &h)
	if err != nil {
		stop()
		cc.fail()
		return nil, wrap(err)
	}
	if resp.Stream != nil {
		stop()
		// The stream owns the connection now; clear any deadline set by a
		// context that fired between the head and here.
		cc.c.SetDeadline(time.Time{})
		return resp, nil
	}
	resp.Body.stop = stop
	resp.Body.wrap = wrap
	if resp.Body.state == bodyDone {
		resp.Body.finish()
	}
	return resp, nil
}

func (cc *ClientConn) exchange(req *Request, h *reqHead) (*Response, error) {
	bw := cc.bw
	bw.WriteString(h.method)
	bw.WriteByte(' ')
	bw.WriteString(h.path)
	bw.WriteString(" HTTP/1.1\r\n")
	if h.authority != "" {
		bw.WriteString("Host: ")
		bw.WriteString(h.authority)
		bw.WriteString("\r\n")
	}
	for _, f := range req.Fields {
		if strings.HasPrefix(f.Name, ":") {
			continue
		}
		bw.WriteString(f.Name)
		bw.WriteString(": ")
		bw.WriteString(f.Value)
		bw.WriteString("\r\n")
	}
	chunked := false
	if req.Body != nil {
		switch {
		case h.te != "":
			chunked = lastToken(h.te) == "chunked"
		case h.cl != "":
		case req.ContentLength >= 0:
			bw.WriteString("Content-Length: ")
			bw.WriteString(strconv.FormatInt(req.ContentLength, 10))
			bw.WriteString("\r\n")
		default:
			bw.WriteString("Transfer-Encoding: chunked\r\n")
			chunked = true
		}
	} else if h.cl == "" && h.te == "" && methodExpectsBody(h.method) {
		bw.WriteString("Content-Length: 0\r\n")
	}
	bw.WriteString("\r\n")
	if err := bw.Flush(); err != nil {
		return nil, err
	}

	var interim []*Response
	sendBody := req.Body != nil
	if sendBody && h.expectContinue {
		// Wait briefly for 100 Continue or a final response.
		cc.c.SetReadDeadline(time.Now().Add(cc.cfg.ContinueTimeout))
		_, err := cc.br.Peek(1)
		cc.c.SetReadDeadline(time.Time{})
		if err == nil {
			resp, err := cc.readHead(h.method)
			if err != nil {
				return nil, err
			}
			if resp.Status != 100 {
				if resp.Status >= 200 {
					// Final response without the body: the server will not
					// read it, so the connection can't be reused.
					return cc.finishResponse(resp, h, interim, true)
				}
				interim = append(interim, resp)
			} else {
				interim = append(interim, resp)
			}
		} else if ne, ok := err.(net.Error); !ok || !ne.Timeout() {
			return nil, err
		}
	}
	if sendBody {
		if err := cc.writeBody(req, chunked); err != nil {
			return nil, err
		}
	}
	for {
		resp, err := cc.readHead(h.method)
		if err != nil {
			return nil, err
		}
		if resp.Status >= 100 && resp.Status < 200 && resp.Status != 101 {
			if len(interim) >= maxInterim {
				return nil, errors.New("http1: too many 1xx responses")
			}
			interim = append(interim, resp)
			continue
		}
		return cc.finishResponse(resp, h, interim, h.connClose)
	}
}

func methodExpectsBody(m string) bool {
	return m == "POST" || m == "PUT" || m == "PATCH"
}

func (cc *ClientConn) writeBody(req *Request, chunked bool) error {
	bw := cc.bw
	if !chunked {
		var r io.Reader = req.Body
		if req.ContentLength >= 0 {
			r = io.LimitReader(req.Body, req.ContentLength)
		}
		n, err := io.Copy(bw, r)
		if err != nil {
			return err
		}
		if req.ContentLength >= 0 && n != req.ContentLength {
			return fmt.Errorf("http1: body was %d bytes, ContentLength %d", n, req.ContentLength)
		}
		return bw.Flush()
	}
	buf := make([]byte, 32<<10)
	for {
		n, err := req.Body.Read(buf)
		if n > 0 {
			bw.WriteString(strconv.FormatInt(int64(n), 16))
			bw.WriteString("\r\n")
			bw.Write(buf[:n])
			bw.WriteString("\r\n")
			if ferr := bw.Flush(); ferr != nil {
				return ferr
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
	}
	bw.WriteString("0\r\n")
	if req.Trailer != nil {
		for _, f := range req.Trailer() {
			if !validToken(f.Name) || !validValue(f.Value) {
				return fmt.Errorf("http1: invalid trailer field %q", f.Name)
			}
			bw.WriteString(f.Name)
			bw.WriteString(": ")
			bw.WriteString(f.Value)
			bw.WriteString("\r\n")
		}
	}
	bw.WriteString("\r\n")
	return bw.Flush()
}

// readLine reads one line without its terminator. budget is decremented by
// the bytes consumed.
func (cc *ClientConn) readLine(budget *int) (string, error) {
	var line []byte
	for {
		frag, err := cc.br.ReadSlice('\n')
		*budget -= len(frag)
		if *budget < 0 {
			return "", errors.New("http1: response head too large")
		}
		line = append(line, frag...)
		if err == bufio.ErrBufferFull {
			continue
		}
		if err != nil {
			if err == io.EOF && len(line) > 0 {
				err = io.ErrUnexpectedEOF
			}
			return "", err
		}
		break
	}
	line = line[:len(line)-1]
	if n := len(line); n > 0 && line[n-1] == '\r' {
		line = line[:n-1]
	} else if !cc.cfg.Lenient {
		return "", errors.New("http1: bare LF in response head")
	}
	return string(line), nil
}

func (cc *ClientConn) readHead(method string) (*Response, error) {
	budget := cc.cfg.MaxHeaderBytes
	line, err := cc.readLine(&budget)
	if err != nil {
		if err == io.EOF {
			return nil, fmt.Errorf("http1: server closed connection before responding: %w", io.ErrUnexpectedEOF)
		}
		return nil, err
	}
	resp, err := parseStatusLine(line)
	if err != nil {
		return nil, err
	}
	resp.Fields, err = cc.readFields(&budget)
	if err != nil {
		return nil, err
	}
	return resp, nil
}

func parseStatusLine(line string) (*Response, error) {
	proto, rest, ok := strings.Cut(line, " ")
	if !ok {
		return nil, fmt.Errorf("http1: malformed status line %q", trunc(line))
	}
	if proto != "HTTP/1.1" && proto != "HTTP/1.0" {
		return nil, fmt.Errorf("http1: unsupported protocol %q", trunc(proto))
	}
	code, reason, _ := strings.Cut(rest, " ")
	if len(code) != 3 || code[0] < '1' || code[0] > '9' || code[1] < '0' || code[1] > '9' || code[2] < '0' || code[2] > '9' {
		return nil, fmt.Errorf("http1: malformed status code %q", trunc(code))
	}
	st := int(code[0]-'0')*100 + int(code[1]-'0')*10 + int(code[2]-'0')
	return &Response{Status: st, Reason: reason, Proto: proto}, nil
}

func trunc(s string) string {
	if len(s) > 64 {
		return s[:64] + "..."
	}
	return s
}

func (cc *ClientConn) readFields(budget *int) ([]HeaderField, error) {
	var fields []HeaderField
	for {
		line, err := cc.readLine(budget)
		if err != nil {
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return nil, err
		}
		if line == "" {
			return fields, nil
		}
		if line[0] == ' ' || line[0] == '\t' {
			if !cc.cfg.Lenient || len(fields) == 0 {
				return nil, errors.New("http1: obsolete line folding")
			}
			last := &fields[len(fields)-1]
			last.Value = strings.TrimRight(last.Value+" "+strings.Trim(line, " \t"), " \t")
			continue
		}
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			if cc.cfg.Lenient {
				continue // browsers skip lines without a colon
			}
			return nil, fmt.Errorf("http1: malformed header line %q", trunc(line))
		}
		if cc.cfg.Lenient {
			name = strings.TrimRight(name, " \t")
		}
		if !validToken(name) {
			if cc.cfg.Lenient {
				continue
			}
			return nil, fmt.Errorf("http1: invalid field name %q", trunc(name))
		}
		value = strings.Trim(value, " \t")
		if strings.IndexByte(value, 0) >= 0 {
			return nil, errors.New("http1: NUL in field value")
		}
		fields = append(fields, HeaderField{Name: strings.ToLower(name), Value: value})
	}
}

func (cc *ClientConn) finishResponse(resp *Response, h *reqHead, interim []*Response, reqClose bool) (*Response, error) {
	resp.Interim = interim
	keep := resp.Proto == "HTTP/1.1"
	var te, cl string
	clSeen := false
	for _, f := range resp.Fields {
		switch f.Name {
		case "connection":
			if hasToken(f.Value, "close") {
				keep = false
			} else if hasToken(f.Value, "keep-alive") && resp.Proto == "HTTP/1.0" {
				keep = true
			}
		case "transfer-encoding":
			if te != "" {
				te += ", "
			}
			te += f.Value
		case "content-length":
			v := f.Value
			// "Content-Length: 42, 42" and repeated equal fields are allowed.
			for _, part := range strings.Split(v, ",") {
				part = strings.TrimSpace(part)
				if clSeen && part != cl {
					return nil, errors.New("http1: conflicting content-length values")
				}
				cl, clSeen = part, true
			}
		}
	}
	if reqClose {
		keep = false
	}
	body := &Body{cc: cc, keep: keep}
	resp.Body = body

	switch {
	case resp.Status == 101:
		resp.Body = nil
		resp.Stream = &stream{cc: cc}
		return resp, nil
	case h.method == "CONNECT" && resp.Status/100 == 2:
		resp.Body = nil
		resp.Stream = &stream{cc: cc}
		return resp, nil
	case h.method == "HEAD" || resp.Status == 204 || resp.Status == 304:
		body.state = bodyDone
	case te != "":
		if lastToken(te) == "chunked" {
			body.state = bodyChunked
		} else {
			// Not chunked last: read until close (RFC 9112 6.3 rule 4).
			body.state = bodyToEOF
			body.keep = false
		}
	case clSeen:
		n, err := strconv.ParseInt(cl, 10, 64)
		if err != nil || n < 0 || cl[0] == '+' {
			return nil, fmt.Errorf("http1: invalid content-length %q", trunc(cl))
		}
		body.left = n
		body.state = bodyLength
		if n == 0 {
			body.state = bodyDone
		}
	default:
		body.state = bodyToEOF
		body.keep = false
	}
	return resp, nil
}

type bodyState uint8

const (
	bodyLength bodyState = iota
	bodyChunked
	bodyToEOF
	bodyDone
)

// Body is a response body.
type Body struct {
	cc        *ClientConn
	state     bodyState
	left      int64 // bytes left in the body (length) or current chunk
	keep      bool
	err       error
	finished  bool
	stop      func() bool
	wrap      func(error) error
	chunkTail bool // a chunk's data has been read; its CRLF is next

	// Trailer holds the trailer fields of a chunked body, set once Read
	// has returned io.EOF.
	Trailer []HeaderField
}

func (b *Body) finish() {
	if b.finished {
		return
	}
	b.finished = true
	if b.stop != nil {
		b.stop()
	}
	b.cc.done(b.keep && b.err == io.EOF || b.keep && b.state == bodyDone && b.err == nil)
}

func (b *Body) setErr(err error) {
	if b.err != nil {
		return
	}
	if err != io.EOF && b.wrap != nil {
		err = b.wrap(err)
	}
	b.err = err
	if err != io.EOF {
		b.keep = false
	}
	b.finish()
}

func (b *Body) Read(p []byte) (int, error) {
	if b.err != nil {
		return 0, b.err
	}
	if len(p) == 0 {
		return 0, nil
	}
	br := b.cc.br
	switch b.state {
	case bodyDone:
		b.setErr(io.EOF)
		return 0, io.EOF
	case bodyToEOF:
		n, err := br.Read(p)
		if err != nil {
			b.setErr(err)
		}
		return n, err
	case bodyLength:
		if int64(len(p)) > b.left {
			p = p[:b.left]
		}
		n, err := br.Read(p)
		b.left -= int64(n)
		if b.left == 0 {
			b.state = bodyDone
			b.setErr(io.EOF)
			if n > 0 {
				return n, nil
			}
			return 0, io.EOF
		}
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		if err != nil {
			b.setErr(err)
		}
		return n, err
	case bodyChunked:
		for b.left == 0 {
			if err := b.nextChunk(); err != nil {
				if err == io.EOF {
					b.setErr(io.EOF)
				} else {
					b.setErr(err)
				}
				return 0, b.err
			}
		}
		if int64(len(p)) > b.left {
			p = p[:b.left]
		}
		n, err := br.Read(p)
		b.left -= int64(n)
		if b.left == 0 {
			b.chunkTail = true
		}
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		if err != nil {
			b.setErr(err)
			return n, b.err
		}
		return n, nil
	}
	return 0, io.EOF
}

func (b *Body) chunkLine() (string, error) {
	budget := maxChunkLine
	line, err := b.cc.readLine(&budget)
	if err == io.EOF {
		err = io.ErrUnexpectedEOF
	}
	return line, err
}

// nextChunk reads the next chunk header. It returns io.EOF after the last
// chunk and trailer section.
func (b *Body) nextChunk() error {
	if b.chunkTail {
		line, err := b.chunkLine()
		if err != nil {
			return err
		}
		if line != "" {
			return errors.New("http1: missing CRLF after chunk data")
		}
		b.chunkTail = false
	}
	line, err := b.chunkLine()
	if err != nil {
		return err
	}
	size, _, _ := strings.Cut(line, ";")
	size = strings.TrimRight(size, " \t")
	if size == "" || len(size) > 16 {
		return fmt.Errorf("http1: malformed chunk size %q", trunc(line))
	}
	n, err := strconv.ParseUint(size, 16, 63)
	if err != nil {
		return fmt.Errorf("http1: malformed chunk size %q", trunc(line))
	}
	if n == 0 {
		budget := b.cc.cfg.MaxHeaderBytes
		t, err := b.cc.readFields(&budget)
		if err != nil {
			return err
		}
		b.Trailer = t
		b.state = bodyDone
		return io.EOF
	}
	b.left = int64(n)
	return nil
}

// Close discards the rest of the body. Small remainders (up to 256 KiB)
// are drained so the connection can be reused; otherwise the connection is
// closed.
func (b *Body) Close() error {
	if b.err != nil {
		return nil
	}
	if b.state == bodyLength && b.left <= 256<<10 || b.state == bodyChunked || b.state == bodyDone {
		b.cc.c.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		_, err := io.Copy(io.Discard, io.LimitReader(b, 256<<10))
		b.cc.c.SetReadDeadline(time.Time{})
		if err == nil && b.err == io.EOF {
			return nil
		}
	}
	b.keep = false
	b.setErr(errors.New("http1: body closed"))
	return nil
}

type stream struct {
	cc   *ClientConn
	once sync.Once
}

func (s *stream) Read(p []byte) (int, error) { return s.cc.br.Read(p) }

func (s *stream) Write(p []byte) (int, error) { return s.cc.c.Write(p) }

func (s *stream) Close() error {
	var err error
	s.once.Do(func() {
		s.cc.mu.Lock()
		s.cc.closed = true
		s.cc.reuse = false
		s.cc.busy = false
		s.cc.mu.Unlock()
		err = s.cc.c.Close()
	})
	return err
}
