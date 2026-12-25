package mailsubmit

import (
	"bufio"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/auth/oauth2"
	"git.radon.win/radon/radgo/radlib/auth/sasl"
)

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

func ctxT(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	return ctx
}

const msg = "Subject: hi\nFrom: a@example.com\n\n.leading dot\nbare cr\rend\r\n..two\n."

// stuffed is msg as it goes over the wire, before the final ".".
const stuffed = "Subject: hi\r\nFrom: a@example.com\r\n\r\n..leading dot\r\nbare cr\r\nend\r\n...two\r\n..\r\n"

func TestSendStartTLSPipelined(t *testing.T) {
	var log logger
	addr := serve(t, func(s *sconn) {
		s.greet("PIPELINING", "STARTTLS", "AUTH LOGIN")
		s.startTLS()
		s.ehlo("PIPELINING", "SIZE 1000000", "ENHANCEDSTATUSCODES", "8BITMIME", "AUTH PLAIN LOGIN", "AUTH=XYZ")
		s.expect("AUTH PLAIN " + b64("\x00me@example.com\x00s3cret pw"))
		s.send("235 2.7.0 ok")
		// MAIL and both RCPTs arrive before any reply.
		s.expect("MAIL FROM:<me@example.com> SIZE=" + "120")
		s.expect("RCPT TO:<a@example.com>")
		s.expect("RCPT TO:<b@xn--bcher-kva.example>")
		s.send("250 2.1.0 ok", "250 2.1.5 ok", "251 2.1.5 will forward")
		s.expect("DATA")
		s.send("354 go")
		if got := s.data(); got != stuffed {
			s.fail("data %q, want %q", got, stuffed)
		}
		s.send("250 2.0.0 queued as 1")
		// A second message on the same connection.
		s.expect("MAIL FROM:<>")
		s.expect("RCPT TO:<a@example.com>")
		s.send("250 ok", "250 ok")
		s.expect("DATA")
		s.send("354 go")
		if got := s.data(); got != "x\r\n" {
			s.fail("data %q", got)
		}
		s.send("250 ok")
		s.expect("QUIT")
		s.send("221 bye")
	})
	o := tlsOpts(t, StartTLS)
	o.Credentials = &sasl.Credentials{Username: "me@example.com", Password: "s3cret pw"}
	o.OnCommand, o.OnReply = log.hook("C: "), log.hook("S: ")
	ctx := ctxT(t)
	c, err := Dial(ctx, addr, o)
	must(t, err)
	defer c.Close()
	if st, ok := c.TLSConnectionState(); !ok || !st.HandshakeComplete {
		t.Error("no TLS state")
	}
	if ok, p := c.Extension("auth"); !ok || p != "PLAIN LOGIN XYZ" {
		t.Errorf("AUTH extension %v %q", ok, p)
	}
	if ok, _ := c.Extension("STARTTLS"); ok {
		t.Error("extensions from before TLS kept")
	}
	if c.MaxSize() != 1000000 {
		t.Errorf("MaxSize = %d", c.MaxSize())
	}
	must(t, c.Send(ctx, "me@example.com", []string{"a@example.com", "b@bücher.example"}, strings.NewReader(msg), &SendOptions{Size: 120}))
	must(t, c.Send(ctx, "", []string{"a@example.com"}, strings.NewReader("x"), nil))
	must(t, c.Quit(ctx))
	if strings.Contains(log.String(), b64("\x00me@example.com\x00s3cret pw")) || strings.Contains(log.String(), "s3cret") {
		t.Errorf("secret in the log:\n%s", log.String())
	}
	if !strings.Contains(log.String(), "C: AUTH PLAIN ****") || !strings.Contains(log.String(), "S: 250 2.0.0 queued as 1") {
		t.Errorf("log:\n%s", log.String())
	}
	if err := c.Noop(ctx); !errors.Is(err, ErrClosed) {
		t.Errorf("Noop after Quit: %v", err)
	}
}

func TestImplicitTLSDefaultPort(t *testing.T) {
	addr := serve(t, func(s *sconn) {
		s.handshake()
		s.greet()
		s.expect("QUIT")
		s.send("221 bye")
	})
	// TLSDefault picks implicit TLS for port 465; the dialer sends the
	// connection to the fake server.
	var dialed string
	o := tlsOpts(t, TLSDefault)
	o.Dial = func(ctx context.Context, network, a string) (net.Conn, error) {
		dialed = a
		return new(net.Dialer).DialContext(ctx, network, addr)
	}
	ctx := ctxT(t)
	c, err := Dial(ctx, "smtp.test:465", o)
	must(t, err)
	if dialed != "smtp.test:465" {
		t.Errorf("dialed %q", dialed)
	}
	if _, ok := c.TLSConnectionState(); !ok {
		t.Error("not TLS")
	}
	must(t, c.Quit(ctx))
}

