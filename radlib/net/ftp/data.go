package ftp

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

// keepConn marks an error after which the control connection is still
// in a known state (the transfer's final reply has been read).
type keepConn struct{ err error }

func (k *keepConn) Error() string { return k.err.Error() }
func (k *keepConn) Unwrap() error { return k.err }

// pending is a data connection being set up: dialed (passive) or
// listening (active).
type pending struct {
	conn net.Conn
	ln   net.Listener
}

func (p *pending) close() {
	if p.conn != nil {
		p.conn.Close()
	}
	if p.ln != nil {
		p.ln.Close()
	}
}

// watch bounds I/O on conn by ctx; the returned func ends the watch.
func watch(ctx context.Context, conn net.Conn) func() {
	if dl, ok := ctx.Deadline(); ok {
		conn.SetDeadline(dl)
	}
	return afterCancel(ctx, func() { conn.SetDeadline(time.Unix(1, 0)) })
}

func (c *Conn) openData(ctx context.Context) (*pending, error) {
	if c.opt.Active {
		ln, err := c.active()
		if err != nil {
			return nil, err
		}
		return &pending{ln: ln}, nil
	}
	conn, err := c.passive(ctx)
	if err != nil {
		return nil, err
	}
	return &pending{conn: conn}, nil
}

// dataHost is where passive data connections go (see Options.Dial).
func (c *Conn) dataHost() string {
	if c.customDial {
		return c.host
	}
	h, _, err := net.SplitHostPort(c.ctrl.RemoteAddr().String())
	if err != nil {
		return c.host
	}
	return h
}

