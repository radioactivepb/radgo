package oauth2

// What Keycloak 26.8.4 and Dex (the module as of December 2026) answer,
// and behaviour found while testing against them. The answers are
// copied from the servers; long values are shortened.

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// answer is a server that gives the same response to every request.
func answer(t *testing.T, status int, body string) *httptest.Server {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	t.Cleanup(s.Close)
	return s
}

func TestIntrospectionAnswers(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		want       Introspection
	}{
		{"keycloak", `{"exp":1798200432,"iat":1798200132,"jti":"onrtro:0f7811d2","iss":"http://127.0.0.1:18380/realms/test","aud":["conf2","account"],"sub":"79154f84","typ":"Bearer","azp":"public","scope":"openid email profile","email_verified":true,"preferred_username":"alice","client_id":"public","username":"alice","token_type":"Bearer","active":true}`,
			Introspection{Active: true, Scope: "openid email profile", ClientID: "public", Username: "alice", TokenType: "Bearer",
				Expiry: time.Unix(1798200432, 0), IssuedAt: time.Unix(1798200132, 0), Subject: "79154f84",
				Audience: []string{"conf2", "account"}, Issuer: "http://127.0.0.1:18380/realms/test", ID: "onrtro:0f7811d2"}},
		{"dex", `{"active":true,"client_id":"conf2","sub":"CgVjb25mMg","exp":1798200163,"iat":1798200133,"nbf":1798200133,"aud":"conf2","iss":"https://127.0.0.1:18341/dex","token_type":"Bearer","token_use":"access_token","ext":{}}`,
			Introspection{Active: true, ClientID: "conf2", TokenType: "Bearer", Expiry: time.Unix(1798200163, 0),
				IssuedAt: time.Unix(1798200133, 0), NotBefore: time.Unix(1798200133, 0), Subject: "CgVjb25mMg",
				Audience: []string{"conf2"}, Issuer: "https://127.0.0.1:18341/dex"}},
		{"inactive", `{"active":false}`, Introspection{}},
	} {
		s := answer(t, 200, tc.body)
		c := &Config{ClientID: "conf2", ClientSecret: "x", IntrospectURL: s.URL}
		got, err := c.Introspect(context.Background(), "at", "")
		if err != nil {
			t.Fatal(tc.name, err)
		}
		if got.Raw["active"] != tc.want.Active {
			t.Errorf("%s: Raw %v", tc.name, got.Raw)
		}
		got.Raw = nil
		if !reflect.DeepEqual(*got, tc.want) {
			t.Errorf("%s: got %+v\nwant %+v", tc.name, *got, tc.want)
		}
	}
	for _, bad := range []string{`{}`, `{"active":"true"}`, `[]`, `<html>`} {
		s := answer(t, 200, bad)
		c := &Config{ClientID: "c", IntrospectURL: s.URL}
		if in, err := c.Introspect(context.Background(), "at", ""); err == nil {
			t.Errorf("%s: accepted: %+v", bad, in)
		}
	}
}

func TestDeviceAuthAnswers(t *testing.T) {
	for body, every := range map[string]time.Duration{
		`{"device_code":"f3Gk","user_code":"OMCX-WBUB","verification_uri":"http://127.0.0.1:18380/realms/test/device","verification_uri_complete":"http://127.0.0.1:18380/realms/test/device?user_code=OMCX-WBUB","expires_in":120,"interval":1}`: time.Second,
		`{"device_code":"ykva","user_code":"TJJB-CRXX","verification_uri":"https://127.0.0.1:18341/dex/device","verification_uri_complete":"https://127.0.0.1:18341/dex/device?user_code=TJJB-CRXX","expires_in":60,"interval":5}`:                5 * time.Second,
	} {
		s := answer(t, 200, body)
		c := &Config{ClientID: "public", DeviceAuthURL: s.URL}
		da, err := c.DeviceAuth(context.Background())
		if err != nil || da.Interval != every || da.Expiry.IsZero() || da.VerificationURIComplete == "" {
			t.Fatal(da, err)
		}
	}
}

// RFC 8628 section 3.5: a poll that times out is tried again, less often.
func TestDevicePollTimeout(t *testing.T) {
	pollUnit = time.Millisecond
	defer func() { pollUnit = time.Second }()
	var polls atomic.Int32
	release := make(chan struct{})
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if polls.Add(1) == 1 {
			<-release
			return
		}
		io.WriteString(w, `{"access_token":"dev","token_type":"Bearer"}`)
	}))
	defer s.Close()
	defer close(release)
	c := &Config{ClientID: "public", TokenURL: s.URL, HTTPClient: &http.Client{Timeout: 200 * time.Millisecond}}
	tok, err := c.DeviceAccessToken(context.Background(), &DeviceAuth{DeviceCode: "dc", Interval: time.Second})
	if err != nil || tok.AccessToken != "dev" || polls.Load() != 2 {
		t.Fatal(tok, err, polls.Load())
	}
}