func TestDefaultPorts(t *testing.T) {
	for _, tc := range []struct {
		addr string
		mode TLSMode
		want string
	}{
		{"smtp.test", TLSDefault, "smtp.test:587"},
		{"smtp.test", ImplicitTLS, "smtp.test:465"},
		{"[::1]", NoTLS, "[::1]:587"},
		{"smtp.test:2525", NoTLS, "smtp.test:2525"},
	} {
		var dialed string
		_, err := Dial(ctxT(t), tc.addr, &Options{TLS: tc.mode, Dial: func(ctx context.Context, network, a string) (net.Conn, error) {
			dialed = a
			return nil, errors.New("no")
		}})
		if err == nil || dialed != tc.want {
			t.Errorf("%s: dialed %q, %v", tc.addr, dialed, err)
		}
	}
	for _, a := range []string{"", "a:b:c", "h:0", "h:99999", ":25"} {
		if _, err := Dial(ctxT(t), a, nil); !errors.Is(err, ErrInvalidArg) {
			t.Errorf("Dial(%q): %v", a, err)
		}
	}
	if _, err := Dial(ctxT(t), "h", &Options{LocalName: "a b"}); !errors.Is(err, ErrInvalidArg) {
		t.Errorf("bad LocalName: %v", err)
	}
	if _, err := Dial(ctxT(t), "h", &Options{TLS: 99}); !errors.Is(err, ErrInvalidArg) {
		t.Errorf("bad TLS mode: %v", err)
	}
}

func TestStartTLSRequired(t *testing.T) {
	addr := serve(t, func(s *sconn) {
		s.greet("PIPELINING")
		s.eof()
	})
	_, err := Dial(ctxT(t), addr, tlsOpts(t, TLSDefault))
	errIs(t, err, ErrTLSRequired)
}

func TestStartTLSInjection(t *testing.T) {
	addr := serve(t, func(s *sconn) {
		s.greet("STARTTLS")
		s.expect("STARTTLS")
		// A reply added by an attacker in the same packet.
		s.raw("220 go ahead\r\n250 injected\r\n")
		s.eof()
	})
	_, err := Dial(ctxT(t), addr, tlsOpts(t, StartTLS))
	errIs(t, err, ErrProtocol)
}

func TestBadCertificate(t *testing.T) {
	addr := serve(t, func(s *sconn) {
		s.greet("STARTTLS")
		s.expect("STARTTLS")
		s.send("220 go ahead")
		cfg, _ := testCert(t)
		tls.Server(s.c, cfg).Handshake() // fails on the client's side
	})
	_, err := Dial(ctxT(t), addr, &Options{}) // system roots: not trusted
	if err == nil || !strings.Contains(err.Error(), "TLS") {
		t.Fatalf("Dial with an untrusted certificate: %v", err)
	}
}

func TestHELOFallback(t *testing.T) {
	addr := serve(t, func(s *sconn) {
		s.send("220 old server")
		s.expect("EHLO localhost")
		s.send("502 what")
		s.expect("HELO localhost")
		s.send("250 hello")
		s.expect("MAIL FROM:<a@example.com>")
		s.send("250 ok")
		s.expect("RCPT TO:<b@example.com>")
		s.send("250 ok")
		s.expect("DATA")
		s.send("354 go")
		s.data()
		s.send("250 ok")
		s.expect("QUIT")
		s.send("221 bye")
	})
	ctx := ctxT(t)
	c, err := Dial(ctx, addr, &Options{TLS: NoTLS})
	must(t, err)
	if ok, _ := c.Extension("PIPELINING"); ok {
		t.Error("extensions after HELO")
	}
	must(t, c.Send(ctx, "a@example.com", []string{"b@example.com"}, strings.NewReader("hi\n"), nil))
	must(t, c.Quit(ctx))
}