func (c *Conn) passive(ctx context.Context) (net.Conn, error) {
	host := c.dataHost()
	var port int
	if !c.noEPSV && !c.opt.DisableEPSV {
		r, err := c.cmd("EPSV")
		if err != nil {
			return nil, err
		}
		switch {
		case r.Code == 229:
			if port = parseEPSV(r.Text); port == 0 {
				return nil, fmt.Errorf("%w: EPSV %q", ErrProtocol, truncate(r.Text))
			}
		case r.Code/100 == 5:
			c.noEPSV = true // not understood: use PASV from now on
		default:
			c.failPrelim("EPSV", r)
			return nil, &ReplyError{Command: "EPSV", Code: r.Code, Text: r.Text}
		}
	}
	if port == 0 {
		r, err := c.expect("PASV", 227)
		if err != nil {
			return nil, err
		}
		ip, p := parsePASV(r.Text)
		if p == 0 {
			return nil, fmt.Errorf("%w: PASV %q", ErrProtocol, truncate(r.Text))
		}
		port = p
		if c.opt.UsePASVAddress {
			host = ip
		}
	}
	// Close cannot reach a connection still being dialed: it cancels it
	dctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(c.closing, cancel)
	conn, err := c.opt.Dial(dctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	stop()
	cancel()
	if err != nil {
		return nil, fmt.Errorf("ftp: data connection: %w", err)
	}
	return conn, nil
}

// parseEPSV returns the port of "Entering Extended Passive Mode
// (|||port|)" (RFC 2428 section 3), or 0.
func parseEPSV(text string) int {
	i := strings.IndexByte(text, '(')
	j := strings.LastIndexByte(text, ')')
	if i < 0 || j < i+6 {
		return 0
	}
	in := text[i+1 : j]
	d := in[0]
	if d < 33 || d > 126 || (d >= '0' && d <= '9') {
		return 0
	}
	parts := strings.Split(in, string(d))
	if len(parts) != 5 || parts[0] != "" || parts[1] != "" || parts[2] != "" || parts[4] != "" {
		return 0
	}
	p, err := strconv.Atoi(parts[3])
	if err != nil || p < 1 || p > 65535 {
		return 0
	}
	return p
}

// parsePASV returns the address and port of "Entering Passive Mode
// (h1,h2,h3,h4,p1,p2)", or a zero port. The parentheses are optional, as
// servers vary.
func parsePASV(text string) (string, int) {
	start := strings.IndexAny(text, "0123456789")
	if start < 0 {
		return "", 0
	}
	end := start
	for end < len(text) && (text[end] == ',' || (text[end] >= '0' && text[end] <= '9')) {
		end++
	}
	nums := strings.Split(text[start:end], ",")
	if len(nums) != 6 {
		return "", 0
	}
	var v [6]int
	for i, n := range nums {
		x, err := strconv.Atoi(n)
		if err != nil || x > 255 || len(n) > 3 {
			return "", 0
		}
		v[i] = x
	}
	return fmt.Sprintf("%d.%d.%d.%d", v[0], v[1], v[2], v[3]), v[4]<<8 | v[5]
}

func (c *Conn) active() (net.Listener, error) {
	local, ok := c.ctrl.LocalAddr().(*net.TCPAddr)
	if !ok {
		return nil, errors.New("ftp: active mode needs a TCP control connection")
	}
	addr := net.JoinHostPort(local.IP.String()+zoneSuffix(local.Zone), "0")
	if a := c.opt.ActiveAddr; a != "" {
		if _, _, err := net.SplitHostPort(a); err == nil {
			addr = a
		} else {
			addr = net.JoinHostPort(strings.TrimSuffix(strings.TrimPrefix(a, "["), "]"), "0")
		}
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("ftp: active mode: %w", err)
	}
	la := ln.Addr().(*net.TCPAddr)
	ip := la.IP
	if ip.IsUnspecified() {
		ip = local.IP // tell the server an address it can reach
	}
	af := 1
	if ip.To4() == nil {
		af = 2
	}
	r, err := c.cmd(fmt.Sprintf("EPRT |%d|%s|%d|", af, ip, la.Port))
	if err == nil && r.Code/100 == 1 {
		c.failPrelim("EPRT", r)
		err = &ReplyError{Command: "EPRT", Code: r.Code, Text: r.Text}
	} else if err == nil && r.Code/100 != 2 {
		ip4 := ip.To4()
		if ip4 == nil {
			err = &ReplyError{Command: "EPRT", Code: r.Code, Text: r.Text}
		} else {
			_, err = c.expect(fmt.Sprintf("PORT %d,%d,%d,%d,%d,%d", ip4[0], ip4[1], ip4[2], ip4[3], la.Port>>8, la.Port&255))
		}
	}
	if err != nil {
		ln.Close()
		return nil, err
	}
	return ln, nil
}

// ready finishes a data connection after the server's 1xx reply to
// verb: accepts an active one (only from the control connection's
// server) and starts TLS when the session uses it.
func (c *Conn) ready(ctx context.Context, p *pending, verb string) (net.Conn, error) {
	conn := p.conn
	if p.ln != nil {
		ac, err := c.accept(ctx, p.ln, verb)
		p.ln.Close()
		if err != nil {
			return nil, err
		}
		if err := c.setPendingConn(p, ac); err != nil {
			ac.Close()
			return nil, err
		}
		want, _, _ := net.SplitHostPort(c.ctrl.RemoteAddr().String())
		got, _, _ := net.SplitHostPort(ac.RemoteAddr().String())
		if !sameIP(want, got) {
			return nil, fmt.Errorf("%w: active data connection from %s, not the server %s", ErrProtocol, got, want)
		}
		conn = ac
	}
	if c.tlsCfg != nil {
		stop := watch(ctx, conn)
		tc, err := c.handshake(ctx, conn)
		stop()
		if err != nil {
			return nil, err
		}
		conn = tc
		if err := c.setPendingConn(p, tc); err != nil {
			return nil, err
		}
	}
	return conn, nil
}

// accept waits for the server to open an active data connection on ln,
// and watches the control connection meanwhile: a server that cannot
// reach the client (NAT, a firewall) answers there instead, usually with
// 425, and that reply ends the wait as a *ReplyError, leaving the Conn
// usable. A 2xx reply there means the server connected and is done (and
// a further 1xx that it is going on), so the wait goes on and the reply
// stays buffered for the transfer. A server that neither connects nor
// answers is waited for until ctx ends or Close is called, as for any
// silent server.
func (c *Conn) accept(ctx context.Context, ln net.Listener, verb string) (net.Conn, error) {
	type accepted struct {
		conn net.Conn
		err  error
	}
	acc := make(chan accepted, 1)
	go func() {
		conn, err := ln.Accept()
		acc <- accepted{conn, err}
	}()
	// The peek runs on c's control reader while this call holds c.mu;
	// this goroutine waits for it before touching the reader again.
	peeked := make(chan bool, 1) // a 1xx or 2xx reply is waiting
	go func() {
		b, err := c.br.Peek(3)
		peeked <- err == nil && (b[0] == '1' || b[0] == '2')
	}()
	stop := context.AfterFunc(ctx, func() { ln.Close() })
	defer stop()

	select {
	case a := <-acc:
		// Stop the peek. A deadline only interrupts it: what it read
		// stays buffered, and a TLS read is not broken by a timeout.
		c.ctrl.SetReadDeadline(time.Unix(1, 0))
		<-peeked
		dl, _ := ctx.Deadline()
		c.ctrl.SetReadDeadline(dl)
		return acceptResult(ctx, a.conn, a.err)
	case done := <-peeked:
		if done {
			a := <-acc
			return acceptResult(ctx, a.conn, a.err)
		}
	}
	// A failure reply (or a failed control connection) before the data
	// connection: the transfer is off.
	ln.Close()
	if a := <-acc; a.conn != nil {
		a.conn.Close()
	}
	r, err := c.readReply() // a failed peek fails here again
	if err != nil {
		return nil, err
	}
	return nil, &ReplyError{Command: verb, Code: r.Code, Text: r.Text}
}

// acceptResult reports the outcome of an Accept bounded by ctx.
func acceptResult(ctx context.Context, conn net.Conn, err error) (net.Conn, error) {
	cerr := ctxErr(ctx) // also catches a cancel whose deadline accept replaced
	if err == nil && cerr == nil {
		return conn, nil
	}
	if conn != nil {
		conn.Close()
	}
	if cerr != nil {
		err = cerr
	}
	return nil, fmt.Errorf("ftp: active data connection: %w", err)
}

func sameIP(a, b string) bool {
	x, y := net.ParseIP(a), net.ParseIP(b)
	return x != nil && y != nil && x.Equal(y)
}

// startTransfer opens a data connection and sends cmd (after TYPE typ and
// an optional REST offset), returning the connection once the server
// has answered 1xx. Called inside begin/end.
func (c *Conn) startTransfer(ctx context.Context, typ byte, cmd string, offset int64) (net.Conn, error) {
	if err := c.setType(typ); err != nil {
		return nil, err
	}
	p, err := c.openData(ctx)
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		c.setPending(nil)
		if !ok {
			p.close()
		}
	}()
	if err := c.setPending(p); err != nil {
		return nil, err
	}
	if offset > 0 {
		if _, err := c.expect("REST "+strconv.FormatInt(offset, 10), 350); err != nil {
			return nil, err
		}
	}
	r, err := c.cmd(cmd)
	if err != nil {
		return nil, err
	}
	verb, _, _ := strings.Cut(cmd, " ")
	if r.Code/100 != 1 {
		return nil, &ReplyError{Command: verb, Code: r.Code, Text: r.Text}
	}
	conn, err := c.ready(ctx, p, verb)
	if err != nil {
		return nil, err
	}
	ok = true
	return conn, nil
}

