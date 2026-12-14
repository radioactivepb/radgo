package ftp

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// FTP and FTPS (implicit ftps:// and explicit AUTH TLS via SSL/SSLReqd),
// following curl's command sequence and exit codes.

type session struct {
	*Session
	c      *ctrlConn
	host   string
	secure bool // data connections use TLS (PROT P)
	ascii  bool
	data   *ftpData // data connection opened ahead of the transfer commands
	// viaDial: the caller supplied Dial (a proxy, say), so the control
	// connection's remote address may not be the server's
	viaDial bool
}

// prep opens the data connection before TYPE/SIZE/REST and the transfer
// command, which is the order curl uses (and what -D records).
func (s *session) prep() error {
	if s.data != nil {
		return nil
	}
	d, err := s.openData()
	if err != nil {
		return err
	}
	s.data = d
	return nil
}

func (s *session) takeData() (*ftpData, error) {
	if d := s.data; d != nil {
		s.data = nil
		return d, nil
	}
	return s.openData()
}

func (d *ftpData) close() {
	if d == nil {
		return
	}
	if d.conn != nil {
		d.conn.Close()
	}
	if d.ln != nil {
		d.ln.Close()
	}
}

// Run connects to the server named by s.URL and performs the transfer.
func (sess *Session) Run() (err error) {
	if sess.URL == nil {
		return newErr(3, "URL using bad/illegal format or missing URL")
	}
	if sess.Context == nil {
		sess.Context = context.Background()
	}
	if sess.Output == nil {
		sess.Output = io.Discard
	}
	viaDial := sess.Dial != nil
	if !viaDial {
		var d net.Dialer
		sess.Dial = d.DialContext
		defer func() { sess.Dial = nil }()
	}
	sess.Written, sess.Uploaded, sess.Connects, sess.RespCode = 0, 0, 0, 0
	defer func() {
		// a cancelled or timed out Context shows up as an I/O timeout on
		// the connections; report it as what it is
		var fe *Error
		if cerr := sess.Context.Err(); err != nil && cerr != nil && !errors.As(err, &fe) {
			err = cerr
		}
	}()
	u := sess.URL
	host, port := hostPort(u)
	implicit := u.Scheme == "ftps"
	conn, stop, err := sess.dial(host, port, implicit)
	if err != nil {
		return err
	}
	defer conn.Close()
	defer stop()
	c := newCtrl(sess, conn)
	c.hide["PASS"] = true
	s := &session{Session: sess, c: c, host: host, secure: implicit, viaDial: viaDial}
	defer func() { s.data.close() }()

	code, msg, err := c.readReply()
	if err != nil {
		return err
	}
	if code != 220 {
		return newErr(8, "Got a "+strconv.Itoa(code)+" ftp-server response when 220 was expected: "+replyText(msg))
	}
	if !implicit && (s.SSL || s.SSLReqd) {
		ok := false
		for _, m := range []string{"AUTH TLS", "AUTH SSL"} {
			code, _, err := c.cmd(m)
			if err != nil {
				return err
			}
			if code == 234 || code == 334 {
				ok = true
				break
			}
		}
		if ok {
			tc, err := s.startTLS(c.conn, host)
			if err != nil {
				return err
			}
			c.setConn(tc)
			s.secure = true
		} else if s.SSLReqd {
			return newErr(64, "Requested SSL level failed")
		}
	}
	if err := s.login(); err != nil {
		return err
	}
	if s.secure {
		c.cmd("PBSZ 0")
		code, _, err := c.cmd("PROT P")
		if err != nil {
			return err
		}
		if code/100 != 2 {
			if s.SSLReqd || implicit {
				return newErr(64, "Requested SSL level failed")
			}
			s.secure = false
		}
	}
	c.cmd("PWD")
	if err := s.quote(s.Quote, 0); err != nil {
		return err
	}

	// split the path into directories and the file name
	raw := u.EscapedPath()
	typ := ""
	if i := strings.Index(raw, ";type="); i >= 0 {
		typ = strings.ToLower(raw[i+6:])
		raw = raw[:i]
	}
	s.ascii = s.UseASCII || typ == "a"
	// (not stored in s.ListOnly: the Session may be reused for another URL)
	listOnly := s.ListOnly || typ == "d"
	raw = strings.TrimPrefix(raw, "/")
	segs := strings.Split(raw, "/")
	file := segs[len(segs)-1]
	dirs := segs[:len(segs)-1]
	for i := range dirs {
		dirs[i], _ = url.PathUnescape(dirs[i])
	}
	file, _ = url.PathUnescape(file)
	for _, part := range append([]string{file}, dirs...) {
		if hasCtl(part) {
			// curl refuses control characters in the decoded path: they
			// would smuggle extra commands onto the control connection
			return newErr(3, "URL using bad/illegal format or missing URL")
		}
	}
	if err := s.changeDir(dirs); err != nil {
		return err
	}
	target := file
	if s.FTPMethod == "nocwd" && len(dirs) > 0 {
		target = strings.Join(dirs, "/") + "/" + file
		if strings.HasPrefix(s.URL.Path, "//") && !strings.HasPrefix(target, "/") {
			target = "/" + target
		}
	}

	switch {
	case s.Upload != nil:
		if file == "" {
			return newErr(3, "Uploading to a URL without a file name")
		}
		err = s.store(target)
	case file == "" || listOnly:
		// (with -l curl lists the directory even when the URL names a file)
		if s.Head {
			break
		}
		cmd := "LIST"
		if listOnly {
			cmd = "NLST"
		}
		if s.Method != "" {
			cmd = s.Method
		}
		if s.FTPMethod == "nocwd" && file == "" && len(dirs) > 0 {
			// without CWD the directory is named in the LIST itself
			arg := strings.Join(dirs, "/")
			if strings.HasPrefix(s.URL.Path, "//") && !strings.HasPrefix(arg, "/") {
				arg = "/" + arg
			}
			if arg != "" {
				cmd += " " + arg
			}
		}
		err = s.retrieve(cmd, -1, true)
	case s.Head:
		if err = s.head(target); err == nil {
			err = s.quote(s.Quote, '+')
		}
	default:
		err = s.download(target)
	}
	if err != nil {
		return err
	}
	if err := s.quote(s.Quote, '-'); err != nil {
		return err
	}
	c.quit("QUIT")
	return nil
}

