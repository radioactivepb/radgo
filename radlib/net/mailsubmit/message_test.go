package mailsubmit

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/mail"
	"net/textproto"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/auth/sasl"
	"git.radon.win/radon/radgo/radlib/net/mailmsg"
)

func testMessage() *mailmsg.Message {
	big := bytes.Repeat([]byte("0123456789"), 20000) // more than the pipe buffers
	return &mailmsg.Message{
		From:      &mail.Address{Name: "Zoë Tester", Address: "zoe@exämple.com"},
		To:        []*mail.Address{{Address: "a@example.com"}},
		Cc:        []*mail.Address{{Address: "b@example.com"}},
		Bcc:       []*mail.Address{{Name: "Hidden", Address: "hidden@example.com"}},
		Subject:   "Grüße 👋 你好 #18",
		Date:      time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC),
		MessageID: "fixed@example.com",
		Text:      "café ✓\n.\n",
		Attachments: []*mailmsg.Part{
			{Filename: "Résumé 2026.txt", Data: []byte("café ✓")},
			{Filename: "big.bin", Data: big},
		},
	}
}

// unstuff reads data as a server does.
func unstuff(data string) string {
	var b strings.Builder
	for _, l := range strings.SplitAfter(data, "\r\n") {
		b.WriteString(strings.TrimPrefix(l, "."))
	}
	return b.String()
}

func TestSendMessage(t *testing.T) {
	m := testMessage()
	var got string
	addr := serve(t, func(s *sconn) {
		s.greet("PIPELINING", "STARTTLS", "AUTH PLAIN")
		s.startTLS()
		s.ehlo("PIPELINING", "AUTH PLAIN")
		s.expect("AUTH PLAIN *")
		s.send("235 ok")
		s.expect("MAIL FROM:<zoe@xn--exmple-cua.com>")
		s.expect("RCPT TO:<a@example.com>")
		s.expect("RCPT TO:<b@example.com>")
		s.expect("RCPT TO:<hidden@example.com>")
		s.send("250 ok", "250 ok", "250 ok", "250 ok")
		s.expect("DATA")
		s.send("354 go")
		got = s.data()
		s.send("250 ok")
		s.expect("QUIT")
		s.send("221 bye")
	})
	o := tlsOpts(t, StartTLS)
	o.Credentials = &sasl.Credentials{Username: "u", Password: "p"}
	must(t, SendMail(ctxT(t), addr, o, m))

	// Boundaries are random, so compare the structure through mailmsg
	// rather than bytes: same header and same decoded parts.
	var want bytes.Buffer
	if _, err := m.WriteTo(&want); err != nil {
		t.Fatal(err)
	}
	sent := unstuff(got)
	if len(sent) != want.Len() {
		t.Errorf("sent %d bytes, WriteTo writes %d", len(sent), want.Len())
	}
	gh, _, _ := strings.Cut(sent, "\r\n\r\n")
	wh, _, _ := strings.Cut(want.String(), "\r\n\r\n")
	// Only the top-level boundary differs.
	cut := func(h string) string { return h[:strings.Index(h, "boundary=")] }
	if cut(gh) != cut(wh) {
		t.Errorf("header\n%s\nwant\n%s", gh, wh)
	}
	if strings.Contains(sent, "hidden@") || strings.Contains(sent, "Hidden") {
		t.Error("Bcc in the data")
	}
	msg, err := mail.ReadMessage(strings.NewReader(sent))
	if err != nil {
		t.Fatal(err)
	}
	if msg.Header.Get("Bcc") != "" {
		t.Error("Bcc field")
	}
	if _, err := io.ReadAll(msg.Body); err != nil {
		t.Fatal(err)
	}
}

