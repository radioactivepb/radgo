// Package sasl implements the client side of the SASL mechanisms (RFC 4422)
// that mail and chat servers offer: PLAIN, LOGIN, CRAM-MD5, XOAUTH2 and
// OAUTHBEARER.
//
// A [Client] produces the bytes of one authentication exchange; the
// protocol around it (SMTP and POP3 "AUTH" with "334" challenges, IMAP
// "AUTHENTICATE" with "+" continuations, XMPP, LDAP) stays with the caller,
// and so does the base64 encoding those protocols put on the wire.
//
//	// serverMechs is, e.g., from SMTP's EHLO "AUTH" line.
//	mech := sasl.Choose(serverMechs, creds, true) // true: over TLS
//	c, err := sasl.NewClient(mech, creds)
//	if err != nil {
//		return err
//	}
//	name, ir, err := c.Start()
//	// send "AUTH name [base64(ir)]"; for each challenge the server sends,
//	// send base64 of c.Next(challenge) until the server says yes or no.
//
// Mechanisms and references: PLAIN (RFC 4616), LOGIN
// (draft-murchison-sasl-login-00), CRAM-MD5 (RFC 2195), XOAUTH2 (Google's
// and Microsoft's XOAUTH2 protocol pages) and OAUTHBEARER (RFC 7628).
// SCRAM, DIGEST-MD5, NTLM, GSSAPI and EXTERNAL are not implemented, and no
// mechanism negotiates a security layer. User names and passwords are sent
// as given, without SASLprep (RFC 4013).
//
// # Security
//
// PLAIN, LOGIN, XOAUTH2 and OAUTHBEARER send the password or token in
// clear text (base64 is not encryption): use them only over TLS. CRAM-MD5
// keeps the password off the wire but lets an eavesdropper try passwords
// offline, and needs the server to store it in the clear; it is offered for
// old servers. Clients copy the credentials they are given and keep them
// until garbage collected.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
package sasl

