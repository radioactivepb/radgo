package sasl_test

import (
	"bufio"
	"encoding/base64"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/auth/sasl"
)

// TestDovecot authenticates to an IMAP server with every mechanism, with
// and without the initial response, rightly and wrongly. It runs only
// with RADLIB_SASL_DOVECOT set to the server's address, and last passed
// against Dovecot 2.3.21 set up with
//
//	disable_plaintext_auth = no
//	auth_mechanisms = plain login cram-md5 xoauth2 oauthbearer
//	passdb { driver = passwd-file, args = scheme=PLAIN users,
//	    mechanisms = plain login cram-md5 }
//	passdb { driver = oauth2, mechanisms = xoauth2 oauthbearer }
//
// The users file holds the two users with passwords below, and the oauth2
// tokeninfo_url is a local server that answers {"email": user, "active":
// true} for the two tokens below and 401 for any other.
func TestDovecot(t *testing.T) {
	addr := os.Getenv("RADLIB_SASL_DOVECOT")
	if addr == "" {
		t.Skip("set RADLIB_SASL_DOVECOT=host:port to test against Dovecot")
	}
	alice := sasl.Credentials{Username: "alice", Password: "s3cret pass", Token: "good-token", Host: "localhost", Port: 143}
	// ',' and '=' must be escaped in an OAUTHBEARER user name.
	odd := sasl.Credentials{Username: "b,o=b@example.com", Password: "pw", Token: "good/token+=="}
	for _, mech := range []string{sasl.Plain, sasl.Login, sasl.CRAMMD5, sasl.XOAuth2, sasl.OAuthBearer} {
		for _, creds := range []sasl.Credentials{alice, odd} {
			bad := creds
			bad.Password, bad.Token = "wrong", "wrong-token"
			for _, withIR := range []bool{true, false} {
				if got := imapAuth(t, addr, mech, creds, withIR); got != "OK" {
					t.Errorf("%s %q, initial response %v: %s", mech, creds.Username, withIR, got)
				}
				if got := imapAuth(t, addr, mech, bad, withIR); got != "NO" {
					t.Errorf("%s %q with a wrong secret, initial response %v: %s", mech, creds.Username, withIR, got)
				}
			}
		}
	}
}

// imapAuth runs one AUTHENTICATE command and returns the status of its
// tagged reply.
func imapAuth(t *testing.T, addr, mech string, creds sasl.Credentials, withIR bool) string {
	t.Helper()
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(30 * time.Second))
	r := bufio.NewReader(conn)
	line := func() string {
		s, err := r.ReadString('\n')
		if err != nil {
			t.Fatalf("%s: %v", mech, err)
		}
		return strings.TrimRight(s, "\r\n")
	}
	line() // greeting
	cl, err := sasl.NewClient(mech, creds)
	if err != nil {
		t.Fatal(err)
	}
	name, ir, err := cl.Start()
	if err != nil {
		t.Fatal(err)
	}
	cmd := "a AUTHENTICATE " + name
	if withIR && ir != nil {
		cmd += " " + base64.StdEncoding.EncodeToString(ir)
	}
	conn.Write([]byte(cmd + "\r\n"))
	for {
		s := line()
		if rest, ok := strings.CutPrefix(s, "a "); ok {
			status, _, _ := strings.Cut(rest, " ")
			return status
		}
		ch, ok := strings.CutPrefix(s, "+")
		if !ok {
			continue // an untagged line
		}
		dec, err := base64.StdEncoding.DecodeString(strings.TrimSpace(ch))
		if err != nil {
			t.Fatalf("%s: challenge %q: %v", mech, s, err)
		}
		resp, err := cl.Next(dec)
		if err != nil {
			t.Fatalf("%s: Next(%q): %v", mech, dec, err)
		}
		conn.Write([]byte(base64.StdEncoding.EncodeToString(resp) + "\r\n"))
	}
}