func TestRecipientRefused(t *testing.T) {
	for _, pipelined := range []bool{false, true} {
		t.Run(map[bool]string{false: "serial", true: "pipelined"}[pipelined], func(t *testing.T) {
			ext := []string{"ENHANCEDSTATUSCODES"}
			if pipelined {
				ext = append(ext, "PIPELINING")
			}
			addr := serve(t, func(s *sconn) {
				s.greet(ext...)
				cmds := []string{"MAIL FROM:<a@example.com>", "RCPT TO:<x@example.com>", "RCPT TO:<y@example.com>", "RCPT TO:<z@example.com>"}
				if pipelined {
					for _, c := range cmds {
						s.expect(c)
					}
					s.send("250 2.1.0 ok", "550-5.1.1 no such user", "550 5.1.1 really", "250 2.1.5 ok", "451 4.3.0 try later")
				} else {
					s.expect(cmds[0])
					s.send("250 2.1.0 ok")
					s.expect(cmds[1])
					s.send("550-5.1.1 no such user", "550 5.1.1 really")
					s.expect(cmds[2])
					s.send("250 2.1.5 ok")
					s.expect(cmds[3])
					s.send("451 4.3.0 try later")
				}
				s.expect("RSET")
				s.send("250 ok")
				s.expect("NOOP")
				s.send("250 ok")
				s.expect("QUIT")
				s.send("221 bye")
			})
			ctx := ctxT(t)
			c, err := Dial(ctx, addr, &Options{TLS: NoTLS})
			must(t, err)
			err = c.Send(ctx, "a@example.com", []string{"x@example.com", "y@example.com", "z@example.com"}, strings.NewReader("never sent"), nil)
			var re *RecipientError
			if !errors.As(err, &re) || len(re.Recipients) != 2 || re.Recipients[0] != "x@example.com" || re.Recipients[1] != "z@example.com" {
				t.Fatalf("Send: %v", err)
			}
			if r := re.Replies[0]; r.Code != 550 || r.Enhanced != "5.1.1" || r.Text != "no such user\nreally" || r.Command != "RCPT" || r.Temporary() {
				t.Errorf("reply 0 = %+v", r)
			}
			if r := re.Replies[1]; !r.Temporary() || r.Enhanced != "4.3.0" {
				t.Errorf("reply 1 = %+v", r)
			}
			var one *ReplyError
			if !errors.As(err, &one) || one.Code != 550 {
				t.Errorf("errors.As ReplyError: %v", one)
			}
			if !strings.Contains(err.Error(), "x@example.com") || !strings.Contains(err.Error(), "550 5.1.1 no such user") {
				t.Errorf("Error() = %q", err.Error())
			}
			must(t, c.Noop(ctx))
			must(t, c.Quit(ctx))
		})
	}
}

func TestMailRefused(t *testing.T) {
	addr := serve(t, func(s *sconn) {
		s.greet()
		s.expect("MAIL FROM:<a@example.com>")
		s.send("553 not yours")
		s.expect("RSET")
		s.send("250 ok")
		s.expect("MAIL FROM:<a@example.com>")
		s.send("250 ok")
		s.expect("RCPT TO:<b@example.com>")
		s.send("250 ok")
		s.expect("DATA")
		s.send("554 no thanks")
		s.expect("RSET")
		s.send("250 ok")
		s.expect("MAIL FROM:<a@example.com>")
		s.send("250 ok")
		s.expect("RCPT TO:<b@example.com>")
		s.send("250 ok")
		s.expect("DATA")
		s.send("354 go")
		s.data()
		s.send("550 5.7.1 spam")
		s.eof()
	})
	ctx := ctxT(t)
	c, err := Dial(ctx, addr, &Options{TLS: NoTLS})
	must(t, err)
	defer c.Close()
	var re *ReplyError
	err = c.Send(ctx, "a@example.com", []string{"b@example.com"}, strings.NewReader("x"), nil)
	if !errors.As(err, &re) || re.Command != "MAIL" || re.Code != 553 {
		t.Fatalf("MAIL refused: %v", err)
	}
	err = c.Send(ctx, "a@example.com", []string{"b@example.com"}, strings.NewReader("x"), nil)
	if !errors.As(err, &re) || re.Command != "DATA" || re.Code != 554 {
		t.Fatalf("DATA refused: %v", err)
	}
	err = c.Send(ctx, "a@example.com", []string{"b@example.com"}, strings.NewReader("x"), nil)
	if !errors.As(err, &re) || re.Command != "DATA" || re.Code != 550 || re.Enhanced != "" || re.Text != "5.7.1 spam" {
		t.Fatalf("message refused: %v (%+v)", err, re)
	}
}

func TestMalformedReplies(t *testing.T) {
	for _, tc := range []struct {
		name  string
		reply string
		max   int
		want  error
	}{
		{"not a code", "hello\r\n", 0, ErrProtocol},
		{"1xx", "199 x\r\n", 0, ErrProtocol},
		{"6xx", "600 x\r\n", 0, ErrProtocol},
		{"second digit", "260 x\r\n", 0, ErrProtocol},
		{"no separator", "250x\r\n", 0, ErrProtocol},
		{"code changes", "250-a\r\n251 b\r\n", 0, ErrProtocol},
		{"long line", "250 " + strings.Repeat("x", 200) + "\r\n", 100, ErrTooLarge},
		{"many lines", strings.Repeat("250-\r\n", 100) + "250 \r\n", 1000, ErrTooLarge},
		{"closed", "250-a\r\n", 0, io.ErrUnexpectedEOF},
		{"control separator", "250-a\r\n250\x1bX\r\n250 more\r\n", 0, ErrProtocol},
		{"NUL separator", "250\x00x\r\n", 0, ErrProtocol},
	} {
		t.Run(tc.name, func(t *testing.T) {
			addr := serve(t, func(s *sconn) {
				s.greet()
				s.expect("NOOP")
				s.raw(tc.reply)
			})
			ctx := ctxT(t)
			c, err := Dial(ctx, addr, &Options{TLS: NoTLS, MaxReplySize: tc.max})
			must(t, err)
			defer c.Close()
			errIs(t, c.Noop(ctx), tc.want)
			// The Client is unusable now.
			errIs(t, c.Noop(ctx), tc.want)
		})
	}
}

