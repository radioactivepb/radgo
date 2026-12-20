package mailsubmit

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/mail"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/auth/sasl"
	"git.radon.win/radon/radgo/radlib/net/mailmsg"
)

// received is one message as aiosmtpd's handler saw it.
type received struct {
	MailFrom    string   `json:"mail_from"`
	RcptTos     []string `json:"rcpt_tos"`
	MailOptions []string `json:"mail_options"`
	Data        string   `json:"data"`
	TLS         bool     `json:"tls"`
	Login       string   `json:"login"`
}

// aiosmtpd starts internal/interop/smtpd.py and returns its STARTTLS and
// implicit TLS addresses and the messages it receives. The test runs
// only with RADLIB_SMTP_AIOSMTPD=1 (CI's Linux runner sets it after
// installing aiosmtpd); RADLIB_PYTHON names the interpreter (default
// python3).
func aiosmtpd(t *testing.T, user, pass string) (starttls, implicit string, got <-chan received) {
	t.Helper()
	if os.Getenv("RADLIB_SMTP_AIOSMTPD") != "1" {
		t.Skip("set RADLIB_SMTP_AIOSMTPD=1 (with aiosmtpd installed) to test against aiosmtpd")
	}
	py := os.Getenv("RADLIB_PYTHON")
	if py == "" {
		py = "python3"
	}
	py, err := exec.LookPath(py)
	if err != nil {
		t.Skipf("no Python: %v", err)
	}
	testCert(t)
	dir := t.TempDir()
	certFile, keyFile := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	kb, err := x509.MarshalECPrivateKey(certKey)
	if err != nil {
		t.Fatal(err)
	}
	must(t, os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER}), 0o600))
	must(t, os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}), 0o600))
	ports := make([]string, 2)
	for i := range ports {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		ports[i] = strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
		ln.Close()
	}
	script, err := filepath.Abs(filepath.Join("..", "..", "internal", "interop", "smtpd.py"))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(py, "-I", script, certFile, keyFile, user, pass, ports[0], ports[1])
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		stdin.Close()
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			cmd.Process.Kill()
			<-done
		}
		if t.Failed() {
			t.Logf("smtpd.py stderr:\n%s", stderr.String())
		}
	})
	sc := bufio.NewScanner(stdout)
	sc.Buffer(nil, 64<<20)
	if !sc.Scan() || sc.Text() != "READY" {
		cmd.Process.Kill()
		t.Skipf("smtpd.py did not start (is aiosmtpd installed?): %q\n%s", sc.Text(), stderr.String())
	}
	ch := make(chan received, 16)
	go func() {
		for sc.Scan() {
			var r received
			if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
				t.Errorf("smtpd.py output %q: %v", sc.Text(), err)
				continue
			}
			ch <- r
		}
	}()
	return "127.0.0.1:" + ports[0], "127.0.0.1:" + ports[1], ch
}

func next(t *testing.T, ch <-chan received) received {
	t.Helper()
	select {
	case r := <-ch:
		return r
	case <-time.After(20 * time.Second):
		t.Fatal("aiosmtpd received nothing")
	}
	return received{}
}

