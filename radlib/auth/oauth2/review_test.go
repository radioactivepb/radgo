package oauth2

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

var ids atomic.Int32

// freshID returns a client ID nothing has been learnt about: styles is
// process-wide, and a later test server can get an earlier one's port.
func freshID() string { return "app" + strconv.Itoa(int(ids.Add(1))) }

// styled is an endpoint that takes the client secret in one way only, or
// in any ("any"), and counts its requests. status is that of a refusal.
type styled struct {
	*httptest.Server
	mu     sync.Mutex
	want   string // "header", "params" or "any"
	status int
	n      int
}

func newStyled(t *testing.T, want string, status int) *styled {
	s := &styled{want: want, status: status}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.n++
		got := "params"
		if _, _, ok := r.BasicAuth(); ok {
			got = "header"
		}
		if s.want != "any" && s.want != got {
			w.WriteHeader(s.status)
			io.WriteString(w, `{"error":"invalid_client"}`)
			return
		}
		io.WriteString(w, `{"access_token":"at","token_type":"Bearer","active":true}`)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *styled) set(want string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.want = want
}

func (s *styled) requests() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.n
}

// A revocation endpoint that ignores client authentication must not
// decide how the token endpoint is spoken to, and two servers known only
// by their introspection endpoints do not share what was learnt.
func TestAuthStylePerEndpoint(t *testing.T) {
	ctx := context.Background()
	revoke, token := newStyled(t, "any", 401), newStyled(t, "params", 401)
	c := &Config{ClientID: freshID(), ClientSecret: "s", RevokeURL: revoke.URL, TokenURL: token.URL}
	if err := c.Revoke(ctx, "rt", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ClientCredentials(ctx); err != nil {
		t.Fatal(err)
	}

	a, b := newStyled(t, "header", 401), newStyled(t, "params", 401)
	rs := freshID()
	ca := &Config{ClientID: rs, ClientSecret: "s", IntrospectURL: a.URL}
	cb := &Config{ClientID: rs, ClientSecret: "s", IntrospectURL: b.URL}
	for _, c := range []*Config{ca, cb, ca, cb} {
		if _, err := c.Introspect(ctx, "at", ""); err != nil {
			t.Fatal(err)
		}
	}
	if a.requests() != 2 || b.requests() != 3 {
		t.Errorf("requests %d and %d, want 2 and 3", a.requests(), b.requests())
	}
}

// A 200 with an "error" member is a refusal: nothing is learnt from it.
func TestAuthStyleErrorWith200(t *testing.T) {
	ctx := context.Background()
	s := newStyled(t, "params", 200)
	c := &Config{ClientID: freshID(), ClientSecret: "s", TokenURL: s.URL, RevokeURL: s.URL}
	if _, err := c.ClientCredentials(ctx); err != nil {
		t.Fatal(err)
	}

	for body, code := range map[string]string{
		`{"ok":false,"error":"ratelimited"}`:      "ratelimited",
		`error=bad_verification_code&error_uri=x`: "bad_verification_code",
	} {
		e := answer(t, 200, body)
		id := freshID()
		c = &Config{ClientID: id, ClientSecret: "s", TokenURL: e.URL, RevokeURL: e.URL}
		var oe *Error
		if err := c.Revoke(ctx, "rt", ""); !errors.As(err, &oe) || oe.Code != code || oe.StatusCode != 200 {
			t.Errorf("Revoke: %v", err)
		}
		if _, err := c.ClientCredentials(ctx); !errors.As(err, &oe) || oe.Code != code {
			t.Errorf("ClientCredentials: %v", err)
		}
		if _, ok := styles.Load([2]string{e.URL, id}); ok {
			t.Errorf("%s: a style was remembered", body)
		}
	}
	// A public client has no style to remember.
	p := newStyled(t, "params", 401)
	pc := &Config{ClientID: freshID(), TokenURL: p.URL}
	if _, err := pc.ClientCredentials(ctx); err != nil {
		t.Fatal(err)
	}
	if _, ok := styles.Load([2]string{p.URL, pc.ClientID}); ok {
		t.Error("a style was remembered without a secret")
	}
}

func TestAuthStyleForgotten(t *testing.T) {
	ctx := context.Background()
	for _, status := range []int{400, 401} {
		s := newStyled(t, "header", status)
		c := &Config{ClientID: freshID(), ClientSecret: "s", TokenURL: s.URL}
		for _, want := range []string{"header", "params", "header"} {
			s.set(want)
			if _, err := c.ClientCredentials(ctx); err != nil {
				t.Fatalf("status %d, now %s: %v", status, want, err)
			}
		}
		// What was learnt last is used at once.
		n := s.requests()
		if _, err := c.ClientCredentials(ctx); err != nil || s.requests() != n+1 {
			t.Error(err, s.requests()-n)
		}
	}
}

// A fetch goes on when the caller that started it gives up: a server that
// has rotated the refresh token takes the old one only once. Others wait
// for it no longer than their own context lasts.
func TestSourceFetchOutlivesCaller(t *testing.T) {
	for _, grant := range []string{"refresh_token", "client_credentials"} {
		t.Run(grant, func(t *testing.T) {
			var requests atomic.Int32
			arrived, release := make(chan struct{}, 8), make(chan struct{})
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := requests.Add(1)
				arrived <- struct{}{}
				<-release
				if n > 1 {
					w.WriteHeader(400)
					io.WriteString(w, `{"error":"invalid_grant"}`)
					return
				}
				io.WriteString(w, `{"access_token":"new","expires_in":300,"refresh_token":"rt2"}`)
			}))
			defer s.Close()
			var once sync.Once
			free := func() { once.Do(func() { close(release) }) }
			defer free()

			var left time.Duration
			hc := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
				if d, ok := r.Context().Deadline(); ok {
					left = time.Until(d)
				}
				return http.DefaultTransport.RoundTrip(r)
			})}
			c := &Config{ClientID: "app", TokenURL: s.URL, HTTPClient: hc}
			var src TokenSource
			var saved atomic.Pointer[Token]
			if grant == "refresh_token" {
				rs := c.TokenSource(&Token{AccessToken: "old", RefreshToken: "rt1", Expiry: time.Now()})
				rs.OnRefresh = func(t *Token) { saved.Store(t) }
				src = rs
			} else {
				src = c.ClientCredentialsSource()
			}
			start := func(ctx context.Context) chan error {
				ch := make(chan error, 1)
				go func() {
					_, err := src.Token(ctx)
					ch <- err
				}()
				return ch
			}
			result := func(ch chan error) error {
				select {
				case err := <-ch:
					return err
				case <-time.After(5 * time.Second):
					t.Fatal("Token did not return when its context ended")
					return nil
				}
			}
			ctx, cancel := context.WithCancel(context.Background())
			first := start(ctx)
			<-arrived
			short, cancelShort := context.WithTimeout(context.Background(), 20*time.Millisecond)
			defer cancelShort()
			if err := result(start(short)); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("waiter: %v", err)
			}
			cancel()
			if err := result(first); !errors.Is(err, context.Canceled) {
				t.Fatalf("first caller: %v", err)
			}
			free()
			tok, err := src.Token(context.Background())
			if err != nil || tok.AccessToken != "new" || requests.Load() != 1 {
				t.Fatal(tok, err, requests.Load())
			}
			if grant == "refresh_token" && (saved.Load() == nil || saved.Load().RefreshToken != "rt2") {
				t.Error("OnRefresh did not get the new token")
			}
			if left <= 20*time.Second || left > 30*time.Second {
				t.Errorf("the fetch had %v to run, want 30s", left)
			}
		})
	}
}

