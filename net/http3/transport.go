package http3

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/textproto"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"git.radon.win/radon/radlib-go/net/altsvc"
	"git.radon.win/radon/radlib-go/net/quic"
)

// Transport is an http.RoundTripper that sends requests over HTTP/3, so
// net/http.Client can use it. It keeps one connection per endpoint and
// shares it between concurrent requests. The zero value is usable.
type Transport struct {
	// TLSClientConfig is cloned for each connection; NextProtos is set to
	// "h3" and ServerName to the origin host when empty.
	TLSClientConfig *tls.Config
	// QUICConfig tunes each connection. May be nil.
	QUICConfig *quic.Config
	// DialUDP returns a connected UDP socket for addr ("host:port").
	// Default: net.Dialer.DialContext with network "udp".
	DialUDP func(ctx context.Context, addr string) (net.Conn, error)

	mu    sync.Mutex
	conns map[string]*connEntry
}

type connEntry struct {
	ready chan struct{}
	cc    *ClientConn
	err   error
}

// DialError wraps a failure to establish a connection. No part of the
// request was sent, so it is safe to retry over another protocol.
type DialError struct{ Err error }

// Error returns the error message.
func (e *DialError) Error() string { return "http3: dial: " + e.Err.Error() }

// Unwrap returns the underlying error, for errors.Is and errors.As.
func (e *DialError) Unwrap() error { return e.Err }

// RoundTrip implements http.RoundTripper for https URLs, sending req to
// the URL's host (port 443 when none is given) over HTTP/3. An empty
// Method means GET. It does not follow redirects, handle cookies or
// decompress; net/http.Client does the first two.
//
// Connections: RoundTrip reuses one QUIC connection per server name and
// address, dialing one on first use, and shares it between concurrent
// requests. RoundTrip is safe for concurrent use. Connections live until
// the server or an error closes them, or until [Transport.CloseIdleConnections].
//
// Ownership: RoundTrip always closes req.Body: on error before
// returning, on success when resp.Body is closed. The caller must close
// resp.Body. resp.Request is req. resp.TLS is the QUIC connection's
// TLS state, with NegotiatedProtocol "h3", and belongs to the caller; its
// certificate slices are shared and must not be modified.
//
// Errors: a non-https URL is an error. A failure to reach the server or
// complete the handshake is a [*DialError], and nothing was sent. If the
// server sends GOAWAY before the request is accepted, RoundTrip retries
// once on a new connection when the body is nil or req.GetBody is set,
// and otherwise returns [ErrGoAway]. Cancelling req's context aborts the
// exchange, including a later read of resp.Body. A response with a
// non-2xx status is not an error.
//
// The :path pseudo-header is req.URL.RequestURI() with any
// "scheme://host" prefix removed, as net/http's HTTP/2 transport does, so
// URL.Opaque may be "//host/path". A :path that is still not an
// origin-form target (or "*" for OPTIONS), or that holds a control
// character, space or DEL, is an error and nothing is sent. That includes
// a raw space in URL.RawQuery, which net/http's HTTP/2 transport sends
// as is; browsers send it as %20. Extended CONNECT (a ":protocol" entry in
// req.Header, RFC 9220) is not supported and is an error.
func (t *Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL == nil || req.URL.Scheme != "https" {
		closeBody(req)
		return nil, errors.New("http3: only https URLs are supported")
	}
	return t.RoundTripAlt(req, hostPort(req.URL.Host))
}

// RoundTripAlt sends req to the HTTP/3 endpoint addr ("host:port"), which
// may differ from the URL's host (an Alt-Svc alternative). TLS still
// authenticates the URL's host.
func (t *Transport) RoundTripAlt(req *http.Request, addr string) (*http.Response, error) {
	ctx := req.Context()
	fields, err := requestFields(req)
	if err != nil {
		closeBody(req)
		return nil, err
	}
	for attempt := 0; ; attempt++ {
		cc, err := t.conn(ctx, req.URL.Hostname(), addr)
		if err != nil {
			closeBody(req)
			return nil, err
		}
		var body io.Reader
		if req.Body != nil && req.Body != http.NoBody {
			body = req.Body
		}
		resp, err := cc.RoundTrip(ctx, &Request{Fields: fields, Body: body})
		if err == ErrGoAway && attempt == 0 && (body == nil || req.GetBody != nil) {
			t.drop(addr, cc)
			if body != nil {
				nb, gerr := req.GetBody()
				if gerr != nil {
					return nil, gerr
				}
				req = req.Clone(ctx)
				req.Body = nb
			}
			continue
		}
		if err != nil {
			closeBody(req)
			if !cc.Usable() {
				t.drop(addr, cc)
			}
			return nil, err
		}
		if trace := httptrace.ContextClientTrace(ctx); trace != nil && trace.Got1xxResponse != nil {
			for _, ir := range resp.Interim {
				if err := trace.Got1xxResponse(ir.Status, textproto.MIMEHeader(toHeader(ir.Fields))); err != nil {
					resp.Body.Close()
					closeBody(req)
					return nil, err
				}
			}
		}
		cs := cc.ConnectionState()
		return toHTTPResponse(req, resp, resp.Body, func() []HeaderField { return resp.Body.Trailer }, &cs), nil
	}
}

