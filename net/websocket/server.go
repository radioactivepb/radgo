package websocket

import (
	"bufio"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Upgrader turns HTTP/1.1 requests into server-side WebSocket connections
// (RFC 6455 section 4.2). The zero value accepts same-origin requests with
// no subprotocol and no compression.
type Upgrader struct {
	// Subprotocols the server supports, in order of preference. The first
	// one the client also offers is chosen.
	Subprotocols []string
	// CheckOrigin decides whether to accept a request. The default accepts
	// requests with no Origin header (non-browser clients) and requests
	// whose Origin host equals the Host header.
	CheckOrigin func(r *http.Request) bool
	// Compression accepts permessage-deflate (RFC 7692) when the client
	// offers it.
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
	// HandshakeTimeout bounds writing the 101 response. Default 10s.
	HandshakeTimeout time.Duration
}

// IsUpgrade reports whether r asks for a WebSocket upgrade.
func IsUpgrade(r *http.Request) bool {
	return r.Method == http.MethodGet &&
		tokenListContains(r.Header.Values("Connection"), "upgrade") &&
		tokenListContains(r.Header.Values("Upgrade"), "websocket")
}

// HandshakeError is returned by Upgrade when the request is not an
// acceptable WebSocket handshake. Upgrade has already written Status.
type HandshakeError struct {
	Status int
	Reason string
}

// Error returns the error message.
func (e *HandshakeError) Error() string { return "websocket: handshake: " + e.Reason }

// Upgrade completes the opening handshake and returns the connection.
// responseHeader is added to the 101 response (for example Set-Cookie).
// On failure Upgrade replies with an HTTP error and returns a
// *HandshakeError (or the hijacking error). The request must come from an
// HTTP/1.1 server whose ResponseWriter implements http.Hijacker.
func (u *Upgrader) Upgrade(w http.ResponseWriter, r *http.Request, responseHeader http.Header) (*Conn, error) {
	fail := func(status int, reason string) (*Conn, error) {
		if status == http.StatusUpgradeRequired {
			w.Header().Set("Sec-WebSocket-Version", "13")
		}
		http.Error(w, http.StatusText(status), status)
		return nil, &HandshakeError{Status: status, Reason: reason}
	}
	if r.Method != http.MethodGet {
		return fail(http.StatusMethodNotAllowed, "method is not GET")
	}
	if !tokenListContains(r.Header.Values("Connection"), "upgrade") {
		return fail(http.StatusBadRequest, "missing Connection: upgrade")
	}
	if !tokenListContains(r.Header.Values("Upgrade"), "websocket") {
		return fail(http.StatusUpgradeRequired, "missing Upgrade: websocket")
	}
	if r.Header.Get("Sec-WebSocket-Version") != "13" {
		return fail(http.StatusUpgradeRequired, "unsupported Sec-WebSocket-Version")
	}
	key := r.Header.Get("Sec-WebSocket-Key")
	if !validKey(key) {
		return fail(http.StatusBadRequest, "bad Sec-WebSocket-Key")
	}
	check := u.CheckOrigin
	if check == nil {
		check = SameOrigin
	}
	if !check(r) {
		return fail(http.StatusForbidden, "origin not allowed")
	}

	proto := ""
	if len(u.Subprotocols) > 0 {
		offered := splitTokens(r.Header.Values("Sec-WebSocket-Protocol"))
	pick:
		for _, s := range u.Subprotocols {
			for _, o := range offered {
				if o == s {
					proto = s
					break pick
				}
			}
		}
	}
	var ext *deflateParams
	extResp := ""
	if u.Compression {
		ext, extResp = negotiateDeflate(r.Header.Values("Sec-WebSocket-Extensions"))
	}

	hj, ok := w.(http.Hijacker)
	if !ok {
		return fail(http.StatusInternalServerError, "response writer does not support hijacking")
	}
	nc, brw, err := hj.Hijack()
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	b.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: ")
	b.WriteString(AcceptKey(key))
	b.WriteString("\r\n")
	if proto != "" {
		b.WriteString("Sec-WebSocket-Protocol: " + proto + "\r\n")
	}
	if extResp != "" {
		b.WriteString("Sec-WebSocket-Extensions: " + extResp + "\r\n")
	}
	for k, vs := range responseHeader {
		switch http.CanonicalHeaderKey(k) {
		case "Upgrade", "Connection", "Sec-Websocket-Accept", "Sec-Websocket-Protocol", "Sec-Websocket-Extensions":
			continue
		}
		for _, v := range vs {
			// Header values must not smuggle extra lines.
			if strings.ContainsAny(v, "\r\n") || strings.ContainsAny(k, "\r\n: ") {
				continue
			}
			b.WriteString(k + ": " + v + "\r\n")
		}
	}
	b.WriteString("\r\n")
	timeout := u.HandshakeTimeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	nc.SetWriteDeadline(time.Now().Add(timeout))
	if _, err := nc.Write([]byte(b.String())); err != nil {
		nc.Close()
		return nil, err
	}
	nc.SetWriteDeadline(time.Time{})
	nc.SetReadDeadline(time.Time{})
	c := newConn(&hijacked{Conn: nc, r: brw.Reader}, false, proto, ext, u.CompressionLevel, u.MaxMessageSize)
	return c, nil
}

// hijacked reads through the server's bufio.Reader, which may already hold
// bytes the client sent after its handshake.
type hijacked struct {
	net.Conn
	r *bufio.Reader
}

func (h *hijacked) Read(p []byte) (int, error) {
	if h.r != nil {
		if h.r.Buffered() > 0 {
			return h.r.Read(p)
		}
		h.r = nil
	}
	return h.Conn.Read(p)
}

// SameOrigin is the default Upgrader.CheckOrigin: it accepts requests with
// no Origin header, and requests whose Origin host (with port) equals the
// request's Host, compared case-insensitively.
func SameOrigin(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" {
		return true
	}
	u, err := url.Parse(o)
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Host, r.Host)
}

