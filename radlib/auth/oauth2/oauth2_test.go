package oauth2

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// RFC 7636 appendix B.
func TestPKCEVector(t *testing.T) {
	if got := S256Challenge("dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"); got != "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM" {
		t.Fatal(got)
	}
	if v := GenerateVerifier(); len(v) != 43 {
		t.Fatal(v)
	}
}

// fakeServer is a small authorization server.
type fakeServer struct {
	*httptest.Server
	codes      map[string]string // code -> challenge
	refreshes  atomic.Int32
	devicePoll atomic.Int32
	paramsOnly bool
	tokenN     atomic.Int32
}

func newFake(t *testing.T) *fakeServer {
	f := &fakeServer{codes: map[string]string{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("code_challenge_method") != "S256" {
			http.Error(w, "pkce required", 400)
			return
		}
		f.codes["c1"] = q.Get("code_challenge")
		http.Redirect(w, r, q.Get("redirect_uri")+"?code=c1&state="+url.QueryEscape(q.Get("state")), http.StatusFound)
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		id, secret, basic := r.BasicAuth()
		if f.paramsOnly && basic {
			w.WriteHeader(401)
			fmt.Fprint(w, `{"error":"invalid_client"}`)
			return
		}
		if !basic {
			id, secret = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
		} else {
			id, _ = url.QueryUnescape(id)
			secret, _ = url.QueryUnescape(secret)
		}
		if id != "app" || secret != "s:cret" {
			w.WriteHeader(401)
			fmt.Fprint(w, `{"error":"invalid_client"}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		n := f.tokenN.Add(1)
		switch r.PostForm.Get("grant_type") {
		case "authorization_code":
			if S256Challenge(r.PostForm.Get("code_verifier")) != f.codes[r.PostForm.Get("code")] {
				w.WriteHeader(400)
				fmt.Fprint(w, `{"error":"invalid_grant","error_description":"PKCE failed"}`)
				return
			}
			fmt.Fprintf(w, `{"access_token":"at%d","token_type":"bearer","expires_in":3600,"refresh_token":"rt1","scope":"read","custom":7}`, n)
		case "refresh_token":
			f.refreshes.Add(1)
			fmt.Fprintf(w, `{"access_token":"at%d","token_type":"Bearer","expires_in":"3600"}`, n)
		case "client_credentials":
			fmt.Fprintf(w, `{"access_token":"cc%d","expires_in":1}`, n)
		case "urn:ietf:params:oauth:grant-type:device_code":
			switch f.devicePoll.Add(1) {
			case 1:
				w.WriteHeader(400)
				fmt.Fprint(w, `{"error":"authorization_pending"}`)
			case 2:
				w.WriteHeader(400)
				fmt.Fprint(w, `{"error":"slow_down"}`)
			default:
				fmt.Fprint(w, `{"access_token":"dev","token_type":"bearer"}`)
			}
		default:
			w.WriteHeader(400)
			fmt.Fprint(w, `{"error":"unsupported_grant_type"}`)
		}
	})
	mux.HandleFunc("/device", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"device_code":"dc","user_code":"WDJB-MJHT","verification_uri":"https://example.com/device","verification_uri_complete":"https://example.com/device?user_code=WDJB-MJHT","expires_in":1800,"interval":1}`)
	})
	mux.HandleFunc("/revoke", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		if r.PostForm.Get("token") != "rt1" {
			w.WriteHeader(400)
		}
	})
	mux.HandleFunc("/introspect", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"active":true,"scope":"read","sub":"u1","exp":2000000000}`)
	})
	mux.HandleFunc("/api", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer stale" {
			w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
			w.WriteHeader(401)
			return
		}
		fmt.Fprint(w, r.Header.Get("Authorization"))
	})
	mux.HandleFunc("/tenant/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"issuer": f.URL + "/tenant", "token_endpoint": f.URL + "/token", "authorization_endpoint": f.URL + "/authorize"})
	})
	f.Server = httptest.NewServer(mux)
	t.Cleanup(f.Close)
	return f
}

func (f *fakeServer) config() *Config {
	return &Config{ClientID: "app", ClientSecret: "s:cret", AuthURL: f.URL + "/authorize", TokenURL: f.URL + "/token",
		DeviceAuthURL: f.URL + "/device", RevokeURL: f.URL + "/revoke", IntrospectURL: f.URL + "/introspect", Scopes: []string{"read"}}
}

func TestLoopbackFlow(t *testing.T) {
	f := newFake(t)
	cfg := f.config()
	tok, err := cfg.AuthorizeLoopback(context.Background(), func(u string) error {
		// The "browser": follow the redirect to the loopback listener.
		go func() {
			resp, err := http.Get(u)
			if err == nil {
				resp.Body.Close()
			}
		}()
		return nil
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if tok.AccessToken == "" || tok.RefreshToken != "rt1" || tok.Scope != "read" || tok.Type() != "Bearer" || tok.Extra["custom"] != float64(7) {
		t.Fatalf("%+v", tok)
	}
	if time.Until(tok.Expiry) < 59*time.Minute {
		t.Fatal(tok.Expiry)
	}
	// Refresh keeps the refresh token when none comes back.
	nt, err := cfg.Refresh(context.Background(), tok.RefreshToken)
	if err != nil || nt.RefreshToken != "rt1" {
		t.Fatal(nt, err)
	}
	if err := cfg.Revoke(context.Background(), "rt1", "refresh_token"); err != nil {
		t.Fatal(err)
	}
	in, err := cfg.Introspect(context.Background(), "at", "")
	if err != nil || !in.Active || in.Subject != "u1" {
		t.Fatal(in, err)
	}
}

func TestPKCEFailure(t *testing.T) {
	f := newFake(t)
	cfg := f.config()
	f.codes["c1"] = S256Challenge("right")
	_, err := cfg.Exchange(context.Background(), "c1", VerifierOption("wrong"))
	var oe *Error
	if !errors.As(err, &oe) || oe.Code != "invalid_grant" || oe.Description != "PKCE failed" {
		t.Fatal(err)
	}
}

func TestAuthStyleAuto(t *testing.T) {
	f := newFake(t)
	f.paramsOnly = true
	cfg := f.config()
	if _, err := cfg.ClientCredentials(context.Background()); err != nil {
		t.Fatal(err)
	}
	if s, _ := styles.Load([2]string{cfg.TokenURL, cfg.ClientID}); s != AuthStyleParams {
		t.Fatal("style not remembered")
	}
	cfg2 := f.config()
	cfg2.AuthStyle = AuthStyleHeader
	if _, err := cfg2.ClientCredentials(context.Background()); err == nil {
		t.Fatal("header style should fail here")
	}
}

func TestDeviceFlow(t *testing.T) {
	pollUnit = time.Millisecond
	defer func() { pollUnit = time.Second }()
	f := newFake(t)
	cfg := f.config()
	da, err := cfg.DeviceAuth(context.Background())
	if err != nil || da.UserCode != "WDJB-MJHT" || da.Interval != time.Second {
		t.Fatal(da, err)
	}
	tok, err := cfg.DeviceAccessToken(context.Background(), da)
	if err != nil || tok.AccessToken != "dev" || f.devicePoll.Load() != 3 {
		t.Fatal(tok, err, f.devicePoll.Load())
	}
}

func TestTransportRefresh(t *testing.T) {
	f := newFake(t)
	cfg := f.config()
	src := cfg.TokenSource(&Token{AccessToken: "stale", RefreshToken: "rt1"})
	var saved *Token
	src.OnRefresh = func(t *Token) { saved = t }
	c := NewClient(context.Background(), src)
	resp, err := c.Get(f.URL + "/api")
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	buf := make([]byte, 100)
	n, _ := resp.Body.Read(buf)
	b.Write(buf[:n])
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.HasPrefix(b.String(), "Bearer at") || saved == nil {
		t.Fatalf("%d %q", resp.StatusCode, b.String())
	}
	// Expired tokens refresh before the request.
	src2 := cfg.TokenSource(&Token{AccessToken: "old", RefreshToken: "rt1", Expiry: time.Now().Add(-time.Minute)})
	tk, err := src2.Token(context.Background())
	if err != nil || tk.AccessToken == "old" {
		t.Fatal(tk, err)
	}
	// Client credentials source fetches again once expired.
	cc := cfg.ClientCredentialsSource()
	a, _ := cc.Token(context.Background())
	b2, _ := cc.Token(context.Background())
	if a.AccessToken == b2.AccessToken {
		t.Fatal("1-second token was reused inside the expiry margin")
	}
}

func TestRedirectChecks(t *testing.T) {
	u, _ := url.Parse("http://127.0.0.1/cb?code=x&state=s&iss=https%3A%2F%2Fevil")
	if _, err := ParseRedirect(u, "other", ""); err == nil {
		t.Fatal("state mismatch accepted")
	}
	if _, err := ParseRedirect(u, "s", "https://good"); err == nil {
		t.Fatal("iss mismatch accepted")
	}
	u, _ = url.Parse("http://127.0.0.1/cb?error=access_denied&state=s")
	var oe *Error
	if _, err := ParseRedirect(u, "s", ""); !errors.As(err, &oe) || oe.Code != "access_denied" {
		t.Fatal(err)
	}
}

func TestMetadata(t *testing.T) {
	f := newFake(t)
	m, err := FetchMetadata(context.Background(), nil, f.URL+"/tenant", "openid-configuration")
	if err != nil || m.TokenEndpoint != f.URL+"/token" {
		t.Fatal(m, err)
	}
	cfg := m.Config("app", "s:cret", "", "read")
	if cfg.TokenURL != f.URL+"/token" {
		t.Fatal(cfg)
	}
	if _, err := FetchMetadata(context.Background(), nil, f.URL+"/tenant/", "openid-configuration"); err == nil {
		t.Fatal("issuer mismatch accepted")
	}
	if _, err := FetchMetadata(context.Background(), nil, "http://example.com", "openid-configuration"); err == nil {
		t.Fatal("plain http issuer accepted")
	}
}

// TestTransportRedirectHost checks that the token goes only to the host the
// request was made to: a redirect to another host, port or scheme gets no
// token, and neither does a later hop back to the first host.
func TestTransportRedirectHost(t *testing.T) {
	var mu sync.Mutex
	got := map[string]string{}
	record := func(name string, r *http.Request) {
		mu.Lock()
		got[name] = r.Header.Get("Authorization")
		mu.Unlock()
	}
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		record("other"+r.URL.Path, r)
		if r.URL.Path == "/back" {
			http.Redirect(w, r, r.URL.Query().Get("to"), http.StatusFound)
		}
	}))
	defer other.Close()
	var self *httptest.Server
	self = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		record("self"+r.URL.Path, r)
		switch r.URL.Path {
		case "/same":
			http.Redirect(w, r, "/final", http.StatusFound)
		case "/cross":
			http.Redirect(w, r, other.URL+"/x", http.StatusFound)
		case "/bounce":
			http.Redirect(w, r, other.URL+"/back?to="+url.QueryEscape(self.URL+"/end"), http.StatusFound)
		}
	}))
	defer self.Close()

	c := NewClient(context.Background(), StaticSource(&Token{AccessToken: "secret"}))
	for _, p := range []string{"/same", "/cross", "/bounce"} {
		resp, err := c.Get(self.URL + p)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
	}
	want := map[string]string{
		"self/same":   "Bearer secret",
		"self/final":  "Bearer secret",
		"self/cross":  "Bearer secret",
		"other/x":     "",
		"self/bounce": "Bearer secret",
		"other/back":  "",
		"self/end":    "",
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: Authorization %q, want %q", k, got[k], v)
		}
	}
	// The request the caller built is not changed.
	req, _ := http.NewRequest("GET", self.URL+"/same", nil)
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if req.Header.Get("Authorization") != "" {
		t.Fatal("Transport changed the caller's request")
	}
}

func TestSameOrigin(t *testing.T) {
	cases := []struct {
		a, b string
		same bool
	}{
		{"https://api.example.com/a", "https://API.example.com:443/b", true},
		{"http://h:80/", "http://h/", true},
		{"https://h/", "http://h/", false},
		{"http://h/", "https://h/", false},
		{"https://h:8443/", "https://h/", false},
		{"https://example.com/", "https://sub.example.com/", false},
		{"https://[::1]:443/", "https://[::1]/", true},
	}
	for _, c := range cases {
		a, _ := url.Parse(c.a)
		b, _ := url.Parse(c.b)
		if got := sameOrigin(a, b); got != c.same {
			t.Errorf("sameOrigin(%s, %s) = %v", c.a, c.b, got)
		}
	}
}