// Neither the secret nor a token follows a redirect to another server,
// and a redirected revocation has not happened.
func TestEndpointRedirects(t *testing.T) {
	var elsewhere atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		elsewhere.Add(1)
		io.WriteString(w, `{"access_token":"at"}`)
	}))
	defer other.Close()
	for _, status := range []int{301, 302, 303, 307, 308} {
		s := httptest.NewServer(http.RedirectHandler(other.URL, status))
		c := &Config{ClientID: "app", ClientSecret: "s", TokenURL: s.URL, RevokeURL: s.URL}
		for name, err := range map[string]error{
			"Revoke":  c.Revoke(context.Background(), "rt", ""),
			"Refresh": func() error { _, err := c.Refresh(context.Background(), "rt"); return err }(),
		} {
			var oe *Error
			if !errors.As(err, &oe) || oe.StatusCode != status {
				t.Errorf("%s, %d: %v", name, status, err)
			}
		}
		s.Close()
	}
	if n := elsewhere.Load(); n != 0 {
		t.Errorf("%d requests followed a redirect", n)
	}
}

func TestEmptyState(t *testing.T) {
	u, _ := url.Parse("http://127.0.0.1/cb?code=x")
	if code, err := ParseRedirect(u, "", ""); !errors.Is(err, ErrStateMismatch) {
		t.Errorf("ParseRedirect with no state: %q, %v", code, err)
	}
	if _, err := ParseRedirect(u, "s", ""); !errors.Is(err, ErrStateMismatch) {
		t.Errorf("redirect without state: %v", err)
	}
	if l, err := NewLoopback("", nil); err == nil {
		l.Close()
		t.Error("NewLoopback took an empty state")
	}
}

// The server's words must not pass for a state mismatch, which Wait
// ignores.
func TestLoopbackErrorText(t *testing.T) {
	l, err := NewLoopback("s", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.Get(l.RedirectURL + "?state=s&error=access_denied&error_description=state+mismatch")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err = l.Wait(ctx)
	var oe *Error
	if !errors.As(err, &oe) || oe.Code != "access_denied" {
		t.Fatal(err)
	}
}

func TestAuthorizeLoopbackOptions(t *testing.T) {
	for _, tc := range []struct {
		config string
		opt    *LoopbackOptions
	}{
		{"", &LoopbackOptions{Issuer: "https://as.example"}},
		{"https://other.example", &LoopbackOptions{Issuer: "https://as.example"}},
		{"https://as.example", &LoopbackOptions{}},
	} {
		c := &Config{ClientID: "app", AuthURL: "http://as.example/auth", TokenURL: "http://127.0.0.1:1/token", Issuer: tc.config}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		var prompt string
		_, err := c.AuthorizeLoopback(ctx, func(authURL string) error {
			u, err := url.Parse(authURL)
			if err != nil {
				return err
			}
			q := u.Query()
			prompt = q.Get("prompt")
			res, err := http.Get(q.Get("redirect_uri") + "?code=c&state=" + q.Get("state") + "&iss=https%3A%2F%2Fevil.example")
			if err != nil {
				return err
			}
			res.Body.Close()
			return nil
		}, tc.opt, SetParam("prompt", "login"))
		cancel()
		if err == nil || err.Error() != "oauth2: issuer mismatch in redirect" || prompt != "login" {
			t.Errorf("Config.Issuer %q, options %+v: %v (prompt %q)", tc.config, tc.opt, err, prompt)
		}
	}
}