func validKey(k string) bool {
	// 16 random bytes in base64: 24 characters ending in "==".
	if len(k) != 24 || !strings.HasSuffix(k, "==") {
		return false
	}
	for i := 0; i < 22; i++ {
		c := k[i]
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '+' || c == '/') {
			return false
		}
	}
	return true
}

func splitTokens(vs []string) []string {
	var out []string
	for _, v := range vs {
		for _, p := range strings.Split(v, ",") {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
	}
	return out
}

// negotiateDeflate picks the first acceptable permessage-deflate offer
// (RFC 7692 section 5) and returns the parameters and the response value.
//
// The server always answers with server_no_context_takeover unless the
// client allows takeover, in which case the server keeps its compression
// context between messages. A server_max_window_bits below 15 is honored
// by compressing with Huffman coding only (no back-references), which
// fits any window.
func negotiateDeflate(vs []string) (*deflateParams, string) {
	for _, v := range vs {
	offer:
		for _, ext := range strings.Split(v, ",") {
			parts := strings.Split(ext, ";")
			if strings.TrimSpace(parts[0]) != "permessage-deflate" {
				continue
			}
			p := &deflateParams{}
			resp := []string{"permessage-deflate"}
			seen := map[string]bool{}
			for _, param := range parts[1:] {
				k, val, hasVal := strings.Cut(strings.TrimSpace(param), "=")
				k = strings.TrimSpace(k)
				val = strings.Trim(strings.TrimSpace(val), `"`)
				if seen[k] {
					continue offer
				}
				seen[k] = true
				switch k {
				case "server_no_context_takeover":
					if hasVal {
						continue offer
					}
					p.serverNoContext = true
				case "client_no_context_takeover":
					if hasVal {
						continue offer
					}
					p.clientNoContext = true
				case "server_max_window_bits":
					n, err := strconv.Atoi(val)
					if !hasVal || err != nil || n < 8 || n > 15 || strconv.Itoa(n) != val {
						continue offer
					}
					if n < 15 {
						p.windowBits = n
					}
				case "client_max_window_bits":
					if hasVal {
						n, err := strconv.Atoi(val)
						if err != nil || n < 8 || n > 15 || strconv.Itoa(n) != val {
							continue offer
						}
					}
					// Our inflater handles any window, so no reply is needed.
				default:
					continue offer
				}
			}
			if p.serverNoContext {
				resp = append(resp, "server_no_context_takeover")
			}
			if p.clientNoContext {
				resp = append(resp, "client_no_context_takeover")
			}
			if p.windowBits != 0 {
				resp = append(resp, "server_max_window_bits="+strconv.Itoa(p.windowBits))
			}
			return p, strings.Join(resp, "; ")
		}
	}
	return nil, ""
}

// NetConn returns the underlying network connection when there is one
// (always for server connections; for clients only when the transport
// exposes it), or nil.
func (c *Conn) NetConn() net.Conn {
	if h, ok := c.rwc.(*hijacked); ok {
		return h.Conn
	}
	if nc, ok := c.rwc.(net.Conn); ok {
		return nc
	}
	return nil
}

var errNoDeadline = errors.New("websocket: connection does not support deadlines")

// SetReadDeadline sets the read deadline on the underlying connection.
func (c *Conn) SetReadDeadline(t time.Time) error {
	if nc := c.NetConn(); nc != nil {
		return nc.SetReadDeadline(t)
	}
	return errNoDeadline
}

// SetWriteDeadline sets the write deadline on the underlying connection.
func (c *Conn) SetWriteDeadline(t time.Time) error {
	if nc := c.NetConn(); nc != nil {
		return nc.SetWriteDeadline(t)
	}
	return errNoDeadline
}
