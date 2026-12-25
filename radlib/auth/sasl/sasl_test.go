package sasl

import (
	"errors"
	"strings"
	"testing"
)

func TestChoose(t *testing.T) {
	pw := Credentials{Username: "u", Password: "p"}
	tok := Credentials{Username: "u", Token: "t"}
	cases := []struct {
		offered []string
		c       Credentials
		out     string
	}{
		{[]string{"login", "plain", "cram-md5"}, pw, CRAMMD5},
		{[]string{"LOGIN", "PLAIN"}, pw, Plain},
		{[]string{"LOGIN", "SCRAM-SHA-256"}, pw, Login},
		{[]string{"PLAIN", "XOAUTH2"}, tok, XOAuth2},
		{[]string{"XOAUTH2", "OAUTHBEARER"}, tok, OAuthBearer},
		{[]string{"PLAIN"}, tok, ""},
		{[]string{"PLAIN"}, Credentials{}, ""},
		{nil, pw, ""},
	}
	for _, c := range cases {
		if got := Choose(c.offered, c.c, true); got != c.out {
			t.Errorf("Choose(%v, %+v, true) = %q, want %q", c.offered, c.c, got, c.out)
		}
	}
}

// Without encryption nothing that sends the password or token is picked.
func TestChooseUnencrypted(t *testing.T) {
	all := []string{"login", "plain", "cram-md5", "xoauth2", "oauthbearer"}
	noCRAM := []string{"LOGIN", "PLAIN", "XOAUTH2", "OAUTHBEARER"}
	cases := []struct {
		offered []string
		c       Credentials
		out     string
	}{
		{all, Credentials{Username: "u", Password: "p"}, CRAMMD5},
		{noCRAM, Credentials{Username: "u", Password: "p"}, ""},
		{all, Credentials{Username: "u", Token: "t"}, ""},
		{all, Credentials{Username: "u", Password: "p", Token: "t"}, ""},
		{all, Credentials{Token: "t"}, ""},
		{all, Credentials{Password: "p"}, ""},
	}
	for _, c := range cases {
		if got := Choose(c.offered, c.c, false); got != c.out {
			t.Errorf("Choose(%v, %+v, false) = %q, want %q", c.offered, c.c, got, c.out)
		}
	}
}

func start(t *testing.T, mech string, c Credentials) (*Client, []byte) {
	t.Helper()
	cl, err := NewClient(mech, c)
	if err != nil {
		t.Fatal(err)
	}
	name, ir, err := cl.Start()
	if err != nil || name != strings.ToUpper(mech) {
		t.Fatalf("Start = %q, %v", name, err)
	}
	return cl, ir
}

func TestPlain(t *testing.T) {
	// RFC 4616 section 4 examples
	cl, ir := start(t, Plain, Credentials{Username: "tim", Password: "tanstaaftanstaaf"})
	if string(ir) != "\x00tim\x00tanstaaftanstaaf" {
		t.Errorf("PLAIN = %q", ir)
	}
	// no initial response sent: the server's empty challenge gets it
	if r, err := cl.Next(nil); err != nil || string(r) != string(ir) {
		t.Errorf("Next = %q %v", r, err)
	}
	if _, err := cl.Next(nil); !errors.Is(err, ErrUnexpectedChallenge) {
		t.Errorf("third step err = %v", err)
	}
	_, ir = start(t, "plain", Credentials{Authzid: "Ursel", Username: "Kurt", Password: "xipj3plmq"})
	if string(ir) != "Ursel\x00Kurt\x00xipj3plmq" {
		t.Errorf("PLAIN with authzid = %q", ir)
	}
	if _, err := NewClient(Plain, Credentials{Username: "a\x00b"}); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("NUL accepted: %v", err)
	}
}

func TestLogin(t *testing.T) {
	cl, ir := start(t, Login, Credentials{Username: "tim", Password: "pw"})
	if ir != nil {
		t.Errorf("LOGIN initial response %q", ir)
	}
	u, _ := cl.Next([]byte("Username:"))
	p, _ := cl.Next([]byte("Password:"))
	if string(u) != "tim" || string(p) != "pw" {
		t.Errorf("LOGIN = %q %q", u, p)
	}
	if _, err := cl.Next(nil); !errors.Is(err, ErrUnexpectedChallenge) {
		t.Errorf("third step err = %v", err)
	}
}

