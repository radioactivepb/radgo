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
	"time"
)

// Loopback receives an authorization redirect on a local port, the
// redirect method RFC 8252 section 7.3 recommends for desktop apps.
type Loopback struct {
	// RedirectURL is "http://127.0.0.1:<port>/callback"; register a
	// loopback redirect with the provider (most accept any port).
	RedirectURL string

	// SuccessHTML and FailureHTML are shown in the browser after the
	// redirect. Defaults say the window can be closed. A "%s" in
	// FailureHTML is replaced with the error, escaped for HTML. Change
	// them before the browser is opened.
	//
	// Experimental: they may move to LoopbackOptions, as setting them on a
	// running server races with its requests.
	SuccessHTML, FailureHTML string

	ln     net.Listener
	srv    *http.Server
	result chan loopbackResult
	once   sync.Once
	state  string
	issuer string
	reqIss bool // RequireIssuer
}

type loopbackResult struct {
	code string
	err  error
}

// LoopbackOptions are the optional settings of NewLoopback and
// Config.AuthorizeLoopback. Nil means all defaults.
type LoopbackOptions struct {
	// Issuer, if not empty, is the server's issuer identifier: a redirect
	// whose "iss" parameter (RFC 9207) names another fails.
	Issuer string
	// RequireIssuer makes a redirect without "iss" fail, for a server whose
	// metadata says that it sends one (RFC 9207 section 2.4). It needs an
	// Issuer.
	RequireIssuer bool
}

// NewLoopback listens on 127.0.0.1 on a free port. state is the value the
// authorization request carries, such as one from GenerateState; it must
// not be empty.
func NewLoopback(state string, opt *LoopbackOptions) (*Loopback, error) {
	if state == "" {
		return nil, errors.New("oauth2: NewLoopback needs a state")
	}
	var o LoopbackOptions
	if opt != nil {
		o = *opt
	}
	if o.RequireIssuer && o.Issuer == "" {
		return nil, errors.New("oauth2: RequireIssuer needs an Issuer")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("oauth2: loopback listener: %w", err)
	}
	l := &Loopback{
		RedirectURL: fmt.Sprintf("http://127.0.0.1:%d/callback", ln.Addr().(*net.TCPAddr).Port),
		ln:          ln,
		result:      make(chan loopbackResult, 1),
		state:       state,
		issuer:      o.Issuer,
		reqIss:      o.RequireIssuer,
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
	code, err := parseRedirect(r.URL, l.state, l.issuer, l.reqIss)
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
		if errors.Is(err, ErrStateMismatch) {
			return
		}
	} else {
		fmt.Fprint(w, l.SuccessHTML)
	}
	l.once.Do(func() { l.result <- loopbackResult{code, err} })
}

// Wait blocks until the redirect arrives or ctx ends, then shuts the
// listener down, after the page has gone to the browser.
func (l *Loopback) Wait(ctx context.Context) (string, error) {
	defer l.Close()
	select {
	case r := <-l.result:
		// The handler is still sending the page: closing now would show
		// the user a broken one. The timeout covers a connection the
		// browser opened and left unused.
		sctx, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		l.srv.Shutdown(sctx)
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
// the loopback URL is used. opt is as for NewLoopback, and may be nil; an
// empty opt.Issuer means c.Issuer, and either RequireIssuer counts. opts are added to the authorization URL
// only.
func (c *Config) AuthorizeLoopback(ctx context.Context, open func(authURL string) error, opt *LoopbackOptions, opts ...AuthCodeOption) (*Token, error) {
	if open == nil {
		return nil, errors.New("oauth2: AuthorizeLoopback needs an open function")
	}
	// Before the user signs in for nothing.
	if err := c.checkSecure(c.TokenURL); c.TokenURL != "" && err != nil {
		return nil, err
	}
	var o LoopbackOptions
	if opt != nil {
		o = *opt
	}
	if o.Issuer == "" {
		o.Issuer = c.Issuer
	}
	o.RequireIssuer = o.RequireIssuer || c.RequireIssuer
	state := GenerateState()
	l, err := NewLoopback(state, &o)
	if err != nil {
		return nil, err
	}
	defer l.Close()
	cc := *c
	cc.RedirectURL = l.RedirectURL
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
