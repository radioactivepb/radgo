package ftp

// What vsftpd 3.0.5, ProFTPD 1.3.8b and Pure-FTPd 1.0.50 did with this
// client, played back by a small server: the replies are theirs.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"strings"
	"testing"
	"time"
)

// session is one control connection to a playback server.
type session struct {
	t      *testing.T
	ctl    net.Conn
	br     *bufio.Reader
	ln     net.Listener // for the next data connection
	tlsCfg *tls.Config
}

func (s *session) say(lines ...string) {
	for _, l := range lines {
		io.WriteString(s.ctl, l+"\r\n")
	}
}

func (s *session) line() string {
	l, err := s.br.ReadString('\n')
	if err != nil {
		return ""
	}
	return strings.TrimRight(l, "\r\n")
}

// data says preliminary and accepts the data connection, returning it and,
// with TLS, the TCP connection under it.
func (s *session) data(preliminary string) (conn, raw net.Conn) {
	s.say(preliminary)
	raw, err := s.ln.Accept()
	s.ln.Close()
	if err != nil {
		s.t.Error(err)
		return nil, nil
	}
	s.t.Cleanup(func() { raw.Close() })
	raw.SetDeadline(time.Now().Add(20 * time.Second))
	if s.tlsCfg == nil {
		return raw, raw
	}
	tc := tls.Server(raw, s.tlsCfg)
	if err := tc.Handshake(); err != nil {
		s.t.Error(err)
	}
	return tc, raw
}

// playback serves one control connection, logging in by itself and calling
// handle for each other command. It returns the address and the commands
// received, to be read once the client is done.
func playback(t *testing.T, tlsCfg *tls.Config, handle func(s *session, verb, arg string)) (string, func() []string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var log []string
	done := make(chan struct{})
	var ctl net.Conn
	accepted := make(chan struct{})
	t.Cleanup(func() {
		ln.Close()
		<-accepted
		if ctl != nil {
			ctl.Close()
		}
		<-done
	})
	go func() {
		defer close(done)
		c, err := ln.Accept()
		if err != nil {
			close(accepted)
			return
		}
		ctl = c
		close(accepted)
		defer c.Close()
		s := &session{t: t, ctl: c, br: bufio.NewReader(c)}
		s.say("220 hi")
		for {
			line := s.line()
			if line == "" {
				return
			}
			log = append(log, line)
			verb, arg, _ := strings.Cut(line, " ")
			switch verb {
			case "AUTH":
				s.say("234 go on")
				s.ctl = tls.Server(c, tlsCfg)
				s.br = bufio.NewReader(s.ctl)
				s.tlsCfg = tlsCfg
			case "USER":
				s.say("230 in")
			case "PBSZ", "PROT", "TYPE":
				s.say("200 ok")
			case "EPSV":
				s.ln, err = net.Listen("tcp", "127.0.0.1:0")
				if err != nil {
					t.Error(err)
					return
				}
				s.say(fmt.Sprintf("229 Entering Extended Passive Mode (|||%d|)", s.ln.Addr().(*net.TCPAddr).Port))
			case "QUIT":
				s.say("221 bye")
				return
			default:
				handle(s, verb, arg)
			}
		}
	}()
	return ln.Addr().String(), func() []string {
		ctl.Close()
		<-done
		return log
	}
}

// sendTicket sends bytes that an uploading client has not read yet, as
// OpenSSL does with its session tickets: it sends them once it has the
// client's Finished, later than Go's server does.
func sendTicket(conn net.Conn) {
	time.Sleep(20 * time.Millisecond)
	conn.Write([]byte("ticket"))
}