func (s *session) login() error {
	c := s.c
	user, pass := s.User, s.Pass
	if user == "" {
		user, pass = "anonymous", "ftp@example.com"
	}
	code, _, err := c.cmd("USER " + user)
	if err != nil {
		return err
	}
	if code == 530 && s.FTPAltUser != "" {
		code, _, err = c.cmd(s.FTPAltUser)
		if err != nil {
			return err
		}
	}
	if code == 331 {
		code, _, err = c.cmd("PASS " + pass)
		if err != nil {
			return err
		}
	}
	if code == 332 {
		if s.FTPAccount == "" {
			return newErr(67, "ACCT requested but none available")
		}
		code, _, err = c.cmd("ACCT " + s.FTPAccount)
		if err != nil {
			return err
		}
	}
	if code/100 != 2 {
		return newErr(67, "Access denied: "+strconv.Itoa(code))
	}
	return nil
}

// quote runs -Q commands: prefix '-' after the transfer, '+' after
// changing directory, none before; a leading '*' ignores failures.
func (s *session) quote(cmds []string, when byte) error {
	for _, q := range cmds {
		q = strings.TrimSpace(q)
		phase := byte(0)
		if q != "" && (q[0] == '-' || q[0] == '+') {
			phase, q = q[0], q[1:]
		}
		if phase != when {
			continue
		}
		ignore := strings.HasPrefix(q, "*")
		q = strings.TrimPrefix(q, "*")
		code, msg, err := s.c.cmd(q)
		if err != nil {
			return err
		}
		if code >= 400 && !ignore {
			return newErr(21, "QUOT command failed with "+strconv.Itoa(code)+": "+replyText(msg))
		}
	}
	return nil
}