// maxPrelim bounds the extra 1xx replies (restart markers, a second
// 150) skipped before a transfer's final reply.
const maxPrelim = 8

// failPrelim fails the connection after a 1xx reply to a command that
// has no data transfer: its final reply is never read (see expect).
func (c *Conn) failPrelim(verb string, r Reply) {
	if r.Code/100 == 1 {
		c.fail(fmt.Errorf("ftp: %s: unexpected preliminary reply %d", verb, r.Code))
	}
}

// readFinal reads a transfer's final reply, skipping up to maxPrelim
// further 1xx replies. More than that fails the connection.
func (c *Conn) readFinal() (Reply, error) {
	for i := 0; i <= maxPrelim; i++ {
		r, err := c.readReply()
		if err != nil || r.Code/100 != 1 {
			return r, err
		}
	}
	err := fmt.Errorf("%w: too many preliminary replies", ErrProtocol)
	c.fail(err)
	return Reply{}, err
}

// finishTransfer reads a transfer's final reply, which must be 2xx.
func (c *Conn) finishTransfer(verb string) error {
	r, err := c.readFinal()
	if err != nil {
		return err
	}
	if r.Code/100 != 2 {
		return &ReplyError{Command: verb, Code: r.Code, Text: r.Text}
	}
	return nil
}

