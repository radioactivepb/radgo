package sasl

import (
	"encoding/base64"
	"testing"
)

// The exchanges printed in the RFCs, byte for byte as they are on the
// wire there (base64, unfolded).
func TestRFCExchanges(t *testing.T) {
	const bearer = "vF9dft4qmTc2Nvb3RlckBhbHRhdmlzdGEuY29tCg=="
	user := Credentials{Username: "user@example.com", Host: "server.example.com", Token: bearer}
	imap, smtp := user, user
	imap.Port, smtp.Port = 143, 587
	test := Credentials{Username: "test", Password: "1234"}
	pop := Credentials{Authzid: "test", Username: "test", Password: "test"}
	tim := Credentials{Username: "tim", Password: "tanstaaftanstaaf"}
	for _, c := range []struct {
		name, mech string
		creds      Credentials
		initial    string // the initial response, "" when there is none
		exchange   [][2]string
	}{
		{"RFC 4954 4.1, SMTP PLAIN", Plain, Credentials{Authzid: "test", Username: "test", Password: "1234"}, "dGVzdAB0ZXN0ADEyMzQ=", nil},
		{"RFC 5034 6, POP3 PLAIN", Plain, pop, "dGVzdAB0ZXN0AHRlc3Q=", nil},
		{"RFC 9051 6.2.2, IMAP PLAIN", Plain, pop, "dGVzdAB0ZXN0AHRlc3Q=", nil},
		{"RFC 2195 2, IMAP CRAM-MD5", CRAMMD5, tim, "",
			[][2]string{{"PDE4OTYuNjk3MTcwOTUyQHBvc3RvZmZpY2UucmVzdG9uLm1jaS5uZXQ+", "dGltIGI5MTNhNjAyYzdlZGE3YTQ5NWI0ZTZlNzMzNGQzODkw"}}},
		{"RFC 7628 4.1, IMAP", OAuthBearer, imap,
			"bixhPXVzZXJAZXhhbXBsZS5jb20sAWhvc3Q9c2VydmVyLmV4YW1wbGUuY29tAXBvcnQ9MTQzAWF1dGg9QmVhcmVyIHZGOWRmdDRxbVRjMk52YjNSbGNrQmhiSFJoZG1semRHRXVZMjl0Q2c9PQEB", nil},
		{"RFC 7628 4.1, SMTP", OAuthBearer, smtp,
			"bixhPXVzZXJAZXhhbXBsZS5jb20sAWhvc3Q9c2VydmVyLmV4YW1wbGUuY29tAXBvcnQ9NTg3AWF1dGg9QmVhcmVyIHZGOWRmdDRxbVRjMk52YjNSbGNrQmhiSFJoZG1semRHRXVZMjl0Q2c9PQEB", nil},
		// 4.3 and 4.4 fail; the error challenge is answered with "AQ==".
		{"RFC 7628 4.3, the dummy response", OAuthBearer, imap,
			"bixhPXVzZXJAZXhhbXBsZS5jb20sAWhvc3Q9c2VydmVyLmV4YW1wbGUuY29tAXBvcnQ9MTQzAWF1dGg9QmVhcmVyIHZGOWRmdDRxbVRjMk52YjNSbGNrQmhiSFJoZG1semRHRXVZMjl0Q2c9PQEB",
			[][2]string{{"eyJzdGF0dXMiOiJpbnZhbGlkX3Rva2VuIiwic2NvcGUiOiJleGFtcGxlX3Njb3BlIiwib3BlbmlkLWNvbmZpZ3VyYXRpb24iOiJodHRwczovL2V4YW1wbGUuY29tLy53ZWxsLWtub3duL29wZW5pZC1jb25maWd1cmF0aW9uIn0=", "AQ=="}}},
		{"RFC 4954 4.1, SMTP PLAIN without an initial response", Plain, test, "", [][2]string{{"", "AHRlc3QAMTIzNA=="}}},
	} {
		cl, err := NewClient(c.mech, c.creds)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		_, ir, err := cl.Start()
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := base64.StdEncoding.EncodeToString(ir); c.initial != "" && got != c.initial {
			t.Errorf("%s: initial response %s, want %s", c.name, got, c.initial)
		}
		for _, x := range c.exchange {
			ch, err := base64.StdEncoding.DecodeString(x[0])
			if err != nil {
				t.Fatalf("%s: %v", c.name, err)
			}
			r, err := cl.Next(ch)
			if got := base64.StdEncoding.EncodeToString(r); err != nil || got != x[1] {
				t.Errorf("%s: response %s %v, want %s", c.name, got, err, x[1])
			}
		}
	}
}
