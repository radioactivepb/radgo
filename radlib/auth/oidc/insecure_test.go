package oidc

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/auth/oauth2"
	"git.radon.win/radon/radgo/radlib/internal/securehttp"
)

// The access token and what the provider's keys are found by do not go over
// plain http, whether the metadata or a redirect says so.
func TestInsecure(t *testing.T) {
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer ok" {
			fmt.Fprint(w, `{"sub":"x"}`)
			return
		}
		t.Errorf("plain http request for %s, Authorization %q", r.URL, r.Header.Get("Authorization"))
	}))
	defer plain.Close()
	secure := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://"+r.Host+r.URL.Path, http.StatusFound)
	}))
	defer secure.Close()
	tr := secure.Client().Transport.(*http.Transport).Clone()
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		s := plain
		if strings.HasSuffix(addr, ":443") {
			s = secure
		}
		return new(net.Dialer).DialContext(ctx, network, s.Listener.Addr().String())
	}
	client := &http.Client{Transport: tr}
	ctx := context.WithValue(context.Background(), oauth2.HTTPClientKey, client)

	if _, err := Discover(ctx, "https://example.com"); !errors.Is(err, securehttp.ErrDowngrade) {
		t.Errorf("Discover = %v", err)
	}
	if _, _, err := NewRemoteKeySet("https://example.com/jwks", client).download(ctx); !errors.Is(err, securehttp.ErrDowngrade) {
		t.Errorf("JWKS = %v", err)
	}
	p := &Provider{UserInfoEndpoint: "https://example.com/userinfo", client: client}
	if _, err := p.UserInfo(ctx, oauth2.StaticSource(&oauth2.Token{AccessToken: "secret"}), nil); !errors.Is(err, securehttp.ErrDowngrade) {
		t.Errorf("UserInfo after a redirect = %v", err)
	}
	p.UserInfoEndpoint = "http://example.com/userinfo"
	if _, err := p.UserInfo(ctx, oauth2.StaticSource(&oauth2.Token{AccessToken: "secret"}), nil); !errors.Is(err, oauth2.ErrInsecureAuth) {
		t.Errorf("UserInfo = %v", err)
	}
	p.AllowInsecureAuth = true
	if u, err := p.UserInfo(ctx, oauth2.StaticSource(&oauth2.Token{AccessToken: "ok"}), nil); err != nil || u.Subject != "x" {
		t.Errorf("UserInfo, allowed = %v, %v", u, err)
	}
	if !p.OAuth2Config("id", "", "").AllowInsecureAuth {
		t.Error("OAuth2Config without AllowInsecureAuth")
	}
}