// A TLS 1.3 server sends session tickets on the data connection, which an
// upload never reads: closing the socket then reset the connection and the
// server lost the end of the file (vsftpd: 426). ProFTPD also waits for
// the TCP end after close_notify.
func TestTLSUploadArrivesWhole(t *testing.T) {
	srvCfg, pool := testCert(t)
	for _, size := range []int{10, 4 << 20} {
		var got []byte
		addr, _ := playback(t, srvCfg, func(s *session, verb, arg string) {
			conn, raw := s.data("150 Ok to send data.")
			sendTicket(conn)
			time.Sleep(200 * time.Millisecond) // the client is done writing, or full
			b, err := io.ReadAll(conn)
			if err == nil {
				_, err = io.Copy(io.Discard, raw)
			}
			got = b
			conn.Close()
			if err != nil {
				s.say("426 Failure reading network stream.")
				return
			}
			s.say("226 Transfer complete.")
		})
		c := dial(t, addr, &Options{TLS: ExplicitTLS, TLSConfig: &tls.Config{RootCAs: pool}})
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		data := bytes.Repeat([]byte{'x'}, size)
		start := time.Now()
		if err := c.Store(ctx, "f", bytes.NewReader(data)); err != nil {
			t.Fatalf("%d bytes: %v", size, err)
		}
		if !bytes.Equal(got, data) {
			t.Fatalf("%d bytes: the server got %d", size, len(got))
		}
		if d := time.Since(start); d > 8*time.Second {
			t.Errorf("%d bytes took %v", size, d)
		}
	}
}

// noHalfClose is a connection of an Options.Dial that cannot half-close.
type noHalfClose struct{ net.Conn }

func TestTLSUploadWithoutHalfClose(t *testing.T) {
	srvCfg, pool := testCert(t)
	var got []byte
	// ProFTPD: the reply comes only after the TCP end.
	addr, _ := playback(t, srvCfg, func(s *session, verb, arg string) {
		conn, raw := s.data("150 Ok to send data.")
		sendTicket(conn)
		got, _ = io.ReadAll(conn)
		_, err := io.Copy(io.Discard, raw)
		conn.Close()
		if err != nil {
			s.say("426 Failure reading network stream.")
			return
		}
		s.say("226 Transfer complete.")
	})
	c := dial(t, addr, &Options{TLS: ExplicitTLS, TLSConfig: &tls.Config{RootCAs: pool, ServerName: "127.0.0.1"},
		Dial: func(ctx context.Context, network, a string) (net.Conn, error) {
			conn, err := new(net.Dialer).DialContext(ctx, network, addrFor(addr, a))
			return noHalfClose{conn}, err
		}})
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := c.Store(ctx, "f", strings.NewReader("hello")); err != nil {
		t.Fatal(err)
	}
	if string(got) != "hello" {
		t.Fatalf("the server got %q", got)
	}
}

// addrFor gives a data address dialed by name the control address's host.
func addrFor(ctl, addr string) string {
	host, _, _ := net.SplitHostPort(ctl)
	_, port, _ := net.SplitHostPort(addr)
	return net.JoinHostPort(host, port)
}

