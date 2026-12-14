// Package sasl implements the client side of the SASL mechanisms gurl
// uses for SMTP, POP3 and IMAP: PLAIN, LOGIN, CRAM-MD5, XOAUTH2 and
// OAUTHBEARER, plus curl's rules for picking one. Contributed from gurl
// (radon/gurl mail.go, the SASL parts only).
//
//	mech := sasl.Choose(serverMechs, "", false) // "CRAM-MD5", "PLAIN" or "LOGIN"
//	ir, step := sasl.Start(mech, sasl.Credentials{User: "alice", Password: "pw"})
//	// send "AUTH <mech> [ir]"; for each "334 <base64 challenge>" reply,
//	// decode the challenge and send step(challenge).
//
// Responses are already base64-encoded, ready to put on the wire.
//
// # Status
//
// Experimental: handed over from gurl as-is (radon/radlib-go#52). The API
// will be reworked to API.md before 2.0. The protocol exchange itself
// (SMTP/POP3 "334" lines, IMAP continuations) stays in the caller.
package sasl

import (
	"crypto/hmac"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"strings"
)

// Credentials are the inputs a mechanism may use.
type Credentials struct {
	User     string
	Password string
	// Authzid is the authorization identity for PLAIN; empty means none.
	Authzid string
	// Bearer is the OAuth 2.0 token for XOAUTH2 and OAUTHBEARER.
	Bearer string
	// Host and Port are the server's, sent by OAUTHBEARER.
	Host, Port string
}

var known = map[string]bool{"LOGIN": true, "PLAIN": true, "CRAM-MD5": true, "DIGEST-MD5": true, "GSSAPI": true, "EXTERNAL": true,
	"NTLM": true, "XOAUTH2": true, "OAUTHBEARER": true, "SCRAM-SHA-1": true, "SCRAM-SHA-256": true}

// Known reports whether mech (upper case) is a SASL mechanism name curl
// accepts in an AUTH= login option, whether or not this package
// implements it.
func Known(mech string) bool { return known[mech] }

// Choose picks the mechanism to use from those the server offers, as
// curl does. want is the AUTH= login option, upper case; "" or "*" means
// any. With a bearer token only OAUTHBEARER and XOAUTH2 are considered;
// otherwise curl's preference is CRAM-MD5, PLAIN, LOGIN. It returns ""
// when nothing fits.
func Choose(offered []string, want string, bearer bool) string {
	has := map[string]bool{}
	for _, m := range offered {
		has[strings.ToUpper(m)] = true
	}
	if want != "" && want != "*" {
		if has[want] {
			return want
		}
		return ""
	}
	if bearer {
		for _, m := range []string{"OAUTHBEARER", "XOAUTH2"} {
			if has[m] {
				return m
			}
		}
		return "" // with a bearer token curl uses nothing else
	}
	for _, m := range []string{"CRAM-MD5", "PLAIN", "LOGIN"} {
		if has[m] {
			return m
		}
	}
	return ""
}

// Start returns the base64 initial response for mech (empty when the
// mechanism has none) and a function that answers each decoded server
// challenge with a base64 response. LOGIN's initial response is the user
// name: send it with the command when the server allows an initial
// response, otherwise as the answer to the first challenge, then answer
// the next with step. For a mechanism this package does not implement,
// step returns "*", which cancels the exchange.
func Start(mech string, c Credentials) (ir string, step func(challenge []byte) (string, error)) {
	enc := base64.StdEncoding.EncodeToString
	user, pass := c.User, c.Password
	switch mech {
	case "PLAIN":
		ir := enc([]byte(c.Authzid + "\x00" + user + "\x00" + pass))
		return ir, func([]byte) (string, error) { return ir, nil }
	case "LOGIN":
		return enc([]byte(user)), func([]byte) (string, error) {
			return enc([]byte(pass)), nil
		}
	case "CRAM-MD5":
		return "", func(ch []byte) (string, error) {
			m := hmac.New(md5.New, []byte(pass))
			m.Write(ch)
			return enc([]byte(user + " " + hex.EncodeToString(m.Sum(nil)))), nil
		}
	case "XOAUTH2":
		ir := enc([]byte("user=" + user + "\x01auth=Bearer " + c.Bearer + "\x01\x01"))
		return ir, func([]byte) (string, error) { return "", nil }
	case "OAUTHBEARER":
		ir := enc([]byte("n,a=" + user + ",\x01host=" + c.Host + "\x01port=" + c.Port + "\x01auth=Bearer " + c.Bearer + "\x01\x01"))
		return ir, func([]byte) (string, error) { return "AQ==", nil }
	}
	return "", func([]byte) (string, error) { return "*", nil }
}