func (s *session) changeDir(dirs []string) error {
	if len(dirs) == 0 || s.FTPMethod == "nocwd" {
		return nil
	}
	abs := strings.HasPrefix(s.URL.Path, "//")
	if s.FTPMethod == "singlecwd" {
		p := strings.Join(dirs, "/")
		if abs && !strings.HasPrefix(p, "/") {
			p = "/" + p
		}
		if p == "" {
			return nil
		}
		code, _, err := s.c.cmd("CWD " + p)
		if err != nil {
			return err
		}
		if code/100 != 2 {
			return newErr(9, "Server denied you to change to the given directory")
		}
		return nil
	}
	for i, d := range dirs {
		if d == "" {
			if i == 0 && abs {
				d = "/"
			} else {
				continue
			}
		}
		code, _, err := s.c.cmd("CWD " + d)
		if err != nil {
			return err
		}
		if code/100 == 2 {
			continue
		}
		if s.FTPCreateDirs && s.Upload != nil {
			s.c.cmd("MKD " + d)
			if code, _, err = s.c.cmd("CWD " + d); err != nil {
				return err
			}
			if code/100 == 2 {
				continue
			}
		}
		return newErr(9, "Server denied you to change to the given directory")
	}
	return nil
}

func (s *session) setType() error {
	t := "I"
	if s.ascii {
		t = "A"
	}
	code, _, err := s.c.cmd("TYPE " + t)
	if err != nil {
		return err
	}
	if code/100 != 2 {
		return newErr(17, "Couldn't set desired mode")
	}
	return nil
}

// size asks for the file size (-1 when unknown). A 550 answer means the
// file does not exist, which ends downloads the way curl ends them.
func (s *session) size(name string) (int64, error) {
	code, msg, err := s.c.cmd("SIZE " + name)
	if err != nil {
		return -1, err
	}
	if code == 550 {
		return -1, newErr(78, "The file does not exist")
	}
	if code != 213 {
		return -1, nil
	}
	n, err := strconv.ParseInt(strings.TrimSpace(replyText(msg)), 10, 64)
	if err != nil {
		return -1, nil
	}
	return n, nil
}

// head is -I: curl prints what MDTM, SIZE and REST tell it as headers.
func (s *session) head(name string) error {
	var b strings.Builder
	emit := func(line string) {
		s.header(line)
		b.WriteString(line)
	}
	code, msg, err := s.c.cmd("MDTM " + name)
	if err != nil {
		return err
	}
	if code == 213 {
		v := strings.TrimSpace(replyText(msg))
		if t, err := time.Parse("20060102150405", v[:min(14, len(v))]); err == nil {
			emit("Last-Modified: " + t.UTC().Format("Mon, 02 Jan 2006 15:04:05 GMT") + "\r\n")
		}
	}
	if err := s.setType(); err != nil {
		return err
	}
	n, err := s.size(name)
	if err != nil {
		return err
	}
	if n >= 0 {
		emit(fmt.Sprintf("Content-Length: %d\r\n", n))
	}
	if code, _, err := s.c.cmd("REST 0"); err != nil {
		return err
	} else if code == 350 {
		emit("Accept-ranges: bytes\r\n")
	}
	_, err = io.WriteString(s.Output, b.String())
	return err
}

func (s *session) download(name string) error {
	if err := s.prep(); err != nil {
		return err
	}
	if err := s.setType(); err != nil {
		return err
	}
	if err := s.quote(s.Quote, '+'); err != nil {
		return err
	}
	// like curl, no SIZE in ASCII mode (the size on the wire differs) or
	// with --ignore-content-length
	size := int64(-1)
	if !s.ascii && !s.IgnoreContentLength {
		var err error
		if size, err = s.size(name); err != nil {
			return err
		}
	}
	if s.MaxFilesize > 0 && size > s.MaxFilesize {
		return ErrTooLarge
	}
	off := s.resumeFrom()
	if off > 0 {
		if size >= 0 && off >= size {
			if off == size {
				s.info("File already completely downloaded")
				return nil
			}
			return newErr(36, "Offset ("+strconv.FormatInt(off, 10)+") was beyond the end of the file ("+strconv.FormatInt(size, 10)+")")
		}
		code, _, err := s.c.cmd("REST " + strconv.FormatInt(off, 10))
		if err != nil {
			return err
		}
		if code != 350 {
			return newErr(36, "Couldn't use REST")
		}
		if size > 0 {
			size -= off
		}
	}
	if rg := s.Range; rg != "" && size > 0 {
		lo, hi, ok := parseByteRange(rg, size)
		if ok {
			if lo > 0 {
				// without REST the server would send the wrong bytes
				code, _, err := s.c.cmd("REST " + strconv.FormatInt(lo, 10))
				if err != nil {
					return err
				}
				if code != 350 {
					return newErr(36, "Couldn't use REST")
				}
			}
			return s.retrieveLimit("RETR "+name, hi-lo+1)
		}
	}
	if size >= 0 && !s.ascii {
		// like curl, stop at the size the server reported instead of
		// waiting for the data connection to close
		return s.transfer("RETR "+name, func(r io.Reader) error {
			if err := s.copyBody(io.LimitReader(r, size), size); err != nil {
				return err
			}
			if s.Written < size {
				return newErr(18, fmt.Sprintf("transfer closed with %d bytes remaining to read", size-s.Written))
			}
			return nil
		}, false)
	}
	return s.retrieve("RETR "+name, size, false)
}