func TestCRAMMD5(t *testing.T) {
	// RFC 2195 section 2 example
	cl, ir := start(t, CRAMMD5, Credentials{Username: "tim", Password: "tanstaaftanstaaf"})
	r, err := cl.Next([]byte("<1896.697170952@postoffice.reston.mci.net>"))
	if ir != nil || err != nil || string(r) != "tim b913a602c7eda7a495b4e6e7334d3890" {
		t.Errorf("CRAM-MD5 = %q %q %v", ir, r, err)
	}
	if _, err := cl.Next(nil); !errors.Is(err, ErrUnexpectedChallenge) {
		t.Errorf("second step err = %v", err)
	}
}

func TestXOAuth2(t *testing.T) {
	cl, ir := start(t, XOAuth2, Credentials{Username: "someuser@example.com", Token: "ya29.vF9dft4qmTc2Nvb3RlckBhdHRhdmlzdGEuY29tCg"})
	// the example in Google's XOAUTH2 protocol page, before base64
	want := "user=someuser@example.com\x01auth=Bearer ya29.vF9dft4qmTc2Nvb3RlckBhdHRhdmlzdGEuY29tCg\x01\x01"
	if string(ir) != want {
		t.Errorf("XOAUTH2 = %q", ir)
	}
	// an error challenge is answered with an empty response
	if r, err := cl.Next([]byte(`{"status":"401"}`)); err != nil || len(r) != 0 || r == nil {
		t.Errorf("error challenge: %q %v", r, err)
	}
	if _, err := NewClient(XOAuth2, Credentials{Username: "u"}); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("missing token: %v", err)
	}
}

func TestOAuthBearer(t *testing.T) {
	// RFC 7628 section 4.1 example
	cl, ir := start(t, OAuthBearer, Credentials{Username: "user@example.com", Host: "server.example.com", Port: 143, Token: "vF9dft4qmTc2Nvb3RlckBhbHRhdmlzdGEuY29tCg=="})
	want := "n,a=user@example.com,\x01host=server.example.com\x01port=143\x01auth=Bearer vF9dft4qmTc2Nvb3RlckBhbHRhdmlzdGEuY29tCg==\x01\x01"
	if string(ir) != want {
		t.Errorf("OAUTHBEARER = %q", ir)
	}
	// RFC 7628 section 3.2.3: an error challenge is answered with 0x01
	if r, err := cl.Next([]byte(`{"status":"invalid_token"}`)); err != nil || string(r) != "\x01" {
		t.Errorf("error challenge: %q %v", r, err)
	}
	_, ir = start(t, OAuthBearer, Credentials{Username: "a,b=c", Token: "t"})
	if string(ir) != "n,a=a=2Cb=3Dc,\x01auth=Bearer t\x01\x01" {
		t.Errorf("saslname escaping: %q", ir)
	}
	_, ir = start(t, OAuthBearer, Credentials{Token: "t"})
	if string(ir) != "n,,\x01auth=Bearer t\x01\x01" {
		t.Errorf("no user: %q", ir)
	}
	for _, port := range []int{-1, 65536} {
		if _, err := NewClient(OAuthBearer, Credentials{Token: "t", Port: port}); !errors.Is(err, ErrInvalidCredentials) {
			t.Errorf("port %d: err = %v, want ErrInvalidCredentials", port, err)
		}
	}
	if _, err := NewClient(OAuthBearer, Credentials{Token: "t\x01"}); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("0x01 accepted: %v", err)
	}
	// RFC 5801's saslname has no NUL.
	for _, c := range []Credentials{{Username: "a\x00", Token: "t"}, {Authzid: "a\x00", Token: "t"}} {
		if _, err := NewClient(OAuthBearer, c); !errors.Is(err, ErrInvalidCredentials) {
			t.Errorf("NUL accepted in %q %q: %v", c.Username, c.Authzid, err)
		}
	}
}

func TestUnsupported(t *testing.T) {
	for _, m := range []string{"GSSAPI", "SCRAM-SHA-256", ""} {
		_, err := NewClient(m, Credentials{Username: "u", Password: "p"})
		if !errors.Is(err, ErrUnsupported) || !errors.Is(err, errors.ErrUnsupported) {
			t.Errorf("NewClient(%q) err = %v", m, err)
		}
	}
}

// FuzzNext answers arbitrary challenges with every mechanism: no panics.
func FuzzNext(f *testing.F) {
	f.Add([]byte("<1896.697170952@postoffice.reston.mci.net>"), []byte{})
	f.Add([]byte{}, []byte(`{"status":"401"}`))
	f.Fuzz(func(t *testing.T, a, b []byte) {
		for _, m := range []string{Plain, Login, CRAMMD5, XOAuth2, OAuthBearer} {
			c, err := NewClient(m, Credentials{Username: "u", Password: "p", Token: "t"})
			if err != nil {
				t.Fatal(err)
			}
			c.Start()
			c.Next(a)
			c.Next(b)
			c.Next(a)
		}
	})
}