func TestGreetingRefused(t *testing.T) {
	addr := serve(t, func(s *sconn) {
		s.send("554 5.3.2 go away")
		s.eof()
	})
	_, err := Dial(ctxT(t), addr, &Options{TLS: NoTLS})
	var re *ReplyError
	if !errors.As(err, &re) || re.Command != "" || re.Code != 554 || !strings.Contains(err.Error(), "greeting: 554") {
		t.Fatalf("Dial: %v", err)
	}
}

// tokenSource is a fixed oauth2.TokenSource.
type tokenSource string

func (s tokenSource) Token(context.Context) (*oauth2.Token, error) {
	return &oauth2.Token{AccessToken: string(s)}, nil
}

func TestAuthMechanisms(t *testing.T) {
	ctx := ctxT(t)
	t.Run("LOGIN", func(t *testing.T) {
		addr := serve(t, func(s *sconn) {
			s.greet("AUTH LOGIN")
			s.expect("AUTH LOGIN")
			s.send("334 " + b64("Username:"))
			s.expect(b64("me"))
			s.send("334 " + b64("Password:"))
			s.expect(b64("pw"))
			s.send("235 ok")
			s.eof()
		})
		var log logger
		c, err := Dial(ctx, addr, &Options{TLS: NoTLS, Credentials: &sasl.Credentials{Username: "me", Password: "pw"}, OnCommand: log.hook("")})
		must(t, err)
		c.Close()
		if log.String() != "EHLO localhost\nAUTH LOGIN\n****\n****" {
			t.Errorf("log %q", log.String())
		}
	})
	t.Run("CRAM-MD5", func(t *testing.T) {
		addr := serve(t, func(s *sconn) {
			s.greet("AUTH CRAM-MD5")
			s.expect("AUTH CRAM-MD5")
			s.send("334 " + b64("<1.2@smtp.test>"))
			m := hmac.New(md5.New, []byte("pw"))
			m.Write([]byte("<1.2@smtp.test>"))
			s.expect(b64("me " + hex.EncodeToString(m.Sum(nil))))
			s.send("235 ok")
			s.eof()
		})
		c, err := Dial(ctx, addr, &Options{TLS: NoTLS, Credentials: &sasl.Credentials{Username: "me", Password: "pw"}})
		must(t, err)
		c.Close()
	})
	t.Run("XOAUTH2 failure", func(t *testing.T) {
		addr := serve(t, func(s *sconn) {
			s.greet("ENHANCEDSTATUSCODES", "AUTH PLAIN XOAUTH2")
			s.expect("AUTH XOAUTH2 " + b64("user=me@example.com\x01auth=Bearer tok-1\x01\x01"))
			s.send("334 " + b64(`{"status":"401","schemes":"bearer"}`))
			s.expect("")
			s.send("535-5.7.8 Username and Password not accepted.", "535 5.7.8 Learn more")
			s.eof()
		})
		_, err := Dial(ctx, addr, &Options{TLS: NoTLS, TokenSource: tokenSource("tok-1"),
			Credentials: &sasl.Credentials{Username: "me@example.com"}})
		var re *ReplyError
		if !errors.As(err, &re) || re.Command != "AUTH" || re.Code != 535 || re.Enhanced != "5.7.8" ||
			!strings.Contains(re.Text, `"status":"401"`) || strings.Contains(err.Error(), "tok-1") {
			t.Fatalf("Dial: %v", err)
		}
	})
	t.Run("refused", func(t *testing.T) {
		addr := serve(t, func(s *sconn) {
			s.greet("AUTH PLAIN")
			s.expect("AUTH PLAIN *")
			s.send("535 5.7.8 bad credentials")
			s.eof()
		})
		_, err := Dial(ctx, addr, &Options{TLS: NoTLS, Credentials: &sasl.Credentials{Username: "me", Password: "hunter2"}})
		var re *ReplyError
		if !errors.As(err, &re) || re.Code != 535 || strings.Contains(err.Error(), "hunter2") {
			t.Fatalf("Dial: %v", err)
		}
	})
	t.Run("unexpected challenge", func(t *testing.T) {
		addr := serve(t, func(s *sconn) {
			s.greet("AUTH PLAIN")
			s.expect("AUTH PLAIN *")
			s.send("334 " + b64("more?"))
			s.expect("*")
			s.send("501 cancelled")
			s.eof()
		})
		_, err := Dial(ctx, addr, &Options{TLS: NoTLS, Credentials: &sasl.Credentials{Username: "me", Password: "pw"}})
		errIs(t, err, sasl.ErrUnexpectedChallenge)
	})
	for _, tc := range []struct {
		name string
		ext  []string
		o    Options
		want error
	}{
		{"no AUTH", nil, Options{Credentials: &sasl.Credentials{Username: "u", Password: "p"}}, ErrAuthUnavailable},
		{"no common mechanism", []string{"AUTH GSSAPI"}, Options{Credentials: &sasl.Credentials{Username: "u", Password: "p"}}, ErrAuthUnavailable},
		{"forced not offered", []string{"AUTH PLAIN"}, Options{Mechanism: "LOGIN", Credentials: &sasl.Credentials{Username: "u", Password: "p"}}, ErrAuthUnavailable},
		{"insecure with dialer", []string{"AUTH PLAIN"}, Options{Credentials: &sasl.Credentials{Username: "u", Password: "p"},
			Dial: new(net.Dialer).DialContext}, ErrInsecureAuth},
	} {
		t.Run(tc.name, func(t *testing.T) {
			addr := serve(t, func(s *sconn) {
				s.greet(tc.ext...)
				s.eof()
			})
			o := tc.o
			o.TLS = NoTLS
			_, err := Dial(ctx, addr, &o)
			errIs(t, err, tc.want)
		})
	}
}