func (s *session) retrieveLimit(cmd string, n int64) error {
	return s.transfer(cmd, func(r io.Reader) error {
		err := s.copyBody(io.LimitReader(r, n), n)
		return err
	}, true)
}

func (s *session) retrieve(cmd string, size int64, listing bool) error {
	ascii := s.ascii
	if listing {
		if err := s.prep(); err != nil {
			return err
		}
		// listings use ASCII mode like curl
		s.c.cmd("TYPE A")
		ascii = true
	}
	return s.transfer(cmd, func(r io.Reader) error {
		if ascii {
			r = newLFReader(r) // curl turns CRLF into LF for ASCII transfers
			size = -1
		}
		return s.copyBody(r, size)
	}, false)
}

// lfReader converts line ends the way curl does for ASCII transfers: CRLF
// becomes LF, and so does a CR on its own.
type lfReader struct {
	br *bufio.Reader
}

func newLFReader(r io.Reader) *lfReader { return &lfReader{br: bufio.NewReaderSize(r, 32<<10)} }

func (l *lfReader) Read(p []byte) (int, error) {
	n := 0
	for n < len(p) {
		if n > 0 && l.br.Buffered() == 0 {
			break // return what we have instead of blocking
		}
		c, err := l.br.ReadByte()
		if err != nil {
			if n > 0 {
				return n, nil
			}
			return 0, err
		}
		if c == '\r' {
			if next, err := l.br.Peek(1); err == nil && next[0] == '\n' {
				continue
			}
			c = '\n' // curl turns a lone CR into LF as well
		}
		p[n] = c
		n++
	}
	return n, nil
}

func (s *session) store(name string) error {
	if err := s.prep(); err != nil {
		return err
	}
	if err := s.setType(); err != nil {
		return err
	}
	if err := s.quote(s.Quote, '+'); err != nil {
		return err
	}
	cmd := "STOR "
	if s.Append {
		cmd = "APPE "
	}
	up := s.Upload
	if off := s.resumeFrom(); off != 0 {
		if off < 0 {
			n, _ := s.size(name) // a missing file just means "from the start"
			off = max(n, 0)
		}
		if off > 0 && s.UploadSize > 0 && off >= s.UploadSize {
			s.info("File already completely uploaded")
			return nil
		}
		if off > 0 {
			if _, err := io.CopyN(io.Discard, up, off); err != nil {
				return newErr(36, "Could only read part of the local file to resume")
			}
		}
		cmd = "APPE "
	}
	return s.transferUp(cmd+name, up)
}

// dataConn opens the data connection: passive (EPSV, then PASV) or
// active (EPRT/PORT with -P).
type ftpData struct {
	conn net.Conn
	ln   net.Listener
}

