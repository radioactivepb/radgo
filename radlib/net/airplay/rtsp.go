package airplay

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/auth/homekit"
	"git.radon.win/radon/radgo/radlib/encoding/plist"
)

// userAgent: receivers on Apple's OS 27 turn away senders whose AirPlay
// version is missing or too old.
const (
	sourceVersion = "999.0.0"
	userAgent     = "AirPlay/" + sourceVersion
)

const (
	typePlist  = "application/x-apple-binary-plist"
	typeOctets = "application/octet-stream"
	typeParams = "text/parameters"
)

const (
	maxBody    = 64 << 10 // the longest known is 2 kB; plists take 500 times theirs in memory
	maxHeaders = 64
	rtspWait   = 8 * time.Second

	dialWait    = 5 * time.Second
	dialStagger = 300 * time.Millisecond
)

// message is an RTSP request or response.
type message struct {
	first  string // the request or status line
	header map[string]string
	body   []byte
}

// status is a response's code, or 0.
func (m *message) status() int {
	f := strings.Fields(m.first)
	if len(f) < 2 || !(strings.HasPrefix(f[0], "RTSP/") || strings.HasPrefix(f[0], "HTTP/")) {
		return 0
	}
	n, _ := strconv.Atoi(f[1])
	return n
}

func readMessage(br *bufio.Reader) (*message, error) {
	line := func() (string, error) {
		b, err := br.ReadSlice('\n') // at most the reader's buffer
		if err == bufio.ErrBufferFull {
			err = fmt.Errorf("%w: a line is too long", ErrProtocol)
		}
		return strings.TrimRight(string(b), "\r\n"), err
	}
	m := &message{header: map[string]string{}}
	var err error
	if m.first, err = line(); err != nil {
		return nil, err
	}
	for n := 0; ; n++ {
		l, err := line()
		if err != nil {
			return nil, err
		}
		if l == "" {
			break
		}
		if n == maxHeaders {
			return nil, fmt.Errorf("%w: too many headers", ErrProtocol)
		}
		k, v, _ := strings.Cut(l, ":")
		m.header[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(v)
	}
	if s := m.header["content-length"]; s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 || n > maxBody {
			return nil, fmt.Errorf("%w: content length %q", ErrProtocol, s)
		}
		m.body = make([]byte, n)
		if _, err := io.ReadFull(br, m.body); err != nil {
			return nil, err
		}
	}
	return m, nil
}

// statusError is a request the speaker answered with something else than 200.
type statusError struct {
	what string
	code int
}

func (e *statusError) Error() string {
	return fmt.Sprintf("airplay: %s was answered with status %d", e.what, e.code)
}

// Unwrap makes the codes for "not allowed" match ErrRefused, and what is no
// status ErrProtocol.
func (e *statusError) Unwrap() error {
	switch e.code {
	case 0:
		return ErrProtocol
	case 401, 403, 470:
		return ErrRefused
	}
	return nil
}

// control is the connection that requests go over, one at a time.
type control struct {
	conn    net.Conn
	client  string               // headers that name this sender; HomePods ignore requests without
	trace   func(string, ...any) // may be nil
	url     string               // of the session
	session *homekit.Session     // from pairing; more keys derive from it

	mu     sync.Mutex
	br     *bufio.Reader
	w      io.Writer
	cseq   int
	broken error
}

func dialControl(ctx context.Context, d Device) (*control, error) {
	conn, err := dialAny(ctx, d.addrs())
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	var b [12]byte
	rand.Read(b[:])
	client := fmt.Sprintf("DACP-ID: %X\r\nActive-Remote: %d\r\nClient-Instance: %X\r\n", b[:8], binary.BigEndian.Uint32(b[8:]), b[:8])
	return &control{conn: conn, client: client, br: bufio.NewReader(conn), w: conn}, nil
}