func closeBody(req *http.Request) {
	if req.Body != nil {
		req.Body.Close()
	}
}

// CloseIdleConnections closes every connection with no requests in flight.
// HTTP/3 connections are multiplexed, so this closes all of them.
func (t *Transport) CloseIdleConnections() {
	t.mu.Lock()
	conns := t.conns
	t.conns = nil
	t.mu.Unlock()
	for _, e := range conns {
		<-e.ready
		if e.cc != nil {
			e.cc.Close()
		}
	}
}

func (t *Transport) drop(addr string, cc *ClientConn) {
	t.mu.Lock()
	if e, ok := t.conns[addr]; ok && e.cc == cc {
		delete(t.conns, addr)
	}
	t.mu.Unlock()
	cc.Close()
}

func (t *Transport) conn(ctx context.Context, serverName, addr string) (*ClientConn, error) {
	key := serverName + "|" + addr
	t.mu.Lock()
	if t.conns == nil {
		t.conns = map[string]*connEntry{}
	}
	if e, ok := t.conns[key]; ok {
		t.mu.Unlock()
		select {
		case <-e.ready:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		if e.err == nil && e.cc.Usable() {
			return e.cc, nil
		}
		t.mu.Lock()
		if t.conns[key] == e {
			delete(t.conns, key)
		}
	}
	e := &connEntry{ready: make(chan struct{})}
	t.conns[key] = e
	t.mu.Unlock()

	e.cc, e.err = t.dial(ctx, serverName, addr)
	if e.err != nil {
		t.mu.Lock()
		if t.conns[key] == e {
			delete(t.conns, key)
		}
		t.mu.Unlock()
	}
	close(e.ready)
	return e.cc, e.err
}

func (t *Transport) dial(ctx context.Context, serverName, addr string) (*ClientConn, error) {
	dialUDP := t.DialUDP
	if dialUDP == nil {
		dialUDP = func(ctx context.Context, addr string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "udp", addr)
		}
	}
	pc, err := dialUDP(ctx, addr)
	if err != nil {
		return nil, &DialError{err}
	}
	var conf *tls.Config
	if t.TLSClientConfig != nil {
		conf = t.TLSClientConfig.Clone()
	} else {
		conf = &tls.Config{}
	}
	conf.NextProtos = []string{"h3"}
	if conf.ServerName == "" {
		conf.ServerName = serverName
	}
	qc, err := quic.Dial(ctx, pc, conf, t.QUICConfig)
	if err != nil {
		pc.Close()
		return nil, &DialError{err}
	}
	cc, err := NewClientConn(ctx, qc)
	if err != nil {
		qc.CloseWithError(ErrCodeInternal, "")
		return nil, &DialError{err}
	}
	return cc, nil
}

func hostPort(host string) string {
	if _, _, err := net.SplitHostPort(host); err == nil {
		return host
	}
	return net.JoinHostPort(strings.Trim(host, "[]"), "443")
}

var hopByHop = map[string]bool{
	"connection": true, "keep-alive": true, "proxy-connection": true,
	"transfer-encoding": true, "upgrade": true, "host": true,
}