func (s *session) openData() (*ftpData, error) {
	if s.FTPPort != "" {
		return s.active()
	}
	ctrlHost := hostOf(s.c.conn.RemoteAddr())
	if s.viaDial {
		// the control connection may end at a proxy: have Dial reach the
		// server by name again, as gurl did through its proxies
		ctrlHost = s.host
	}
	if !s.DisableEPSV {
		code, msg, err := s.c.cmd("EPSV")
		if err != nil {
			return nil, err
		}
		if code == 229 {
			t := replyText(msg)
			i := strings.Index(t, "(")
			j := strings.LastIndex(t, ")")
			if i >= 0 && j > i {
				parts := strings.Split(t[i+1:j], string(t[i+1]))
				if len(parts) >= 4 {
					port := parts[3]
					conn, err := s.dialData(ctrlHost, port)
					if err != nil {
						return nil, err
					}
					return &ftpData{conn: conn}, nil
				}
			}
			return nil, newErr(13, "Weird EPSV reply")
		}
	}
	code, msg, err := s.c.cmd("PASV")
	if err != nil {
		return nil, err
	}
	if code != 227 {
		return nil, newErr(13, "Couldn't use passive mode (PASV not accepted)")
	}
	t := replyText(msg)
	start := strings.IndexAny(t, "0123456789")
	if start < 0 {
		return nil, newErr(14, "Weird 227 format")
	}
	end := start
	for end < len(t) && (t[end] == ',' || (t[end] >= '0' && t[end] <= '9')) {
		end++
	}
	nums := strings.Split(t[start:end], ",")
	if len(nums) != 6 {
		return nil, newErr(14, "Weird 227 format")
	}
	var v [6]int
	for i, n := range nums {
		var err error
		if v[i], err = strconv.Atoi(n); err != nil || v[i] > 255 {
			return nil, newErr(14, "Weird 227 format")
		}
	}
	host := ctrlHost // like curl, ignore the address in the reply by default
	if s.FTPUsePasvIP {
		host = fmt.Sprintf("%d.%d.%d.%d", v[0], v[1], v[2], v[3])
	}
	conn, err := s.dialData(host, strconv.Itoa(v[4]<<8|v[5]))
	if err != nil {
		return nil, err
	}
	return &ftpData{conn: conn}, nil
}

func (s *session) dialData(host, port string) (net.Conn, error) {
	s.info("Connecting to %s port %s", host, port)
	c, err := s.Dial(s.Context, "tcp", net.JoinHostPort(host, port))
	if err != nil {
		return nil, newErr(15, fmt.Sprintf("Failed to connect to %s port %s: %v", host, port, err))
	}
	s.Connects++ // curl counts a passive data connection too
	return c, nil
}

func (s *session) active() (*ftpData, error) {
	la := s.c.conn.LocalAddr()
	if tc, ok := s.c.conn.(interface{ NetConn() net.Conn }); ok {
		la = tc.NetConn().LocalAddr()
	}
	local, isTCP := la.(*net.TCPAddr)
	if !isTCP {
		// a Dial that does not return TCP connections
		return nil, newErr(30, "active mode needs a TCP control connection")
	}
	ip := local.IP
	port := 0
	spec := s.FTPPort
	if spec != "-" {
		h, p, err := net.SplitHostPort(spec)
		if err != nil {
			h = spec
		}
		if p != "" {
			p, _, _ = strings.Cut(p, "-")
			port, _ = strconv.Atoi(p)
		}
		if h != "" {
			if a, err := interfaceAddr(h); err == nil {
				ip = a
			}
		}
	}
	ln, err := net.ListenTCP("tcp", &net.TCPAddr{IP: ip, Port: port})
	if err != nil {
		return nil, newErr(30, "bind(port="+strconv.Itoa(port)+") failed: "+err.Error())
	}
	lp := ln.Addr().(*net.TCPAddr).Port
	var ok bool
	if !s.DisableEPRT {
		af := 1
		if ip.To4() == nil {
			af = 2
		}
		code, _, err := s.c.cmd(fmt.Sprintf("EPRT |%d|%s|%d|", af, ip.String(), lp))
		if err != nil {
			ln.Close()
			return nil, err
		}
		ok = code/100 == 2
	}
	if !ok {
		ip4 := ip.To4()
		if ip4 == nil {
			ln.Close()
			return nil, newErr(30, "PORT failed: IPv6 needs EPRT")
		}
		code, _, err := s.c.cmd(fmt.Sprintf("PORT %d,%d,%d,%d,%d,%d", ip4[0], ip4[1], ip4[2], ip4[3], lp>>8, lp&255))
		if err != nil {
			ln.Close()
			return nil, err
		}
		if code/100 != 2 {
			ln.Close()
			return nil, newErr(30, "PORT command failed")
		}
	}
	return &ftpData{ln: ln}, nil
}