import (
	"crypto/hmac"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Mechanism names, as servers advertise them.
const (
	Plain       = "PLAIN"
	Login       = "LOGIN"
	CRAMMD5     = "CRAM-MD5"
	XOAuth2     = "XOAUTH2"
	OAuthBearer = "OAUTHBEARER"
)

// Errors returned by [NewClient] and [Client.Next].
var (
	// ErrUnsupported is returned by NewClient for a mechanism this package
	// does not implement. It matches errors.ErrUnsupported too.
	ErrUnsupported error = unsupportedError{}
	// ErrInvalidCredentials is returned by NewClient when a credential
	// cannot be encoded in the mechanism (a NUL byte in a PLAIN field or
	// an OAUTHBEARER name, a 0x01 byte in an OAuth field, a Port outside
	// 0-65535) or the token of an OAuth mechanism is missing. PLAIN, LOGIN and CRAM-MD5 accept an empty
	// Username or Password; the server decides.
	ErrInvalidCredentials = errors.New("sasl: invalid credentials for the mechanism")
	// ErrUnexpectedChallenge is returned by Next when the server sends a
	// challenge after the mechanism has nothing more to say.
	ErrUnexpectedChallenge = errors.New("sasl: unexpected server challenge")
)

type unsupportedError struct{}

func (unsupportedError) Error() string        { return "sasl: unsupported mechanism" }
func (unsupportedError) Is(target error) bool { return target == errors.ErrUnsupported }

// Credentials are what a mechanism may use. Each mechanism reads only
// the fields it needs.
type Credentials struct {
	// Username is the authentication identity (all mechanisms; optional
	// for OAUTHBEARER).
	Username string
	// Password is used by PLAIN, LOGIN and CRAM-MD5.
	Password string
	// Authzid is the authorization identity to act as, for PLAIN and
	// OAUTHBEARER (its gs2 "a=" field). Empty means none for PLAIN, and
	// Username for OAUTHBEARER.
	Authzid string
	// Token is the OAuth 2.0 bearer token for XOAUTH2 and OAUTHBEARER.
	Token string
	// Host and Port are the server's host name and port, sent by
	// OAUTHBEARER when set. Empty and zero mean not sent.
	Host string
	Port int
}

// Client is the client side of one authentication exchange. Get one from
// [NewClient]; the zero value cannot be used. A Client is used once, from
// one goroutine.
type Client struct{ m mechanism }

// Start returns the mechanism name and the initial response, nil when the
// mechanism has none. Send the initial response with the command when the
// protocol allows it; otherwise the server answers with an empty
// challenge, and Next returns it then.
func (c *Client) Start() (mech string, ir []byte, err error) { return c.m.Start() }

// Next returns the response to a server challenge (decoded from the
// protocol's base64). It returns [ErrUnexpectedChallenge] when the
// mechanism has no response left.
func (c *Client) Next(challenge []byte) (response []byte, err error) { return c.m.Next(challenge) }

// mechanism is one mechanism's side of the exchange, behind Client.
type mechanism interface {
	Start() (string, []byte, error)
	Next(challenge []byte) ([]byte, error)
}

// NewClient returns a Client for the mechanism mech (case-insensitive) with
// credentials c. It returns an error matching [ErrUnsupported] for a
// mechanism this package does not implement and [ErrInvalidCredentials]
// for credentials the mechanism cannot use.
func NewClient(mech string, c Credentials) (*Client, error) {
	m, err := newMechanism(mech, c)
	if err != nil {
		return nil, err
	}
	return &Client{m: m}, nil
}

// newMechanism is NewClient without the wrapper.
func newMechanism(mech string, c Credentials) (mechanism, error) {
	switch strings.ToUpper(mech) {
	case Plain:
		if strings.ContainsRune(c.Authzid+c.Username+c.Password, 0) {
			return nil, fmt.Errorf("%w: NUL in a PLAIN field", ErrInvalidCredentials)
		}
		return &oneShot{mech: Plain, msg: []byte(c.Authzid + "\x00" + c.Username + "\x00" + c.Password)}, nil
	case Login:
		return &loginClient{user: c.Username, pass: c.Password}, nil
	case CRAMMD5:
		return &cramClient{user: c.Username, pass: c.Password}, nil
	case XOAuth2:
		if c.Token == "" || strings.ContainsRune(c.Username+c.Token, 1) {
			return nil, fmt.Errorf("%w: XOAUTH2 needs a token and no 0x01 bytes", ErrInvalidCredentials)
		}
		msg := "user=" + c.Username + "\x01auth=Bearer " + c.Token + "\x01\x01"
		return &oneShot{mech: XOAuth2, msg: []byte(msg), onError: []byte{}}, nil
	case OAuthBearer:
		if c.Token == "" || strings.ContainsRune(c.Authzid+c.Username+c.Host+c.Token, 1) {
			return nil, fmt.Errorf("%w: OAUTHBEARER needs a token and no 0x01 bytes", ErrInvalidCredentials)
		}
		if strings.ContainsRune(c.Authzid+c.Username, 0) {
			return nil, fmt.Errorf("%w: NUL in an OAUTHBEARER name", ErrInvalidCredentials)
		}
		if c.Port < 0 || c.Port > 65535 {
			return nil, fmt.Errorf("%w: OAUTHBEARER port %d out of range", ErrInvalidCredentials, c.Port)
		}
		authz := c.Authzid
		if authz == "" {
			authz = c.Username
		}
		msg := "n,"
		if authz != "" {
			msg += "a=" + saslname(authz)
		}
		msg += ",\x01"
		if c.Host != "" {
			msg += "host=" + c.Host + "\x01"
		}
		if c.Port != 0 {
			msg += "port=" + strconv.Itoa(c.Port) + "\x01"
		}
		msg += "auth=Bearer " + c.Token + "\x01\x01"
		return &oneShot{mech: OAuthBearer, msg: []byte(msg), onError: []byte{1}}, nil
	}
	return nil, fmt.Errorf("%w %q", ErrUnsupported, mech)
}

// saslname escapes ',' and '=' as RFC 5801 section 4 asks.
func saslname(s string) string {
	return strings.NewReplacer("=", "=3D", ",", "=2C").Replace(s)
}

// Choose returns the mechanism to use from those the server offers
// (case-insensitive), given the credentials, or "" when none fits.
// encrypted says whether the connection is encrypted (TLS). With a Token
// it picks OAUTHBEARER, then XOAUTH2; otherwise, with a Username, it picks
// CRAM-MD5, PLAIN, then LOGIN. When encrypted is false, only CRAM-MD5 is
// considered, as the others send the password or token itself: Choose
// picks it with a Username and no Token, and returns "" otherwise. The
// order may change when mechanisms are added.
//
// Experimental: encrypted may move into an options struct, as channel
// binding will need more than a bool.
func Choose(offered []string, c Credentials, encrypted bool) string {
	has := map[string]bool{}
	for _, m := range offered {
		has[strings.ToUpper(m)] = true
	}
	var prefs []string
	switch {
	case c.Token != "":
		if encrypted {
			prefs = []string{OAuthBearer, XOAuth2}
		}
	case c.Username != "":
		prefs = []string{CRAMMD5}
		if encrypted {
			prefs = append(prefs, Plain, Login)
		}
	}
	for _, m := range prefs {
		if has[m] {
			return m
		}
	}
	return ""
}

// oneShot is a mechanism with one message, sent as the initial response
// or as the answer to an empty first challenge. A later or non-empty
// challenge is an error report from the server (XOAUTH2, OAUTHBEARER),
// answered with onError so the server can finish the exchange.
type oneShot struct {
	mech    string
	msg     []byte
	onError []byte // nil: such a challenge is unexpected
	steps   int
}

func (c *oneShot) Start() (string, []byte, error) {
	return c.mech, append([]byte(nil), c.msg...), nil
}

func (c *oneShot) Next(challenge []byte) ([]byte, error) {
	c.steps++
	if c.steps == 1 && len(challenge) == 0 {
		return append([]byte(nil), c.msg...), nil
	}
	if c.onError != nil && c.steps <= 2 {
		return append(make([]byte, 0, len(c.onError)), c.onError...), nil
	}
	return nil, ErrUnexpectedChallenge
}

type loginClient struct {
	user, pass string
	steps      int
}

func (c *loginClient) Start() (string, []byte, error) { return Login, nil, nil }

// Next answers "Username:" then "Password:"; the challenge text is not
// checked, since servers word it differently.
func (c *loginClient) Next([]byte) ([]byte, error) {
	c.steps++
	switch c.steps {
	case 1:
		return []byte(c.user), nil
	case 2:
		return []byte(c.pass), nil
	}
	return nil, ErrUnexpectedChallenge
}

type cramClient struct {
	user, pass string
	done       bool
}

func (c *cramClient) Start() (string, []byte, error) { return CRAMMD5, nil, nil }

func (c *cramClient) Next(challenge []byte) ([]byte, error) {
	if c.done {
		return nil, ErrUnexpectedChallenge
	}
	c.done = true
	m := hmac.New(md5.New, []byte(c.pass))
	m.Write(challenge)
	return []byte(c.user + " " + hex.EncodeToString(m.Sum(nil))), nil
}
