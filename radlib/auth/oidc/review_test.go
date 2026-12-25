package oidc

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/auth/jose"
)

// A forged kid may delay the discovery of a rotated key by MinRefresh:
// 10 seconds unless set.
func TestMinRefreshDefault(t *testing.T) {
	f := newOP(t)
	rk := NewRemoteKeySet(f.URL+"/jwks", f.Client())
	v := &Verifier{Issuer: f.URL, ClientID: "client", Keys: rk, Algorithms: []string{jose.ES256}}
	ctx := context.Background()
	if _, err := v.Verify(ctx, f.token(t, f.key, nil)); err != nil {
		t.Fatal(err)
	}
	v.Verify(ctx, f.token(t, newKey("forged"), nil))
	next := newKey("next")
	f.keys.Store(&jose.KeySet{Keys: []*jose.Key{next.Public()}})
	ago := func(d time.Duration) {
		rk.mu.Lock()
		defer rk.mu.Unlock()
		rk.limited = time.Now().Add(-d)
	}
	ago(8 * time.Second)
	if _, err := v.Verify(ctx, f.token(t, next, nil)); err == nil {
		t.Fatal("refetched after 8 seconds")
	}
	ago(11 * time.Second)
	if _, err := v.Verify(ctx, f.token(t, next, nil)); err != nil {
		t.Fatalf("after 11 seconds: %v", err)
	}
}

// A negative MinRefresh is no limit, but a provider that fails is not
// asked again for every token.
func TestMinRefreshNegative(t *testing.T) {
	f := newOP(t)
	down, requests := false, 0
	hc := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		requests++
		if down {
			return nil, errors.New("down")
		}
		return f.Client().Transport.RoundTrip(r)
	})}
	rk := NewRemoteKeySet(f.URL+"/jwks", hc)
	rk.MinRefresh = -1
	v := &Verifier{Issuer: f.URL, ClientID: "client", Keys: rk, Algorithms: []string{jose.ES256}}
	ctx := context.Background()
	unknown := func() {
		if _, err := v.Verify(ctx, f.token(t, newKey("forged"), nil)); err == nil {
			t.Fatal("forged token accepted")
		}
	}
	if _, err := v.Verify(ctx, f.token(t, f.key, nil)); err != nil {
		t.Fatal(err)
	}
	unknown()
	unknown()
	if requests != 3 {
		t.Fatalf("%d requests, want 3: no limit", requests)
	}
	down = true
	for range 5 {
		unknown()
	}
	if requests != 4 {
		t.Fatalf("%d requests to a failing provider, want 4", requests)
	}
	rk.mu.Lock()
	rk.limited = time.Now().Add(-11 * time.Second)
	rk.mu.Unlock()
	down = false
	unknown()
	unknown()
	if requests != 6 {
		t.Fatalf("%d requests after it recovered, want 6", requests)
	}
}

func TestAuthorizedParties(t *testing.T) {
	f := newOP(t)
	ctx := context.Background()
	v := &Verifier{Issuer: f.URL, ClientID: "client", Keys: NewRemoteKeySet(f.URL+"/jwks", f.Client()), Algorithms: []string{jose.ES256}}
	app := f.token(t, f.key, map[string]any{"azp": "phone"})
	if _, err := v.Verify(ctx, app); err == nil {
		t.Fatal("another azp accepted by default")
	}
	v.AuthorizedParties = []string{"phone"}
	idt, err := v.Verify(ctx, app)
	if err != nil || idt.AuthorizedParty != "phone" {
		t.Fatal(idt, err)
	}
	for _, claims := range []map[string]any{
		{"azp": "client"},
		{"aud": []string{"client", "api"}, "azp": "phone"},
	} {
		if _, err := v.Verify(ctx, f.token(t, f.key, claims)); err != nil {
			t.Error(claims, err)
		}
	}
	for _, claims := range []map[string]any{
		{"azp": "stranger"},
		{"aud": "phone", "azp": "phone"}, // not for this client
		{"aud": []string{"client", "api"}},
	} {
		if _, err := v.Verify(ctx, f.token(t, f.key, claims)); err == nil {
			t.Error("accepted", claims)
		}
	}
}

// Access tokens and logout tokens are signed with the same keys.
func TestTokenType(t *testing.T) {
	f := newOP(t)
	v := &Verifier{Issuer: f.URL, ClientID: "client", Keys: NewRemoteKeySet(f.URL+"/jwks", f.Client()), Algorithms: []string{jose.ES256}}
	now := time.Now().Unix()
	claims := []byte(`{"iss":"` + f.URL + `","sub":"alice","aud":"client","iat":` + strconv.FormatInt(now, 10) + `,"exp":` + strconv.FormatInt(now+60, 10) + `}`)
	for typ, ok := range map[string]bool{
		"": true, "JWT": true, "id_token+jwt": true,
		"at+jwt": false, "AT+JWT": false, "application/at+jwt": false,
		"logout+jwt": false, "Application/Logout+JWT": false,
	} {
		tok, err := jose.SignCompact(claims, jose.ES256, f.key, &jose.Header{Type: typ})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := v.Verify(context.Background(), tok); (err == nil) != ok {
			t.Errorf("typ %q: %v", typ, err)
		}
	}
}