// The replies to a download given up differ between servers, in number and
// code. The commands that follow must get their own replies.
func TestAbandonedDownload(t *testing.T) {
	for _, srv := range []struct {
		name    string
		replies []string
		pwd     string // the answer to PWD, if not the usual one
	}{
		{name: "vsftpd", replies: []string{"426 Failure writing network stream.", "225 No transfer to ABOR."}},
		{name: "ProFTPD", replies: []string{"226 Abort successful", "426 Transfer aborted. Data connection closed"}},
		{name: "ProFTPD without a reply to ABOR", replies: []string{"426 Transfer aborted. Data connection closed"}},
		{name: "Pure-FTPd", replies: []string{
			"150 0.000 seconds (measured here), 2649.83 Mbytes per second",
			"226 Since you see this ABOR must've succeeded",
		}},
		// Pure-FTPd when no ABOR reaches it: no final reply at all
		{name: "Pure-FTPd, statistics only", replies: []string{"150 0.000 seconds (measured here), 676.50 Mbytes per second"}},
		{name: "200 to ABOR", replies: []string{"426 aborted", "200 ABOR ok"}},
		// vsftpd with cmds_allowed lacking ABOR, then lacking PWD
		{name: "ABOR refused", replies: []string{"426 Failure writing network stream.", "550 Permission denied."}},
		{name: "PWD refused", replies: []string{"426 Failure writing network stream.", "226 Abort successful"},
			pwd: "502 Command not implemented."},
		{name: "200 to ABOR, PWD refused", replies: []string{"426 aborted", "200 ABOR ok"}, pwd: "500 Unknown command."},
		{name: "ABOR and PWD refused", replies: []string{"226 Transfer complete.", "550 Permission denied."},
			pwd: "550 Permission denied."},
		{name: "directory gone", replies: []string{"426 aborted", "225 No transfer to ABOR."},
			pwd: "550 Failed to get current directory."},
	} {
		t.Run(srv.name, func(t *testing.T) {
			addr, commands := playback(t, nil, func(s *session, verb, arg string) {
				switch verb {
				case "RETR":
					conn, _ := s.data("150 Accepted data connection")
					conn.Write([]byte("0123456789"))
					// ProFTPD ends the session if the client closes
					// while it writes and has not sent ABOR.
					if l := s.line(); l != "ABOR" {
						s.t.Errorf("got %q during the transfer, want ABOR", l)
						s.ctl.Close()
						return
					}
					io.Copy(io.Discard, conn)
					conn.Close()
					s.say(srv.replies...)
				case "PWD":
					if srv.pwd != "" {
						s.say(srv.pwd)
						return
					}
					s.say(`257 "/home" is the current directory`)
				case "SIZE":
					s.say("213 6")
				}
			})
			c := dial(t, addr, nil)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			r, err := c.Retrieve(ctx, "big", 0)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := io.ReadFull(r, make([]byte, 10)); err != nil {
				t.Fatal(err)
			}
			if err := r.Close(); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if n, err := c.Size(ctx, "f"); err != nil || n != 6 {
					t.Fatalf("Size = %d %v", n, err)
				}
				d, err := c.CurrentDir(ctx)
				if srv.pwd != "" {
					var re *ReplyError
					if !errors.As(err, &re) || re.Command != "PWD" || fmt.Sprint(re.Code) != srv.pwd[:3] {
						t.Fatalf("CurrentDir = %q %v", d, err)
					}
				} else if err != nil || d != "/home" {
					t.Fatalf("CurrentDir = %q %v", d, err)
				}
			}
			commands()
		})
	}
}