// abort gives up a download: it sends ABOR and then closes the data
// connection, a TLS one without close_notify. ProFTPD over TLS 1.2 ends the
// whole session when the client closes and has not sent ABOR.
func (c *Conn) abort(data net.Conn) error {
	err := c.send("ABOR")
	if tc, ok := data.(*tls.Conn); ok {
		tc.NetConn().Close()
	} else {
		data.Close()
	}
	return err
}

// endAbandoned reads the server's answers to a transfer that was given up,
// once its data connection is closed, and returns the first. Servers
// differ: 226, 426 or 451, one more for the ABOR (225 or 226, or a 5xx where
// ABOR is not allowed), or from Pure-FTPd a 1xx with the transfer's
// statistics. So one reply is taken, then PWD is sent and everything before
// its 257 is skipped, which leaves replies and commands in step, since
// nothing else is answered 257. A 5xx may be that of the ABOR with PWD's
// still to come, or PWD's own (refused, or the directory is gone) with no
// 257 coming: then TYPE, which the server has accepted before, is sent with
// the current type, and everything up to its 200 is skipped instead. A PWD
// after the ABOR's answer cannot be mistaken for it.
func (c *Conn) endAbandoned() (first Reply, err error) {
	if first, err = c.readReply(); err != nil {
		return first, err
	}
	r := first
	if r.Code != 421 { // "closing control connection"
		if err := c.send("PWD"); err != nil {
			return first, err
		}
		want := 257
		for i := 0; i <= maxPrelim; i++ {
			if r, err = c.readReply(); err != nil {
				return first, err
			}
			if r.Code == want {
				return first, nil
			}
			if r.Code == 421 {
				break
			}
			if r.Code/100 == 5 && want == 257 {
				if err := c.send("TYPE " + string(c.typ)); err != nil {
					return first, err
				}
				want = 200
			}
		}
	}
	if r.Code == 421 {
		err = &ReplyError{Command: "PWD", Code: r.Code, Text: r.Text}
	} else {
		err = fmt.Errorf("%w: no reply to PWD after an abandoned transfer", ErrProtocol)
	}
	c.fail(err)
	return first, err
}

// Retrieve starts downloading a file (RETR, in binary mode) from byte
// offset (REST; 0 means the start) and returns its contents. Read the
// reader to io.EOF and Close it; until it is closed, other calls on c
// return ErrBusy. A Read at the end of the data returns a *ReplyError
// instead of io.EOF when the server reports a failed transfer. Closing
// the reader early abandons the transfer.
//
// ctx bounds the whole transfer, including the reads.
func (c *Conn) Retrieve(ctx context.Context, path string, offset int64) (io.ReadCloser, error) {
	if err := checkArg(path); err != nil {
		return nil, err
	}
	if offset < 0 {
		return nil, fmt.Errorf("ftp: negative offset %d", offset)
	}
	end, err := c.begin(ctx)
	if err != nil {
		return nil, err
	}
	data, err := c.startTransfer(ctx, 'I', "RETR "+path, offset)
	if err != nil {
		end(&err)
		return nil, err
	}
	if err = c.setData(data); err != nil {
		end(&err)
		return nil, err
	}
	c.busy = true
	r := &reader{c: c, ctx: ctx, data: data, ctrl: c.ctrl}
	// Before the watch, whose deadline it would replace.
	if dl, ok := ctx.Deadline(); ok {
		data.SetDeadline(dl)
	}
	// keep the ctx watch running past end: the reader owns the transfer
	r.stop = afterCancel(ctx, func() {
		data.SetDeadline(time.Unix(1, 0))
		r.ctrl.SetDeadline(time.Unix(1, 0))
	})
	end(&err)
	return r, nil
}