// dialAny is the first connection that any of the addresses gives. Each
// gets a head start before the next is tried too.
func dialAny(ctx context.Context, addrs []netip.AddrPort) (net.Conn, error) {
	if len(addrs) == 0 {
		return nil, errors.New("no usable address")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type result struct {
		conn net.Conn
		err  error
	}
	got := make(chan result, len(addrs))
	for i, ap := range addrs {
		go func() {
			select {
			case <-ctx.Done():
				got <- result{err: ctx.Err()}
				return
			case <-time.After(time.Duration(i) * dialStagger):
			}
			dl := net.Dialer{Timeout: dialWait}
			c, err := dl.DialContext(ctx, "tcp", ap.String())
			got <- result{c, err}
		}()
	}
	var errs []error
	for n := range addrs {
		r := <-got
		if r.err == nil {
			// Others that made it as well are not needed.
			go func() {
				for range len(addrs) - n - 1 {
					if r := <-got; r.err == nil {
						_ = r.conn.Close()
					}
				}
			}()
			return r.conn, nil
		}
		errs = append(errs, r.err)
	}
	return nil, errors.Join(errs...)
}

// encrypt has everything from now on go through the session's encryption.
func (c *control) encrypt(s *homekit.Session) {
	c.mu.Lock()
	defer c.mu.Unlock()
	h := s.Conn(c.conn, homekit.Control)
	c.br, c.w, c.session = bufio.NewReader(h), h, s
}

// do sends a request and reads the answer. Extra is more headers, "K: V".
func (c *control) do(ctx context.Context, method, url, ctype string, body []byte, extra ...string) (*message, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.broken != nil {
		return nil, c.broken
	}
	if url == "" {
		url = c.url
	}
	dl := time.Now().Add(rtspWait)
	if d, ok := ctx.Deadline(); ok && d.Before(dl) {
		dl = d
	}
	_ = c.conn.SetDeadline(dl)
	stop := context.AfterFunc(ctx, func() { _ = c.conn.SetDeadline(time.Unix(1, 0)) })
	defer stop()

	c.cseq++
	var b bytes.Buffer
	fmt.Fprintf(&b, "%s %s RTSP/1.0\r\nCSeq: %d\r\nUser-Agent: %s\r\n%s", method, url, c.cseq, userAgent, c.client)
	for _, h := range extra {
		b.WriteString(h + "\r\n")
	}
	if body != nil {
		fmt.Fprintf(&b, "Content-Type: %s\r\nContent-Length: %d\r\n", ctype, len(body))
	}
	b.WriteString("\r\n")
	b.Write(body)
	fail := func(err error) (*message, error) {
		if ctx.Err() != nil {
			err = ctx.Err()
		} else if !errors.Is(err, ErrProtocol) {
			err = fmt.Errorf("%w: %w", ErrUnreachable, err) // it hung up or says nothing
		}
		c.broken = fmt.Errorf("airplay: %s: %w", method, err)
		return nil, c.broken
	}
	if _, err := c.w.Write(b.Bytes()); err != nil {
		return fail(err)
	}
	began := time.Now()
	m, err := readMessage(c.br)
	if c.trace != nil {
		what := "no answer"
		if err == nil {
			what = m.first
		}
		c.trace("%s %s: %s after %v (%v)", method, strings.TrimPrefix(url, c.url), what, time.Since(began).Round(time.Millisecond), err)
	}
	if err != nil {
		return fail(err)
	}
	if code := m.status(); code != 200 {
		return m, &statusError{method + " " + strings.TrimPrefix(url, c.url), code}
	}
	return m, nil
}

// doPlist sends and gets property lists.
func (c *control) doPlist(ctx context.Context, method, url string, in, out any) error {
	var body []byte
	if in != nil {
		var err error
		if body, err = plist.Marshal(in, plist.Binary); err != nil {
			return err
		}
	}
	m, err := c.do(ctx, method, url, typePlist, body)
	if err != nil {
		return err
	}
	if out != nil {
		if _, err := plist.Unmarshal(m.body, out); err != nil {
			return fmt.Errorf("%w to %s: %w", ErrProtocol, method, err)
		}
	}
	return nil
}

func (c *control) close() { _ = c.conn.Close() }