func TestOAuthBearerHostPort(t *testing.T) {
	addr := serve(t, func(s *sconn) {
		s.greet("AUTH OAUTHBEARER")
		l := s.expect("AUTH OAUTHBEARER *")
		ir, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(l, "AUTH OAUTHBEARER "))
		_, p, _ := net.SplitHostPort(s.c.LocalAddr().String())
		want := "n,a=me,\x01host=127.0.0.1\x01port=" + p + "\x01auth=Bearer t\x01\x01"
		if err != nil || string(ir) != want {
			s.fail("initial response %q, want %q", ir, want)
		}
		s.send("235 ok")
		s.eof()
	})
	c, err := Dial(ctxT(t), addr, &Options{TLS: NoTLS, Credentials: &sasl.Credentials{Username: "me", Token: "t"}})
	must(t, err)
	c.Close()
}

func TestLineTooLong(t *testing.T) {
	addr := serve(t, func(s *sconn) {
		s.greet()
		s.expect("MAIL FROM:<a@example.com>")
		s.send("250 ok")
		s.expect("RCPT TO:<b@example.com>")
		s.send("250 ok")
		s.expect("DATA")
		s.send("354 go")
		// The client closes without ending the data.
		if rest := s.eof(); strings.Contains(rest, "\r\n.\r\n") {
			s.fail("data ended: %q", rest)
		}
	})
	ctx := ctxT(t)
	c, err := Dial(ctx, addr, &Options{TLS: NoTLS})
	must(t, err)
	defer c.Close()
	body := "ok\r\n" + strings.Repeat("x", 999) + "\r\n"
	errIs(t, c.Send(ctx, "a@example.com", []string{"b@example.com"}, strings.NewReader(body), nil), ErrLineTooLong)
	errIs(t, c.Noop(ctx), ErrLineTooLong)
}

func TestReadErrorMidData(t *testing.T) {
	boom := errors.New("boom")
	addr := serve(t, func(s *sconn) {
		s.greet("PIPELINING")
		s.expect("MAIL FROM:<a@example.com>")
		s.expect("RCPT TO:<b@example.com>")
		s.send("250 ok", "250 ok")
		s.expect("DATA")
		s.send("354 go")
		if rest := s.eof(); strings.Contains(rest, "\r\n.\r\n") {
			s.fail("data ended: %q", rest)
		}
	})
	ctx := ctxT(t)
	c, err := Dial(ctx, addr, &Options{TLS: NoTLS})
	must(t, err)
	defer c.Close()
	r := io.MultiReader(strings.NewReader("partial\r\n"), errReader{boom})
	errIs(t, c.Send(ctx, "a@example.com", []string{"b@example.com"}, r, nil), boom)
}

type errReader struct{ err error }

func (e errReader) Read([]byte) (int, error) { return 0, e.err }

// blockReader blocks until its channel closes.
type blockReader chan struct{}

func (b blockReader) Read([]byte) (int, error) { <-b; return 0, io.EOF }

func TestCancelMidData(t *testing.T) {
	addr := serve(t, func(s *sconn) {
		s.greet()
		s.expect("MAIL FROM:<a@example.com>")
		s.send("250 ok")
		s.expect("RCPT TO:<b@example.com>")
		s.send("250 ok")
		s.expect("DATA")
		s.send("354 go")
		// Big enough to fill the socket buffers, so the client blocks
		// writing; the server reads nothing until the client gives up.
		time.Sleep(300 * time.Millisecond)
		if rest := s.eof(); strings.Contains(rest, "\r\n.\r\n") {
			s.fail("data ended")
		}
	})
	ctx := ctxT(t)
	c, err := Dial(ctx, addr, &Options{TLS: NoTLS})
	must(t, err)
	defer c.Close()
	big := strings.Repeat(strings.Repeat("y", 900)+"\r\n", 20000)
	sctx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	err = c.Send(sctx, "a@example.com", []string{"b@example.com"}, strings.NewReader(big), nil)
	errIs(t, err, context.DeadlineExceeded)
	errIs(t, c.Noop(ctx), context.DeadlineExceeded)
}