// reader is the body of one RETR.
type reader struct {
	c    *Conn
	ctx  context.Context
	data net.Conn
	ctrl net.Conn
	stop func()

	once sync.Once // finish runs once, whichever of Read and Close gets there first
	ferr error     // finish's result, set inside once

	mu   sync.Mutex // guards done and err
	done bool
	err  error // returned by Read once done
}

func (r *reader) finished() (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.done, r.err
}

func (r *reader) Read(p []byte) (int, error) {
	if done, err := r.finished(); done {
		return 0, err
	}
	n, err := r.data.Read(p)
	if err == nil {
		return n, nil
	}
	if errors.Is(err, io.EOF) {
		err = r.finish(true)
		if err == nil {
			err = io.EOF
		}
	} else {
		if cerr := ctxErr(r.ctx); cerr != nil {
			err = cerr
		}
		if r.c.isClosed() {
			err = ErrClosed // Conn.Close ended the transfer
		}
		err = fmt.Errorf("ftp: RETR: %w", err)
		r.finish(false)
	}
	r.mu.Lock()
	if r.done { // Close ended the transfer meanwhile
		err = r.err
	} else {
		r.done, r.err = true, err
	}
	r.mu.Unlock()
	return n, err
}

// Close ends the transfer. Closing before io.EOF abandons it: the data
// connection is closed and the server's answer read and discarded.
//
// Close may be called from another goroutine to abort a Read in progress;
// that Read then returns an error.
func (r *reader) Close() error {
	r.mu.Lock()
	if r.done {
		err := r.err
		r.mu.Unlock()
		if errors.Is(err, ErrClosed) {
			return ErrClosed
		}
		return nil
	}
	r.mu.Unlock()
	err := r.finish(false)
	r.mu.Lock()
	if !r.done {
		r.done, r.err = true, ErrClosed
	}
	r.mu.Unlock()
	return err
}

// finish closes the data connection and reads the final reply; complete
// says the data reached EOF, so the reply must be 2xx.
func (r *reader) finish(complete bool) error {
	if complete {
		r.data.Close()
	}
	r.once.Do(func() { r.ferr = r.doFinish(complete) })
	return r.ferr
}

func (r *reader) doFinish(complete bool) error {
	c := r.c
	c.mu.Lock()
	defer c.mu.Unlock()
	c.busy = false
	c.setData(nil)
	if c.isClosed() {
		c.err = ErrClosed
	}
	if c.err != nil { // closed or failed meanwhile
		r.stop()
		r.data.Close()
		return c.err
	}
	if dl, ok := r.ctx.Deadline(); ok {
		r.ctrl.SetDeadline(dl)
	}
	// After SetDeadline, which can replace the one the watch set when
	// ctx ended.
	if cerr := ctxErr(r.ctx); cerr != nil {
		r.stop()
		r.data.Close()
		err := fmt.Errorf("ftp: %w", cerr)
		c.fail(err)
		return err
	}
	var err error
	if complete {
		err = c.finishTransfer("RETR")
	} else if err = c.abort(r.data); err == nil {
		_, err = c.endAbandoned()
	}
	r.stop()
	if err != nil {
		var re *ReplyError
		if !errors.As(err, &re) {
			if cerr := ctxErr(r.ctx); cerr != nil {
				err = fmt.Errorf("ftp: %w", cerr)
			}
			c.fail(err)
			return err
		}
	}
	r.ctrl.SetDeadline(time.Time{})
	return err
}