// TestAiosmtpdInterop sends through aiosmtpd, an independent SMTP
// server: STARTTLS and implicit TLS, AUTH PLAIN and LOGIN, a refused
// password, SMTPUTF8, and a mailmsg message whose received bytes match
// what WriteTo writes.
func TestAiosmtpdInterop(t *testing.T) {
	starttls, implicit, got := aiosmtpd(t, "me@example.com", "pässword 1")
	_, pool := testCert(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	opts := func(mode TLSMode, mech, pass string) *Options {
		return &Options{
			TLS: mode, TLSConfig: &tls.Config{RootCAs: pool}, Mechanism: mech,
			Credentials: &sasl.Credentials{Username: "me@example.com", Password: pass},
		}
	}

	for _, tc := range []struct {
		name, addr string
		mode       TLSMode
		mech       string
	}{
		{"STARTTLS PLAIN", starttls, StartTLS, ""},
		{"STARTTLS LOGIN", starttls, StartTLS, "LOGIN"},
		{"implicit TLS", implicit, ImplicitTLS, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := Dial(ctx, tc.addr, opts(tc.mode, tc.mech, "pässword 1"))
			must(t, err)
			defer c.Close()
			raw := "From: me@example.com\nTo: you@example.org\nSubject: hi\n\n.dot\nend"
			must(t, c.Send(ctx, "me@example.com", []string{"you@example.org", "b@bücher.example"}, strings.NewReader(raw), &SendOptions{Size: int64(len(raw))}))
			r := next(t, got)
			data, _ := base64.StdEncoding.DecodeString(r.Data)
			want := strings.ReplaceAll(raw, "\n", "\r\n") + "\r\n"
			if r.MailFrom != "me@example.com" || strings.Join(r.RcptTos, ",") != "you@example.org,b@xn--bcher-kva.example" ||
				string(data) != want || r.Login != "me@example.com" {
				t.Errorf("received %+v, data %q", r, data)
			}
			// aiosmtpd reports TLS for STARTTLS only.
			if _, ok := c.TLSConnectionState(); !ok || tc.mode == StartTLS && !r.TLS {
				t.Error("not TLS")
			}
			must(t, c.Quit(ctx))
		})
	}

	t.Run("wrong password", func(t *testing.T) {
		_, err := Dial(ctx, starttls, opts(StartTLS, "", "wrong"))
		var re *ReplyError
		if !errors.As(err, &re) || re.Code != 535 || strings.Contains(err.Error(), "wrong") {
			t.Fatalf("Dial: %v", err)
		}
	})

	t.Run("mailmsg", func(t *testing.T) {
		m := &mailmsg.Message{
			From:      &mail.Address{Name: "Zoë Tester", Address: "me@example.com"},
			To:        []*mail.Address{{Name: "José", Address: "josé@example.com"}},
			Bcc:       []*mail.Address{{Address: "hidden@example.com"}},
			Subject:   "Grüße 👋 你好 #18",
			Date:      time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC),
			MessageID: "fixed@example.com",
			Text:      "café ✓\n.\n",
			HTML:      "<p><b>bold</b></p>",
			Attachments: []*mailmsg.Part{
				{Filename: "Résumé 2026.txt", Data: []byte("café ✓")},
			},
		}
		c, err := Dial(ctx, starttls, opts(StartTLS, "", "pässword 1"))
		must(t, err)
		defer c.Close()
		must(t, c.SendMessage(ctx, m))
		r := next(t, got)
		data, _ := base64.StdEncoding.DecodeString(r.Data)
		if strings.Join(r.RcptTos, ",") != "josé@example.com,hidden@example.com" || !contains(r.MailOptions, "SMTPUTF8") {
			t.Errorf("envelope %v, options %v", r.RcptTos, r.MailOptions)
		}
		if bytes.Contains(data, []byte("hidden@")) {
			t.Error("Bcc in the data")
		}
		var want bytes.Buffer
		if _, err := m.WriteTo(&want); err != nil {
			t.Fatal(err)
		}
		// Boundaries are random: compare lengths and the header up to
		// the first one.
		cut := func(b []byte) string { return string(b[:bytes.Index(b, []byte("boundary="))]) }
		if len(data) != want.Len() || cut(data) != cut(want.Bytes()) {
			t.Errorf("received\n%s\nwant\n%s", data, want.Bytes())
		}
		msg, err := mail.ReadMessage(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.ReadAll(msg.Body); err != nil {
			t.Fatal(err)
		}
		must(t, c.Quit(ctx))
	})
}

func contains(list []string, s string) bool {
	for _, l := range list {
		if strings.EqualFold(l, s) {
			return true
		}
	}
	return false
}