func TestCloseDuringCall(t *testing.T) {
	release := make(chan struct{})
	addr := serve(t, func(s *sconn) {
		s.greet()
		s.expect("NOOP")
		<-release
	})
	ctx := ctxT(t)
	c, err := Dial(ctx, addr, &Options{TLS: NoTLS})
	must(t, err)
	done := make(chan error)
	go func() { done <- c.Noop(ctx) }()
	time.Sleep(50 * time.Millisecond)
	must(t, c.Close())
	errIs(t, <-done, ErrClosed)
	close(release)
	errIs(t, c.Noop(ctx), ErrClosed)
	must(t, c.Close())
}

func TestInvalidArgs(t *testing.T) {
	addr := serve(t, func(s *sconn) {
		s.greet("SIZE 100", "PIPELINING")
		// Nothing reaches the server but these.
		s.expect("MAIL FROM:<a@example.com> SIZE=100")
		s.expect("RCPT TO:<b@example.com>")
		s.send("250 ok", "250 ok")
		s.expect("DATA")
		s.send("354 go")
		s.data()
		s.send("250 ok")
		s.expect("NOOP")
		s.send("250 ok")
		s.eof()
	})
	ctx := ctxT(t)
	c, err := Dial(ctx, addr, &Options{TLS: NoTLS})
	must(t, err)
	defer c.Close()
	send := func(from string, to []string, o *SendOptions) error {
		return c.Send(ctx, from, to, strings.NewReader("x"), o)
	}
	for _, tc := range []struct {
		from string
		to   []string
		o    *SendOptions
		want error
	}{
		{"a@example.com", nil, nil, ErrInvalidArg},
		{"a@example.com\r\nRSET", []string{"b@example.com"}, nil, ErrInvalidArg},
		{"a@example.com", []string{"b@example.com>\r\nDATA"}, nil, ErrInvalidArg},
		{"a@example.com> SIZE=1", []string{"b@example.com"}, nil, ErrInvalidArg},
		{"a@example.com", []string{"b@example.com NOTIFY=NEVER"}, nil, ErrInvalidArg},
		{"a@example.com", []string{""}, nil, ErrInvalidArg},
		{"a@example.com", []string{"b\x00@example.com"}, nil, ErrInvalidArg},
		{"josé@example.com", []string{"b@example.com"}, nil, ErrInvalidArg},
		{"a@example.com", []string{"b@x\u200d.example"}, nil, ErrInvalidArg},
		{"a@example.com", []string{"b@example.com"}, &SendOptions{Size: -1}, ErrInvalidArg},
		{"a@example.com", []string{"vic\u0085tim@example.com"}, &SendOptions{UTF8: true}, ErrInvalidArg},
		{"a@example.com", []string{"b@evil\u202eexample.com"}, &SendOptions{UTF8: true}, ErrInvalidArg},
		{"a\u00a0b@example.com", []string{"b@example.com"}, &SendOptions{UTF8: true}, ErrInvalidArg},
		{"a@example.com", []string{"b@x\u200d.example"}, &SendOptions{UTF8: true}, ErrInvalidArg},
		{"a@example.com", []string{"b@example.com"}, &SendOptions{UTF8: true}, ErrUTF8Unsupported},
		{"a@example.com", []string{"b@example.com"}, &SendOptions{UTF8: true}, errors.ErrUnsupported},
		{"a@example.com", []string{"b@example.com"}, &SendOptions{Body8BitMIME: true}, errors.ErrUnsupported},
		{"a@example.com", []string{"b@example.com"}, &SendOptions{Size: 101}, ErrTooLarge},
	} {
		if err := send(tc.from, tc.to, tc.o); !errors.Is(err, tc.want) {
			t.Errorf("Send(%q, %q, %+v) = %v, want %v", tc.from, tc.to, tc.o, err, tc.want)
		}
	}
	must(t, send("a@example.com", []string{"b@example.com"}, &SendOptions{Size: 100}))
	must(t, c.Noop(ctx))
}

func TestUTF8(t *testing.T) {
	addr := serve(t, func(s *sconn) {
		s.greet("SMTPUTF8", "8BITMIME")
		s.expect("MAIL FROM:<josé@exämple.com> BODY=8BITMIME SMTPUTF8")
		s.send("250 ok")
		s.expect("RCPT TO:<b@bücher.example>")
		s.send("250 ok")
		s.expect("DATA")
		s.send("354 go")
		if d := s.data(); d != "Grüße\r\n" {
			s.fail("data %q", d)
		}
		s.send("250 ok")
		s.eof()
	})
	ctx := ctxT(t)
	c, err := Dial(ctx, addr, &Options{TLS: NoTLS})
	must(t, err)
	defer c.Close()
	must(t, c.Send(ctx, "josé@exämple.com", []string{"b@bücher.example"}, strings.NewReader("Grüße\n"), &SendOptions{UTF8: true, Body8BitMIME: true}))
}