// Store uploads r to a file (STOR, in binary mode), replacing it if it
// exists. ctx bounds the whole transfer. If r fails, the part already sent
// may stay on the server.
func (c *Conn) Store(ctx context.Context, path string, r io.Reader) error {
	return c.store(ctx, "STOR", path, r)
}

// Append uploads r to the end of a file (APPE, in binary mode), creating
// it if needed. Resume an upload by reading the remote size with Size
// and appending the rest. ctx bounds the whole transfer. If r fails, the
// part already sent may stay on the server.
func (c *Conn) Append(ctx context.Context, path string, r io.Reader) error {
	return c.store(ctx, "APPE", path, r)
}

func (c *Conn) store(ctx context.Context, verb, path string, src io.Reader) error {
	if err := checkArg(path); err != nil {
		return err
	}
	return c.do(ctx, func() error {
		data, err := c.startTransfer(ctx, 'I', verb+" "+path, 0)
		if err != nil {
			return err
		}
		if err := c.setData(data); err != nil {
			return err
		}
		stop := watch(ctx, data)
		source := &sourceReader{r: src}
		_, werr := io.Copy(data, source)
		stop()
		if tc, ok := data.(*tls.Conn); ok && werr == nil {
			return c.finishTLSUpload(ctx, verb, tc)
		}
		cerr := data.Close()
		c.setData(nil)
		if werr == nil {
			werr = cerr
		}
		if werr != nil {
			if ctxErr(ctx) != nil {
				return werr // end reports ctx
			}
			// the server answers the cut-short upload; after that the
			// control connection is usable again
			r, err := c.endAbandoned()
			if err != nil {
				return err
			}
			if source.err == nil && r.Code >= 400 {
				// The server stopped it, and says why (a full disk).
				return &ReplyError{Command: verb, Code: r.Code, Text: r.Text}
			}
			return &keepConn{fmt.Errorf("ftp: %s: %w", verb, werr)}
		}
		return c.finishTransfer(verb)
	})
}

// How long a TLS upload's data connection is still read before it is
// closed: drainWait once the server has given its final reply, and
// ticketWait when the connection cannot be half-closed.
const (
	drainWait  = 5 * time.Second
	ticketWait = time.Second
)

// finishTLSUpload ends an upload on a TLS data connection. A TLS 1.3
// server sends its session tickets there, which an upload never reads, and
// closing a socket with unread data resets the connection: the server then
// loses the end of the file (vsftpd answers 426). So this says that all is
// sent, with close_notify and a TCP half-close (ProFTPD waits for that),
// and reads until the server closes, taking the final reply meanwhile.
func (c *Conn) finishTLSUpload(ctx context.Context, verb string, data *tls.Conn) error {
	stop := watch(ctx, data)
	defer stop()
	defer c.setData(nil)
	werr := data.CloseWrite()
	halfClosed := false
	if hc, ok := data.NetConn().(interface{ CloseWrite() error }); ok && werr == nil {
		halfClosed = hc.CloseWrite() == nil
	}
	drained := make(chan struct{})
	drain := func() {
		defer close(drained)
		io.Copy(io.Discard, data) // until the server closes, or data.Close
	}
	switch {
	case werr != nil:
		data.Close()
		close(drained)
		if ctxErr(ctx) != nil {
			return werr // end reports ctx
		}
	case halfClosed:
		go drain()
	default:
		// A conn of Options.Dial without CloseWrite: the server may wait
		// for the close, so take what it has sent and close.
		go drain()
		select {
		case <-drained:
		case <-time.After(ticketWait):
		}
		data.Close()
	}
	err := c.finishTransfer(verb)
	if err == nil && werr == nil {
		select {
		case <-drained:
		case <-time.After(drainWait):
		}
	}
	data.Close()
	<-drained
	if werr != nil {
		if err != nil {
			return err
		}
		return &keepConn{fmt.Errorf("ftp: %s: %w", verb, werr)}
	}
	return err
}

// sourceReader keeps the error of an upload's source, to tell it from one
// of the data connection. It also hides the source's WriterTo, so io.Copy
// reads it into the connection's ReadFrom (and errors keep their origin).
type sourceReader struct {
	r   io.Reader
	err error
}