func TestSendMessageRefusedBeforeMAIL(t *testing.T) {
	addr := serve(t, func(s *sconn) {
		s.greet()
		// Nothing for the bad messages; the good one still goes.
		s.expect("NOOP")
		s.send("250 ok")
		s.eof()
	})
	ctx := ctxT(t)
	c, err := Dial(ctx, addr, &Options{TLS: NoTLS})
	must(t, err)
	defer c.Close()
	m := testMessage()
	m.Subject = "bad\r\nBcc: x@evil.example"
	errIs(t, c.SendMessage(ctx, m), mailmsg.ErrInvalidHeader)
	m = testMessage()
	m.Header = textproto.MIMEHeader{"Content-Type": {"text/html"}}
	errIs(t, c.SendMessage(ctx, m), mailmsg.ErrInvalidHeader)
	m = testMessage()
	m.To = append(m.To, &mail.Address{Address: "a@b.example,c@d.example"})
	errIs(t, c.SendMessage(ctx, m), mailmsg.ErrInvalidAddress)
	// SMTPUTF8 needed, not offered.
	m = testMessage()
	m.To[0].Address = "josé@example.com"
	errIs(t, c.SendMessage(ctx, m), ErrUTF8Unsupported)
	must(t, c.Noop(ctx))
}

func TestSendMessageUTF8(t *testing.T) {
	addr := serve(t, func(s *sconn) {
		s.greet("SMTPUTF8")
		s.expect("MAIL FROM:<zoe@xn--exmple-cua.com> SMTPUTF8")
		s.send("250 ok")
		s.expect("RCPT TO:<josé@example.com>")
		s.send("250 ok")
		s.expect("RCPT TO:<b@example.com>")
		s.send("250 ok")
		s.expect("RCPT TO:<hidden@example.com>")
		s.send("250 ok")
		s.expect("DATA")
		s.send("354 go")
		if d := s.data(); !strings.Contains(d, "To: <josé@example.com>") {
			s.fail("data without the UTF-8 address")
		}
		s.send("250 ok")
		s.eof()
	})
	ctx := ctxT(t)
	c, err := Dial(ctx, addr, &Options{TLS: NoTLS})
	must(t, err)
	defer c.Close()
	m := testMessage()
	m.To[0].Address = "josé@example.com"
	must(t, c.SendMessage(ctx, m))
}

func TestSendMessagePartError(t *testing.T) {
	boom := errors.New("disk gone")
	addr := serve(t, func(s *sconn) {
		s.greet("PIPELINING")
		s.expect("MAIL FROM:*")
		s.expect("RCPT TO:*")
		s.expect("RCPT TO:*")
		s.expect("RCPT TO:*")
		s.send("250 ok", "250 ok", "250 ok", "250 ok")
		s.expect("DATA")
		s.send("354 go")
		if rest := s.eof(); strings.Contains(rest, "\r\n.\r\n") {
			s.fail("data ended")
		}
	})
	ctx := ctxT(t)
	c, err := Dial(ctx, addr, &Options{TLS: NoTLS})
	must(t, err)
	defer c.Close()
	m := testMessage()
	m.Attachments = append(m.Attachments, &mailmsg.Part{Filename: "x", Open: func() (io.ReadCloser, error) { return nil, boom }})
	errIs(t, c.SendMessage(ctx, m), boom)
	if c.Noop(ctx) == nil {
		t.Error("Client usable after an aborted DATA")
	}
}

func TestSendMailDialError(t *testing.T) {
	if err := SendMail(ctxT(t), "", nil, testMessage()); !errors.Is(err, ErrInvalidArg) {
		t.Errorf("SendMail: %v", err)
	}
}

// stuckReader blocks until its channel closes.
type stuckReader chan struct{}

func (s stuckReader) Read([]byte) (int, error) { <-s; return 0, io.EOF }
func (s stuckReader) Close() error             { return nil }

func TestSendMessageStuckPart(t *testing.T) {
	stuck := make(stuckReader)
	defer close(stuck)
	addr := serve(t, func(s *sconn) {
		s.greet()
		s.eof()
	})
	ctx := ctxT(t)
	c, err := Dial(ctx, addr, &Options{TLS: NoTLS})
	must(t, err)
	defer c.Close()
	m := &mailmsg.Message{
		From:        &mail.Address{Address: "a@example.com"},
		To:          []*mail.Address{{Address: "b@example.com"}},
		Attachments: []*mailmsg.Part{{Filename: "x", Open: func() (io.ReadCloser, error) { return stuck, nil }}},
	}
	sctx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	errIs(t, c.SendMessage(sctx, m), context.DeadlineExceeded)
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("SendMessage took %v", d)
	}
}