func TestDotWriter(t *testing.T) {
	for _, tc := range []struct{ in, out string }{
		{"", ".\r\n"},
		{"a", "a\r\n.\r\n"},
		{"a\n", "a\r\n.\r\n"},
		{".", "..\r\n.\r\n"},
		{"\n.\n", "\r\n..\r\n.\r\n"},
		{"a\r\n.\r\nb", "a\r\n..\r\nb\r\n.\r\n"},
		{"a\n.\rb", "a\r\n..\r\nb\r\n.\r\n"},
		{"a\r\r\n", "a\r\n\r\n.\r\n"},
		{"a\n\rb", "a\r\n\r\nb\r\n.\r\n"},
		{"x.y\n..z", "x.y\r\n...z\r\n.\r\n"},
	} {
		// Byte by byte too, so state carries across writes.
		for _, split := range []bool{false, true} {
			var b bytes.Buffer
			bw := bufio.NewWriter(&b)
			d := &dotWriter{w: bw, bol: true}
			if split {
				for i := range len(tc.in) {
					d.Write([]byte{tc.in[i]})
				}
			} else {
				d.Write([]byte(tc.in))
			}
			must(t, d.Close())
			if b.String() != tc.out {
				t.Errorf("%q (split %v): got %q, want %q", tc.in, split, b.String(), tc.out)
			}
		}
	}
	var b bytes.Buffer
	d := &dotWriter{w: bufio.NewWriter(&b), bol: true}
	if _, err := d.Write([]byte("." + strings.Repeat("x", 997) + "\n")); err != nil {
		t.Errorf("998-byte line: %v", err)
	}
	if _, err := d.Write([]byte(strings.Repeat("x", 999))); !errors.Is(err, ErrLineTooLong) {
		t.Errorf("999-byte line: %v", err)
	}
}

func TestReplyErrorString(t *testing.T) {
	e := &ReplyError{Command: "RCPT", Code: 450, Enhanced: "4.2.0", Text: "busy"}
	if e.Error() != "mailsubmit: RCPT: 450 4.2.0 busy" || !e.Temporary() {
		t.Errorf("%q", e.Error())
	}
}

func TestRefusalThenClose(t *testing.T) {
	addr := serve(t, func(s *sconn) {
		s.greet("PIPELINING")
		s.expect("MAIL FROM:<a@example.com>")
		s.expect("RCPT TO:<b@example.com>")
		s.send("250 ok", "550 5.1.1 no such user")
		s.c.Close() // before RSET
	})
	ctx := ctxT(t)
	c, err := Dial(ctx, addr, &Options{TLS: NoTLS})
	must(t, err)
	defer c.Close()
	err = c.Send(ctx, "a@example.com", []string{"b@example.com"}, strings.NewReader("x"), nil)
	var re *RecipientError
	if !errors.As(err, &re) || re.Replies[0].Code != 550 {
		t.Fatalf("Send: %v", err)
	}
	if err := c.Noop(ctx); err == nil {
		t.Error("Client usable after the connection broke")
	}
}

func TestReaderErrorWrapsReplyError(t *testing.T) {
	addr := serve(t, func(s *sconn) {
		s.greet("PIPELINING")
		s.expect("MAIL FROM:<a@example.com>")
		s.expect("RCPT TO:<b@example.com>")
		s.send("250 ok", "250 ok")
		s.expect("DATA")
		s.send("354 go")
		if rest := s.eof(); strings.Contains(rest, "\r\n.\r\n") {
			s.fail("data ended: %q", rest)
		}
	})
	ctx := ctxT(t)
	c, err := Dial(ctx, addr, &Options{TLS: NoTLS})
	must(t, err)
	defer c.Close()
	upstream := &ReplyError{Command: "RCPT", Code: 550}
	r := io.MultiReader(strings.NewReader("partial\r\n"), errReader{upstream})
	errIs(t, c.Send(ctx, "a@example.com", []string{"b@example.com"}, r, nil), upstream)
	if err := c.Noop(ctx); err == nil {
		t.Error("Client usable after an aborted DATA")
	}
}

func TestCancelDuringRSET(t *testing.T) {
	release := make(chan struct{})
	addr := serve(t, func(s *sconn) {
		s.greet("PIPELINING")
		s.expect("MAIL FROM:<a@example.com>")
		s.expect("RCPT TO:<b@example.com>")
		s.send("250 ok", "550 no")
		s.expect("RSET")
		<-release // no answer
	})
	ctx := ctxT(t)
	c, err := Dial(ctx, addr, &Options{TLS: NoTLS})
	must(t, err)
	defer c.Close()
	sctx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	err = c.Send(sctx, "a@example.com", []string{"b@example.com"}, strings.NewReader("x"), nil)
	close(release)
	var re *RecipientError
	if !errors.As(err, &re) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Send: %v", err)
	}
	errIs(t, c.Noop(ctx), context.DeadlineExceeded)
}