// requestFields converts an http.Request into HTTP/3 field order:
// pseudo-headers, then header fields sorted by name (http.Header is a map,
// so a stable order is the best available).
func requestFields(req *http.Request) ([]HeaderField, error) {
	method := req.Method
	if method == "" {
		method = "GET"
	}
	authority := req.Host
	if authority == "" {
		authority = req.URL.Host
	}
	authority = strings.TrimSuffix(authority, ":443")
	if _, ok := req.Header[":protocol"]; ok {
		return nil, errors.New("http3: extended CONNECT not supported")
	}
	f := []HeaderField{{Name: ":method", Value: method}}
	if method != "CONNECT" {
		path, err := pseudoPath(req, method)
		if err != nil {
			return nil, err
		}
		f = append(f, HeaderField{Name: ":scheme", Value: "https"}, HeaderField{Name: ":authority", Value: authority}, HeaderField{Name: ":path", Value: path})
	} else {
		f = append(f, HeaderField{Name: ":authority", Value: authority})
	}
	keys := make([]string, 0, len(req.Header))
	for k := range req.Header {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	extraHop := map[string]bool{}
	for _, v := range req.Header.Values("Connection") {
		for _, tok := range strings.Split(v, ",") {
			extraHop[strings.ToLower(strings.TrimSpace(tok))] = true
		}
	}
	cl := req.ContentLength
	for _, k := range keys {
		name := strings.ToLower(k)
		if hopByHop[name] || extraHop[name] || name == "content-length" {
			continue
		}
		if !validFieldName(name) {
			return nil, fmt.Errorf("http3: invalid header name %q", k)
		}
		for _, v := range req.Header[k] {
			if strings.ContainsAny(v, "\r\n\x00") {
				return nil, fmt.Errorf("http3: invalid value for header %q", k)
			}
			if name == "te" && !strings.EqualFold(strings.TrimSpace(v), "trailers") {
				continue
			}
			f = append(f, HeaderField{Name: name, Value: v})
		}
	}
	hasBody := req.Body != nil && req.Body != http.NoBody
	if cl > 0 || cl == 0 && !hasBody && (method == "POST" || method == "PUT" || method == "PATCH") {
		f = append(f, HeaderField{Name: "content-length", Value: strconv.FormatInt(cl, 10)})
	}
	return f, nil
}

// pseudoPath returns the :path for req, following net/http's HTTP/2
// transport: RequestURI, and if that is not a valid path, the same with a
// leading scheme://host removed (URL.Opaque "//host/p" yields
// "https://host/p" from RequestURI).
func pseudoPath(req *http.Request, method string) (string, error) {
	host := req.Host
	if host == "" {
		host = req.URL.Host
	}
	path := req.URL.RequestURI()
	if !validPseudoPath(path, method) {
		orig := path
		path = strings.TrimPrefix(path, req.URL.Scheme+"://"+host)
		if !validPseudoPath(path, method) {
			if req.URL.Opaque != "" {
				return "", fmt.Errorf("http3: invalid request :path %q from URL.Opaque = %q", orig, req.URL.Opaque)
			}
			return "", fmt.Errorf("http3: invalid request :path %q", orig)
		}
	}
	return path, nil
}

// validPseudoPath reports whether v is a valid :path for https (RFC 9114
// 4.3.1): non-empty, origin-form or "*" for OPTIONS, and free of control
// characters and spaces, which would corrupt the target downstream.
func validPseudoPath(v, method string) bool {
	if v == "*" {
		return method == "OPTIONS"
	}
	if v == "" || v[0] != '/' {
		return false
	}
	for i := 0; i < len(v); i++ {
		if c := v[i]; c <= ' ' || c == 0x7f {
			return false
		}
	}
	return true
}

func validFieldName(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c <= ' ' || c >= 0x7f || c == ':' || 'A' <= c && c <= 'Z' {
			return false
		}
	}
	return true
}

func toHeader(fields []HeaderField) http.Header {
	h := make(http.Header, len(fields))
	for _, f := range fields {
		k := textproto.CanonicalMIMEHeaderKey(f.Name)
		h[k] = append(h[k], f.Value)
	}
	return h
}

func toHTTPResponse(req *http.Request, r *Response, body io.ReadCloser, trailer func() []HeaderField, cs *tls.ConnectionState) *http.Response {
	hdr := toHeader(r.Fields)
	resp := &http.Response{
		Status:        strconv.Itoa(r.Status) + " " + http.StatusText(r.Status),
		StatusCode:    r.Status,
		Proto:         "HTTP/3.0",
		ProtoMajor:    3,
		Header:        hdr,
		ContentLength: -1,
		Request:       req,
		TLS:           cs,
	}
	if v := hdr.Get("Content-Length"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n >= 0 {
			resp.ContentLength = n
		}
	}
	noBody := req.Method == "HEAD" || r.Status == 204 || r.Status == 304
	if noBody {
		resp.ContentLength = 0
	}
	if declared := hdr.Values("Trailer"); len(declared) > 0 {
		resp.Trailer = http.Header{}
		for _, v := range declared {
			for _, k := range strings.Split(v, ",") {
				if k = strings.TrimSpace(k); k != "" {
					resp.Trailer[textproto.CanonicalMIMEHeaderKey(k)] = nil
				}
			}
		}
	}
	resp.Body = &bodyAdapter{body: body, resp: resp, trailer: trailer, req: req}
	return resp
}