func (s *sourceReader) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	if err != nil && err != io.EOF {
		s.err = err
	}
	return n, err
}

// List returns the lines of a directory listing (LIST) of path, or of the
// current directory when path is empty. The format of the lines is the
// server's (usually like "ls -l"), month names and time zone included. A
// 450 reply in place of the listing, which some servers give for an empty
// directory and ProFTPD to NameList for a missing one, returns no lines and
// no error; vsftpd gives an empty listing for a missing path.
//
// A path that starts with "-" is sent as "./-...", so that the server does
// not read it as options of ls (see Options.ListHidden for the one that is
// useful). Many servers expand wildcards in path, and Pure-FTPd also splits
// it at spaces: for a directory with such a name, ChangeDir to it and list
// "".
//
// Experimental: it may be renamed ListLines, which leaves List for a
// parsed listing.
func (c *Conn) List(ctx context.Context, path string) ([]string, error) {
	return c.list(ctx, "LIST", path)
}

// NameList returns the names in a directory (NLST) of path, or of the
// current directory when path is empty, with the same rules as List. With a
// path, servers usually give each name with the path in front of it, as in
// "path/name"; Pure-FTPd adds "path/." and "path/.." too. Some leave out
// directories or broken links.
//
// Experimental: it may be renamed or changed together with List.
func (c *Conn) NameList(ctx context.Context, path string) ([]string, error) {
	return c.list(ctx, "NLST", path)
}

func (c *Conn) list(ctx context.Context, verb, path string) (lines []string, err error) {
	if err := checkArg(path); err != nil {
		return nil, err
	}
	added := "" // what was put in front of path
	if strings.HasPrefix(path, "-") {
		added = "./"
	}
	plain := verb
	if path != "" {
		plain += " " + added + path
	}
	cmd := plain
	if c.opt.ListHidden {
		cmd = verb + " -a" + plain[len(verb):]
	}
	err = c.do(ctx, func() error {
		data, err := c.startTransfer(ctx, 'A', cmd, 0)
		var re *ReplyError
		// Pure-FTPd's NLST reads "-a" as a name; it lists hidden files
		// without it.
		if verb == "NLST" && cmd != plain && errors.As(err, &re) && re.Code/100 == 5 {
			data, err = c.startTransfer(ctx, 'A', plain, 0)
		}
		if errors.As(err, &re) && re.Code == 450 {
			return nil
		}
		if err != nil {
			return err
		}
		if err := c.setData(data); err != nil {
			return err
		}
		stop := watch(ctx, data)
		var src io.Reader = data
		if c.maxList >= 0 {
			src = io.LimitReader(data, min(c.maxList, math.MaxInt64-1)+1)
		}
		b, rerr := io.ReadAll(src)
		stop()
		tooLarge := rerr == nil && c.maxList >= 0 && int64(len(b)) > c.maxList
		if tooLarge {
			err = c.abort(data)
		} else {
			data.Close()
		}
		c.setData(nil)
		if rerr != nil {
			return fmt.Errorf("ftp: %s: %w", verb, rerr)
		}
		if tooLarge {
			if err != nil {
				return err
			}
			if _, err := c.endAbandoned(); err != nil {
				return err
			}
			return &keepConn{fmt.Errorf("%w: %s over %d bytes", ErrTooLarge, verb, c.maxList)}
		}
		if err := c.finishTransfer(verb); err != nil {
			return err
		}
		for _, l := range bytes.Split(b, []byte{'\n'}) {
			if l = bytes.TrimSuffix(l, []byte{'\r'}); len(l) > 0 {
				line := string(l)
				if verb == "NLST" {
					line = strings.TrimPrefix(line, added)
				}
				lines = append(lines, line)
			}
		}
		return nil
	})
	return lines, err
}

// zoneSuffix is "%zone" for a non-empty IPv6 zone (link-local addresses).
func zoneSuffix(z string) string {
	if z == "" {
		return ""
	}
	return "%" + z
}
