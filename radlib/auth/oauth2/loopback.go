package oauth2

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net"
	"net/http"
	"strings"
	"sync"
)

// Loopback receives an authorization redirect on a local port, the
// redirect method RFC 8252 section 7.3 recommends for desktop apps.
type Loopback struct {
	// RedirectURL is "http://127.0.0.1:<port>/callback"; register a
	// loopback redirect with the provider (most accept any port).
	RedirectURL string

	// SuccessHTML and FailureHTML are shown in the browser after the
	// redirect. Defaults say the window can be closed.
	SuccessHTML, FailureHTML string

	ln     net.Listener
	srv    *http.Server
	result chan loopbackResult
	once   sync.Once
	state  string
	issuer string
}

type loopbackResult struct {
	code string
	err  error
}

// NewLoopback listens on 127.0.0.1 on a free port. state is the value the
// authorization request carries; issuer, if not empty, is checked against
// the RFC 9207 "iss" response parameter.
func NewLoopback(state, issuer string) (*Loopback, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("oauth2: loopback listener: %w", err)
	}
	l := &Loopback{
		RedirectURL: fmt.Sprintf("http://127.0.0.1:%d/callback", ln.Addr().(*net.TCPAddr).Port),
		ln:          ln,
		result:      make(chan loopbackResult, 1),
		state:       state,
		issuer:      issuer,
		SuccessHTML: "<!doctype html><title>Signed in</title><p>You are signed in. You can close this window.</p>",
		FailureHTML: "<!doctype html><title>Sign-in failed</title><p>Sign-in failed: %s</p>",
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/callback", l.handle)
	l.srv = &http.Server{Handler: mux}
	go l.srv.Serve(ln)
	return l, nil
}

func (l *Loopback) handle(w http.ResponseWriter, r *http.Request) {
	code, err := ParseRedirect(r.URL, l.state, l.issuer)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		if strings.Contains(l.FailureHTML, "%s") {
			fmt.Fprintf(w, l.FailureHTML, html.EscapeString(err.Error()))
		} else {
			fmt.Fprint(w, l.FailureHTML)
		}
		// A request with the wrong state may be a stray or forged one;
		// keep waiting for the real redirect.
		if strings.Contains(err.Error(), "state mismatch") {
			return
		}
	} else {
		fmt.Fprint(w, l.SuccessHTML)
	}
	l.once.Do(func() { l.result <- loopbackResult{code, err} })
}

// Wait blocks until the redirect arrives or ctx ends, then shuts the
// listener down.
func (l *Loopback) Wait(ctx context.Context) (string, error) {
	defer l.Close()
	select {
	case r := <-l.result:
		return r.code, r.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// Close stops the listener.
func (l *Loopback) Close() error {
	return l.srv.Close()
}

// AuthorizeLoopback runs the whole desktop sign-in: it starts a loopback
// listener, builds an authorization URL with state and PKCE, calls open
// with it (open the system browser there), waits for the redirect and
// exchanges the code. The Config's RedirectURL is ignored; a copy with
// the loopback URL is used.
func (c *Config) AuthorizeLoopback(ctx context.Context, open func(authURL string) error, opts ...AuthCodeOption) (*Token, error) {
	if open == nil {
		return nil, errors.New("oauth2: AuthorizeLoopback needs an open function")
	}
	state := GenerateState()
	l, err := NewLoopback(state, "")
	if err != nil {
		return nil, err
	}
	defer l.Close()
	cc := &Config{
		ClientID: c.ClientID, ClientSecret: c.ClientSecret, AuthURL: c.AuthURL, TokenURL: c.TokenURL,
		RedirectURL: l.RedirectURL, Scopes: c.Scopes, AuthStyle: c.AuthStyle, HTTPClient: c.HTTPClient,
	}
	verifier := GenerateVerifier()
	if err := open(cc.AuthCodeURL(state, append([]AuthCodeOption{S256ChallengeOption(verifier)}, opts...)...)); err != nil {
		return nil, err
	}
	code, err := l.Wait(ctx)
	if err != nil {
		return nil, err
	}
	return cc.Exchange(ctx, code, VerifierOption(verifier))
}