type bodyAdapter struct {
	body    io.ReadCloser
	resp    *http.Response
	req     *http.Request
	trailer func() []HeaderField
	done    bool
}

func (b *bodyAdapter) Read(p []byte) (int, error) {
	n, err := b.body.Read(p)
	if err == io.EOF && !b.done {
		b.done = true
		if t := b.trailer(); len(t) > 0 {
			if b.resp.Trailer == nil {
				b.resp.Trailer = http.Header{}
			}
			for _, f := range t {
				k := textproto.CanonicalMIMEHeaderKey(f.Name)
				b.resp.Trailer[k] = append(b.resp.Trailer[k], f.Value)
			}
		}
	}
	return n, err
}

func (b *bodyAdapter) Close() error {
	closeBody(b.req)
	return b.body.Close()
}

// AltRoundTripper sends a request to an alternative endpoint. *Transport
// implements it.
type AltRoundTripper interface {
	RoundTripAlt(req *http.Request, addr string) (*http.Response, error)
}

// AltSvcTransport sends requests through Base (normally an
// *http.Transport doing HTTP/1.1 and HTTP/2), learns HTTP/3 endpoints from
// Alt-Svc response fields, and sends later requests to those origins over
// HTTP/3. If an HTTP/3 endpoint can't be reached, it is marked broken in
// Cache and the request goes through Base, as browsers do.
type AltSvcTransport struct {
	Base  http.RoundTripper // default http.DefaultTransport
	H3    AltRoundTripper   // default a new *Transport
	Cache *altsvc.Cache     // default a new cache
	Now   func() time.Time  // default time.Now

	once sync.Once
}

func (t *AltSvcTransport) init() {
	t.once.Do(func() {
		if t.Base == nil {
			t.Base = http.DefaultTransport
		}
		if t.H3 == nil {
			t.H3 = &Transport{}
		}
		if t.Cache == nil {
			t.Cache = &altsvc.Cache{}
		}
		if t.Now == nil {
			t.Now = time.Now
		}
	})
}

// Origin returns the Alt-Svc cache key for an https URL host.
func Origin(host string) string {
	return "https://" + strings.ToLower(hostPort(host))
}

// RoundTrip implements http.RoundTripper.
func (t *AltSvcTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	t.init()
	if req.URL.Scheme != "https" {
		return t.Base.RoundTrip(req)
	}
	origin := Origin(req.URL.Host)
	replayable := req.Body == nil || req.Body == http.NoBody || req.GetBody != nil
	if replayable {
		for _, e := range t.Cache.Lookup(origin, "h3", t.Now()) {
			host := e.Host
			if host == "" {
				host = req.URL.Hostname()
			}
			addr := net.JoinHostPort(strings.Trim(host, "[]"), strconv.Itoa(e.Port))
			resp, err := t.H3.RoundTripAlt(req, addr)
			var de *DialError
			if errors.As(err, &de) {
				t.Cache.MarkBroken(origin, e.Service, t.Now())
				if req.GetBody != nil {
					nb, gerr := req.GetBody()
					if gerr != nil {
						return nil, gerr
					}
					req = req.Clone(req.Context())
					req.Body = nb
				}
				continue
			}
			if err != nil {
				return nil, err
			}
			t.Cache.MarkWorking(origin, e.Service)
			t.learn(origin, resp)
			return resp, nil
		}
	}
	resp, err := t.Base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	t.learn(origin, resp)
	return resp, nil
}

func (t *AltSvcTransport) learn(origin string, resp *http.Response) {
	if vs := resp.Header.Values("Alt-Svc"); len(vs) > 0 {
		t.Cache.Store(origin, strings.Join(vs, ", "), t.Now())
	}
}

// CloseIdleConnections forwards to Base and H3 when they support it.
func (t *AltSvcTransport) CloseIdleConnections() {
	t.init()
	type closer interface{ CloseIdleConnections() }
	if c, ok := t.Base.(closer); ok {
		c.CloseIdleConnections()
	}
	if c, ok := t.H3.(closer); ok {
		c.CloseIdleConnections()
	}
}