// A whole reply with text that cannot be used leaves replies and commands in
// step, so the Conn goes on.
func TestUnusableAnswerKeepsConn(t *testing.T) {
	addr, _ := playback(t, nil, func(s *session, verb, arg string) {
		switch verb {
		case "SIZE":
			s.say("213 many")
		case "MDTM":
			s.say("213 yesterday")
		case "PWD":
			s.say("257 /home is the current directory")
		case "NOOP":
			s.say("200 ok")
		}
	})
	c := dial(t, addr, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for what, call := range map[string]func() error{
		"Size":       func() error { _, err := c.Size(ctx, "f"); return err },
		"ModTime":    func() error { _, err := c.ModTime(ctx, "f"); return err },
		"CurrentDir": func() error { _, err := c.CurrentDir(ctx); return err },
	} {
		if err := call(); !errors.Is(err, ErrProtocol) {
			t.Errorf("%s = %v, want ErrProtocol", what, err)
		}
		if r, err := c.Cmd(ctx, "NOOP"); err != nil || r.Code != 200 {
			t.Fatalf("after %s: %v %v", what, r, err)
		}
	}
}

// An upload the server cuts off reports the server's reason, not the broken
// pipe (ProFTPD's MaxStoreFileSize).
func TestStoreRefusedByServer(t *testing.T) {
	addr, _ := playback(t, nil, func(s *session, verb, arg string) {
		switch verb {
		case "STOR":
			conn, _ := s.data("150 Opening BINARY mode data connection for f")
			io.ReadFull(conn, make([]byte, 1000))
			conn.Close()
			s.say("552 Transfer aborted. File too large")
		case "PWD":
			s.say(`257 "/" is the current directory`)
		}
	})
	c := dial(t, addr, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	err := c.Store(ctx, "f", bytes.NewReader(make([]byte, 16<<20)))
	var re *ReplyError
	if !errors.As(err, &re) || re.Code != 552 || re.Command != "STOR" {
		t.Fatalf("Store = %v", err)
	}
	if _, err := c.CurrentDir(ctx); err != nil {
		t.Fatal(err)
	}
}

func listServer(t *testing.T, listing map[string]string) (string, func() []string) {
	return playback(t, nil, func(s *session, verb, arg string) {
		out, ok := listing[strings.TrimSpace(verb+" "+arg)]
		if !ok {
			// Pure-FTPd's NLST takes "-a" for a name
			s.ln.Close()
			s.say("550 Can't check for file existence")
			return
		}
		conn, _ := s.data("150 Accepted data connection")
		io.WriteString(conn, out)
		conn.Close()
		s.say("226 done")
	})
}

// vsftpd and ProFTPD read a path that starts with "-" as options of ls, and
// answer with the current directory's listing.
func TestListDashPath(t *testing.T) {
	addr, commands := listServer(t, map[string]string{
		"LIST ./-d": "-rw-r--r--    1 0  0  2 Dec 25 11:31 f\r\n",
		"NLST ./-d": "./-d/f\r\n", // vsftpd keeps the "./"
	})
	c := dial(t, addr, nil)
	ctx := context.Background()
	if l, err := c.ListLines(ctx, "-d"); err != nil || len(l) != 1 {
		t.Fatalf("List = %q %v", l, err)
	}
	if l, err := c.NameList(ctx, "-d"); err != nil || !slices.Equal(l, []string{"-d/f"}) {
		t.Fatalf("NameList = %q %v", l, err)
	}
	commands()
}

func TestListHidden(t *testing.T) {
	addr, commands := listServer(t, map[string]string{
		"LIST -a":   "-rw-r--r--    1 0  0  2 Dec 25 11:31 .hidden\r\n",
		"LIST -a d": "",
		"NLST":      ".hidden\r\nplain\r\n",
		"NLST d":    "d/.hidden\r\n",
	})
	c := dial(t, addr, &Options{ListHidden: true})
	ctx := context.Background()
	if l, err := c.ListLines(ctx, ""); err != nil || len(l) != 1 {
		t.Fatalf("List = %q %v", l, err)
	}
	if l, err := c.ListLines(ctx, "d"); err != nil || len(l) != 0 {
		t.Fatalf("List d = %q %v", l, err)
	}
	// refused with -a, so asked without
	if l, err := c.NameList(ctx, ""); err != nil || len(l) != 2 {
		t.Fatalf("NameList = %q %v", l, err)
	}
	if l, err := c.NameList(ctx, "d"); err != nil || len(l) != 1 {
		t.Fatalf("NameList d = %q %v", l, err)
	}
	got := commands()
	for _, want := range []string{"LIST -a", "LIST -a d", "NLST -a", "NLST", "NLST -a d", "NLST d"} {
		if !slices.Contains(got, want) {
			t.Errorf("no %q in %q", want, got)
		}
	}
}

// A 1xx reply to Cmd is followed by one that would answer the next command.
func TestCmdPreliminary(t *testing.T) {
	addr, _ := playback(t, nil, func(s *session, verb, arg string) {
		switch verb {
		case "SITE":
			s.say("150 working", "200 done")
		case "PWD":
			s.say(`257 "/"`)
		}
	})
	c := dial(t, addr, nil)
	ctx := context.Background()
	if r, err := c.Cmd(ctx, "SITE SLOW"); err != nil || r.Code != 150 {
		t.Fatalf("Cmd = %v %v", r, err)
	}
	if d, err := c.CurrentDir(ctx); err == nil || !strings.Contains(err.Error(), "preliminary") {
		t.Fatalf("CurrentDir after a 1xx = %q %v", d, err)
	}
}