// Wait used to close the server while the handler was still sending the
// page, and the browser showed a connection error after a good sign-in.
func TestLoopbackPageArrives(t *testing.T) {
	l, err := NewLoopback("s", nil)
	if err != nil {
		t.Fatal(err)
	}
	h := l.srv.Handler
	l.srv.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(w, r)
		time.Sleep(100 * time.Millisecond) // the handler has not returned
	})
	page := make(chan string, 1)
	go func() {
		res, err := (&http.Client{Transport: &http.Transport{DisableKeepAlives: true}}).Get(l.RedirectURL + "?code=c&state=s")
		if err != nil {
			page <- err.Error()
			return
		}
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		if err != nil {
			page <- err.Error()
			return
		}
		page <- string(b)
	}()
	code, err := l.Wait(context.Background())
	if err != nil || code != "c" {
		t.Fatal(code, err)
	}
	if got := <-page; !strings.Contains(got, "signed in") {
		t.Fatalf("the browser got %q", got)
	}
}

func TestLoopbackIssuer(t *testing.T) {
	c := &Config{ClientID: "app", AuthURL: "http://as.example/auth", TokenURL: "https://as.example/token", Issuer: "https://as.example"}
	_, err := c.AuthorizeLoopback(context.Background(), func(authURL string) error {
		u, err := url.Parse(authURL)
		if err != nil {
			return err
		}
		q := u.Query()
		res, err := http.Get(q.Get("redirect_uri") + "?code=c&state=" + q.Get("state") + "&iss=https%3A%2F%2Fevil.example")
		if err != nil {
			return err
		}
		res.Body.Close()
		return nil
	}, nil)
	if err == nil || !strings.Contains(err.Error(), "issuer mismatch") {
		t.Fatal(err)
	}
	m := &ServerMetadata{Issuer: "https://as.example"}
	if got := m.Config("app", "", "").Issuer; got != m.Issuer {
		t.Fatalf("Config.Issuer = %q", got)
	}
}

// Requests rejected together share one refresh: servers that rotate
// refresh tokens (Keycloak, Dex) need not see one for each of them.
func TestTransportSharedRefresh(t *testing.T) {
	const n = 8
	var refreshes atomic.Int32
	var rejected sync.WaitGroup
	rejected.Add(n)
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		refreshes.Add(1)
		io.WriteString(w, `{"access_token":"new","expires_in":300,"refresh_token":"rt2"}`)
	})
	mux.HandleFunc("/api", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer new" {
			rejected.Done()
			rejected.Wait() // all are out with the old token
			w.Header().Set("WWW-Authenticate", `Bearer realm="test", error="invalid_token", error_description="Token verification failed"`)
			w.WriteHeader(401)
		}
	})
	s := httptest.NewServer(mux)
	defer s.Close()
	c := &Config{ClientID: "app", TokenURL: s.URL + "/token"}
	client := c.Client(context.Background(), &Token{AccessToken: "old", RefreshToken: "rt1"})
	var wg sync.WaitGroup
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := client.Get(s.URL + "/api")
			if err != nil {
				t.Error(err)
				return
			}
			res.Body.Close()
			if res.StatusCode != 200 {
				t.Error(res.Status)
			}
		}()
	}
	wg.Wait()
	if got := refreshes.Load(); got != 1 {
		t.Errorf("%d refreshes, want 1", got)
	}
}

func TestNoRefreshToken(t *testing.T) {
	c := &Config{ClientID: "app", TokenURL: "http://127.0.0.1:1/token"}
	if _, err := c.Refresh(context.Background(), ""); !errors.Is(err, ErrNoRefreshToken) {
		t.Error(err)
	}
	src := c.TokenSource(&Token{AccessToken: "old", Expiry: time.Now().Add(-time.Hour)})
	if _, err := src.Token(context.Background()); !errors.Is(err, ErrNoRefreshToken) {
		t.Error(err)
	}
}

// Config.Client sends API requests through Config.HTTPClient's transport,
// as it says it does; FetchMetadata takes the context's client.
func TestWhichClient(t *testing.T) {
	var seen []string
	hc := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		seen = append(seen, r.URL.Path)
		return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader("")), Header: http.Header{}, Request: r}, nil
	})}
	c := &Config{ClientID: "app", HTTPClient: hc}
	res, err := c.Client(context.Background(), &Token{AccessToken: "a"}).Get("http://api.invalid/me")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	ctx := context.WithValue(context.Background(), HTTPClientKey, hc)
	_, err = FetchMetadata(ctx, nil, "https://op.invalid/realms/x", "openid-configuration")
	// The error is the standard location's, not the fallback's.
	if err == nil || !strings.Contains(err.Error(), "https://op.invalid/realms/x/.well-known/openid-configuration") {
		t.Error(err)
	}
	want := []string{"/me", "/realms/x/.well-known/openid-configuration", "/.well-known/openid-configuration/realms/x"}
	if !reflect.DeepEqual(seen, want) {
		t.Errorf("requests %q", seen)
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