// ready accepts an active connection and starts TLS on the data channel.
func (s *session) ready(d *ftpData) (net.Conn, error) {
	if d.ln != nil {
		d.ln.(*net.TCPListener).SetDeadline(time.Now().Add(max(s.ConnectTimeout, 60*time.Second)))
		c, err := d.ln.Accept()
		d.ln.Close()
		if err != nil {
			return nil, newErr(10, "Accept failed: "+err.Error())
		}
		d.conn = c
	}
	if s.secure {
		tc, err := s.startTLS(d.conn, s.host)
		if err != nil {
			d.conn.Close()
			return nil, err
		}
		d.conn = tc
	}
	if dl, ok := s.Context.Deadline(); ok {
		d.conn.SetDeadline(dl)
	}
	return d.conn, nil
}

// watch unblocks I/O on a data connection when the transfer is cancelled
// (Ctrl-C, SIGTERM); the returned func ends the watch.
func (s *session) watch(conn net.Conn) func() bool {
	return context.AfterFunc(s.Context, func() { conn.SetDeadline(time.Unix(1, 0)) })
}

func (s *session) transfer(cmd string, consume func(io.Reader) error, partial bool) error {
	d, err := s.takeData()
	if err != nil {
		return err
	}
	code, msg, err := s.c.cmd(cmd)
	if err != nil {
		d.close()
		return err
	}
	if code != 150 && code != 125 {
		d.close()
		verb, _, _ := strings.Cut(strings.TrimSpace(cmd), " ")
		// curl: RETR 550 is "not found" (78); a listing answered 450 simply
		// has no entries; everything else is exit 19
		switch {
		case verb == "RETR" && code == 550:
			return newErr(78, "The file does not exist")
		case verb != "RETR" && code == 450:
			return nil
		}
		return newErr(19, fmt.Sprintf("RETR response: %d", code))
	}
	conn, err := s.ready(d)
	if err != nil {
		return err
	}
	defer s.watch(conn)()
	err = consume(conn)
	if err != nil && s.Context.Err() != nil {
		conn.Close()
		return s.Context.Err()
	}
	if partial {
		// curl stops a ranged transfer with ABOR
		conn.Close()
		if s.c.send("ABOR") == nil {
			s.c.readReply() // 426 or 226
		}
		return err
	}
	conn.Close()
	if err != nil {
		return err
	}
	code, msg, err = s.c.readReply()
	if err != nil {
		return err
	}
	if code/100 != 2 {
		return newErr(18, "Transfer failed: "+strconv.Itoa(code)+" "+replyText(msg))
	}
	return nil
}

func (s *session) transferUp(cmd string, r io.Reader) error {
	d, err := s.takeData()
	if err != nil {
		return err
	}
	code, msg, err := s.c.cmd(cmd)
	if err != nil {
		d.close()
		return err
	}
	if code != 150 && code != 125 {
		d.close()
		return newErr(25, fmt.Sprintf("Failed FTP upload: %d %s", code, replyText(msg)))
	}
	conn, err := s.ready(d)
	if err != nil {
		return err
	}
	defer s.watch(conn)()
	var src io.Reader = r
	if s.CRLF {
		src = &crlfReader{r: r}
	}
	n, err := io.Copy(conn, src)
	s.Uploaded = n
	conn.Close()
	if err != nil {
		return newErr(55, "Failed sending data to the peer: "+err.Error())
	}
	code, msg, err = s.c.readReply()
	if err != nil {
		return err
	}
	if code/100 != 2 {
		return newErr(25, fmt.Sprintf("Upload failed: %d %s", code, replyText(msg)))
	}
	return nil
}

// crlfReader converts LF to CRLF (--crlf).
type crlfReader struct {
	r    io.Reader
	prev byte
	buf  []byte
	err  error // held back until buf is drained
}

func (c *crlfReader) Read(p []byte) (int, error) {
	if len(c.buf) > 0 {
		n := copy(p, c.buf)
		c.buf = c.buf[n:]
		return n, nil
	}
	if c.err != nil {
		return 0, c.err
	}
	tmp := make([]byte, max(len(p)/2, 1))
	n, err := c.r.Read(tmp)
	out := make([]byte, 0, n*2)
	for _, b := range tmp[:n] {
		if b == '\n' && c.prev != '\r' {
			out = append(out, '\r')
		}
		out = append(out, b)
		c.prev = b
	}
	k := copy(p, out)
	c.buf = out[k:]
	if err != nil && len(c.buf) > 0 {
		c.err, err = err, nil
	}
	return k, err
}
