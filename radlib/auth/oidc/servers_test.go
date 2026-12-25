package oidc

// Behaviour found while testing against Keycloak 26.8.4 and Dex (the
// module as of December 2026); the answers are copied from them.

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/auth/jose"
	"git.radon.win/radon/radgo/radlib/auth/oauth2"
)

// A key that rotates in just after the key set was fetched is found at
// once: Keycloak makes a realm's RS384 key when a client first asks for
// it, so the first token signed with it used to fail for a minute.
func TestRotationRightAfterFetch(t *testing.T) {
	f := newOP(t)
	rk := NewRemoteKeySet(f.URL+"/jwks", f.Client())
	v := &Verifier{Issuer: f.URL, ClientID: "client", Keys: rk, Algorithms: []string{jose.ES256}}
	if _, err := v.Verify(context.Background(), f.token(t, f.key, nil)); err != nil {
		t.Fatal(err)
	}
	next := newKey("next")
	f.keys.Store(&jose.KeySet{Keys: []*jose.Key{f.key.Public(), next.Public()}})
	if _, err := v.Verify(context.Background(), f.token(t, next, nil)); err != nil {
		t.Fatalf("token signed with the new key: %v", err)
	}
	// That refetch counts: an unknown kid does not cause another.
	later := newKey("later")
	f.keys.Store(&jose.KeySet{Keys: []*jose.Key{next.Public(), later.Public()}})
	if _, err := v.Verify(context.Background(), f.token(t, later, nil)); err == nil {
		t.Fatal("refetched again within MinRefresh")
	}
}

func TestUserInfoAnswers(t *testing.T) {
	var status int
	var challenge, body string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if challenge != "" {
			w.Header().Set("WWW-Authenticate", challenge)
		}
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	defer s.Close()
	p := &Provider{UserInfoEndpoint: s.URL}
	src := oauth2.StaticSource(&oauth2.Token{AccessToken: "junk"})
	for _, tc := range []struct {
		name, challenge, body, desc string
	}{
		{"keycloak", `Bearer realm="test", error="invalid_token", error_description="Token verification failed"`, "", "Token verification failed"},
		{"dex", `Bearer error="invalid_token"`, `{"error":"invalid_token","error_description":"Invalid bearer token."}`, ""},
		{"quoted", `Bearer realm="a \"b\", error=x", error=invalid_token`, "", ""},
	} {
		status, challenge, body = 401, tc.challenge, tc.body
		_, err := p.UserInfo(context.Background(), src, nil)
		var oe *oauth2.Error
		if !errors.As(err, &oe) || oe.Code != "invalid_token" || oe.StatusCode != 401 || oe.Description != tc.desc {
			t.Errorf("%s: %v (%+v)", tc.name, err, oe)
		}
	}
	// Some providers send email_verified as a string.
	status, challenge = 200, ""
	for in, want := range map[string]bool{`true`: true, `false`: false, `"true"`: true, `"false"`: false, `null`: false} {
		body = `{"sub":"u1","email":"a@example.com","email_verified":` + in + `}`
		u, err := p.UserInfo(context.Background(), src, nil)
		if err != nil || u.EmailVerified != want || u.Email != "a@example.com" || u.Subject != "u1" {
			t.Errorf("email_verified %s: %+v %v", in, u, err)
		}
	}
}

func TestNegativeLeeway(t *testing.T) {
	f := newOP(t)
	v := &Verifier{Issuer: f.URL, ClientID: "client", Keys: NewRemoteKeySet(f.URL+"/jwks", f.Client()),
		Algorithms: []string{jose.ES256}, Leeway: -1}
	tok := f.token(t, f.key, nil)
	idt, err := v.Verify(context.Background(), tok)
	if err != nil {
		t.Fatal(err)
	}
	v.Now = func() time.Time { return idt.Expiry.Add(-time.Nanosecond) }
	if _, err := v.Verify(context.Background(), tok); err != nil {
		t.Errorf("just before exp: %v", err)
	}
	v.Now = func() time.Time { return idt.Expiry }
	if _, err := v.Verify(context.Background(), tok); err == nil {
		t.Error("accepted at exp with no leeway")
	}
}

func TestEndSessionNoOptions(t *testing.T) {
	p := &Provider{EndSessionEndpoint: "https://op.example/logout"}
	u, err := p.EndSessionURL(nil)
	if err != nil || u != p.EndSessionEndpoint {
		t.Fatal(u, err)
	}
}