func TestReplyControlCharacters(t *testing.T) {
	addr := serve(t, func(s *sconn) {
		s.raw("554 \x1b]0;pwned\x07\x1b[2J bye\u0085\r\n")
		s.eof()
	})
	var log logger
	_, err := Dial(ctxT(t), addr, &Options{TLS: NoTLS, OnReply: log.hook("")})
	var re *ReplyError
	if !errors.As(err, &re) || strings.ContainsAny(err.Error(), "\x1b\x07\u0085") || strings.ContainsAny(log.String(), "\x1b\x07") {
		t.Fatalf("Dial: %q, log %q", err, log.String())
	}
}

func TestUTF8DomainCanonical(t *testing.T) {
	for in, want := range map[string]string{
		"b@evil\uff0eexample.com": "b@evil.example.com",
		"b@BÜCHER.example":        "b@bücher.example",
	} {
		got, err := envelopeAddr(in, true, false)
		if err != nil || got != want {
			t.Errorf("envelopeAddr(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}

func TestNoTLSPrefersCRAMMD5(t *testing.T) {
	addr := serve(t, func(s *sconn) {
		s.greet("AUTH PLAIN LOGIN CRAM-MD5")
		s.expect("AUTH CRAM-MD5")
		s.send("334 " + b64("<1@x>"))
		s.line()
		s.send("235 ok")
		s.eof()
	})
	c, err := Dial(ctxT(t), addr, &Options{TLS: NoTLS, Credentials: &sasl.Credentials{Username: "u", Password: "p"}})
	must(t, err)
	c.Close()
}

// TestLongInitialResponse: an initial response that would make the AUTH
// line over 512 bytes is sent as the answer to the server's empty
// challenge (RFC 4954 section 4). Dovecot 2.3.21's submission server
// answers "500 5.5.2 Line too long" to a Keycloak access token on the
// AUTH line; the replies here are the ones it sent.
func TestLongInitialResponse(t *testing.T) {
	ctx := ctxT(t)
	ehlo := []string{"8BITMIME", "AUTH PLAIN LOGIN CRAM-MD5 DIGEST-MD5 SCRAM-SHA-1 SCRAM-SHA-256 XOAUTH2 OAUTHBEARER",
		"BURL imap", "CHUNKING", "ENHANCEDSTATUSCODES", "SIZE", "PIPELINING"}
	token := strings.Repeat("t", 1400)
	ir := b64("user=me@example.com\x01auth=Bearer " + token + "\x01\x01")
	opts := func(l *logger) *Options {
		return &Options{TLS: NoTLS, TokenSource: tokenSource(token), Mechanism: "XOAUTH2",
			Credentials: &sasl.Credentials{Username: "me@example.com"}, OnCommand: l.hook("")}
	}
	t.Run("accepted", func(t *testing.T) {
		var l logger
		addr := serve(t, func(s *sconn) {
			s.greet(ehlo...)
			s.expect("AUTH XOAUTH2")
			s.send("334 ")
			s.expect(ir)
			s.send("235 2.7.0 Logged in.")
			s.eof()
		})
		c, err := Dial(ctx, addr, opts(&l))
		must(t, err)
		c.Close()
		if strings.Contains(l.String(), ir[:40]) {
			t.Fatalf("the response is in the log:\n%s", l.String())
		}
	})
	t.Run("refused", func(t *testing.T) {
		var l logger
		addr := serve(t, func(s *sconn) {
			s.greet(ehlo...)
			s.expect("AUTH XOAUTH2")
			s.send("334 ")
			s.expect(ir)
			s.send("334 " + b64(`{"status":"401","schemes":"bearer","scope":"mail"}`))
			s.expect("")
			s.send("535 5.7.8 Authentication failed.")
			s.eof()
		})
		_, err := Dial(ctx, addr, opts(&l))
		var re *ReplyError
		if !errors.As(err, &re) || re.Code != 535 || !strings.Contains(re.Text, `"status":"401"`) {
			t.Fatalf("Dial: %v", err)
		}
	})
	// The longest line with the response is 512 bytes, CRLF included.
	for _, tc := range []struct {
		pass   int
		inline bool
	}{{368, true}, {369, false}} {
		resp := b64("\x00me\x00" + strings.Repeat("p", tc.pass))
		addr := serve(t, func(s *sconn) {
			s.greet("AUTH PLAIN")
			if tc.inline {
				s.expect("AUTH PLAIN " + resp)
			} else {
				s.expect("AUTH PLAIN")
				s.send("334 ")
				s.expect(resp)
			}
			s.send("235 2.7.0 Authentication successful")
			s.eof()
		})
		c, err := Dial(ctx, addr, &Options{TLS: NoTLS, Credentials: &sasl.Credentials{Username: "me", Password: strings.Repeat("p", tc.pass)}})
		must(t, err)
		c.Close()
	}
}
