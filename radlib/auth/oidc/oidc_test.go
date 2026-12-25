package oidc

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/auth/jose"
	"git.radon.win/radon/radgo/radlib/auth/oauth2"
)

// OpenID Connect Core 1.0 appendix A.3 and A.4.
func TestHalfHashSpec(t *testing.T) {
	if h, _ := HalfHash("RS256", "jHkWEdUXMU1BwAsC4vtUsZwnNvTIxEl0z9K3vx5KF0Y"); h != "77QmUPtjPfzWtF2AnpK9RQ" {
		t.Fatal(h)
	}
	if h, _ := HalfHash("RS256", "Qcb0Orv1zh30vL1MPRsbm-diHiMwcLyZvn1arpZv-Jxf_11jnpEX3Tgfvk"); h != "LDktKdoQak3Pk0cnXxCltA" {
		t.Fatal(h)
	}
}

type fakeOP struct {
	*httptest.Server
	key      *jose.Key
	jwksHits atomic.Int32
	keys     atomic.Pointer[jose.KeySet]
}

func newOP(t *testing.T) *fakeOP {
	f := &fakeOP{}
	f.key = newKey("k1")
	f.keys.Store(&jose.KeySet{Keys: []*jose.Key{f.key.Public()}})
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"issuer": f.URL, "authorization_endpoint": f.URL + "/auth", "token_endpoint": f.URL + "/token",
			"jwks_uri": f.URL + "/jwks", "userinfo_endpoint": f.URL + "/userinfo", "end_session_endpoint": f.URL + "/logout",
			"id_token_signing_alg_values_supported": []string{"ES256", "HS256", "none"},
		})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, r *http.Request) {
		f.jwksHits.Add(1)
		w.Header().Set("Cache-Control", "public, max-age=3600")
		json.NewEncoder(w).Encode(f.keys.Load())
	})
	mux.HandleFunc("/userinfo", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer at" {
			w.WriteHeader(401)
			return
		}
		fmt.Fprint(w, `{"sub":"alice","email":"alice@example.com","email_verified":true,"locale":"en"}`)
	})
	f.Server = httptest.NewServer(mux)
	t.Cleanup(f.Close)
	return f
}

func newKey(kid string) *jose.Key {
	p, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	k, _ := jose.NewKey(p)
	k.KeyID = kid
	return k
}

func (f *fakeOP) token(t *testing.T, key *jose.Key, claims map[string]any) string {
	c := map[string]any{"iss": f.URL, "sub": "alice", "aud": "client", "exp": time.Now().Add(time.Hour).Unix(), "iat": time.Now().Unix(), "nonce": "n1"}
	for k, v := range claims {
		if v == nil {
			delete(c, k)
		} else {
			c[k] = v
		}
	}
	b, _ := json.Marshal(c)
	tok, err := jose.SignCompact(b, jose.ES256, key, &jose.Header{Type: "JWT"})
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func TestVerify(t *testing.T) {
	f := newOP(t)
	ctx := context.Background()
	p, err := Discover(ctx, f.URL)
	if err != nil {
		t.Fatal(err)
	}
	if p.UserInfoEndpoint != f.URL+"/userinfo" || p.TokenEndpoint != f.URL+"/token" {
		t.Fatalf("%+v", p)
	}
	v := p.Verifier("client")
	if strings.Join(v.Algorithms, ",") != "ES256" {
		t.Fatal(v.Algorithms) // HS256 and none dropped
	}
	at := "jHkWEdUXMU1BwAsC4vtUsZwnNvTIxEl0z9K3vx5KF0Y"
	ah, _ := HalfHash("ES256", at)
	idt, err := v.Verify(ctx, f.token(t, f.key, map[string]any{"at_hash": ah, "email": "a@example.com"}))
	if err != nil {
		t.Fatal(err)
	}
	if err := idt.VerifyNonce("n1"); err != nil {
		t.Fatal(err)
	}
	if err := idt.VerifyNonce("n2"); err == nil {
		t.Fatal("wrong nonce accepted")
	}
	if err := idt.VerifyAccessToken(at); err != nil {
		t.Fatal(err)
	}
	if err := idt.VerifyAccessToken("other"); err == nil {
		t.Fatal("wrong access token accepted")
	}
	var extra struct{ Email string }
	idt.Claims(&extra)
	if extra.Email != "a@example.com" {
		t.Fatal(extra)
	}
	for name, claims := range map[string]map[string]any{
		"issuer":       {"iss": "https://evil"},
		"audience":     {"aud": "other"},
		"azp":          {"aud": []string{"client", "other"}, "azp": "other"},
		"multi no azp": {"aud": []string{"client", "other"}},
		"expired":      {"exp": time.Now().Add(-time.Hour).Unix()},
		"future iat":   {"iat": time.Now().Add(time.Hour).Unix()},
		"no exp":       {"exp": nil},
		"no sub":       {"sub": nil},
	} {
		if _, err := v.Verify(ctx, f.token(t, f.key, claims)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := v.Verify(ctx, f.token(t, f.key, map[string]any{"aud": []string{"client", "other"}, "azp": "client"})); err != nil {
		t.Fatal(err)
	}
	// max_age
	v2 := *v
	v2.MaxAge = time.Minute
	if _, err := v2.Verify(ctx, f.token(t, f.key, nil)); err == nil {
		t.Fatal("missing auth_time accepted")
	}
	if _, err := v2.Verify(ctx, f.token(t, f.key, map[string]any{"auth_time": time.Now().Add(-time.Hour).Unix()})); err == nil {
		t.Fatal("old auth_time accepted")
	}
	// A key from someone else.
	if _, err := v.Verify(ctx, f.token(t, newKey("k1"), nil)); err == nil {
		t.Fatal("foreign key accepted")
	}
}

func TestKeyRotation(t *testing.T) {
	f := newOP(t)
	ctx := context.Background()
	p, err := Discover(ctx, f.URL)
	if err != nil {
		t.Fatal(err)
	}
	p.Keys.MinRefresh = time.Millisecond
	v := p.Verifier("client")
	if _, err := v.Verify(ctx, f.token(t, f.key, nil)); err != nil {
		t.Fatal(err)
	}
	if f.jwksHits.Load() != 1 {
		t.Fatal(f.jwksHits.Load())
	}
	// Cached: no new fetch.
	v.Verify(ctx, f.token(t, f.key, nil))
	if f.jwksHits.Load() != 1 {
		t.Fatal("refetched a cached set")
	}
	// The provider rotates to k2.
	k2 := newKey("k2")
	f.keys.Store(&jose.KeySet{Keys: []*jose.Key{k2.Public()}})
	time.Sleep(2 * time.Millisecond)
	if _, err := v.Verify(ctx, f.token(t, k2, nil)); err != nil {
		t.Fatal(err)
	}
	if f.jwksHits.Load() != 2 {
		t.Fatal(f.jwksHits.Load())
	}
	// Unknown kids refetch at most once per MinRefresh.
	p.Keys.MinRefresh = time.Hour
	for i := 0; i < 5; i++ {
		v.Verify(ctx, f.token(t, newKey("forged"), nil))
	}
	if f.jwksHits.Load() != 2 {
		t.Fatalf("forged kids caused %d fetches", f.jwksHits.Load())
	}
}

func TestUserInfoLogout(t *testing.T) {
	f := newOP(t)
	ctx := context.Background()
	p, _ := Discover(ctx, f.URL)
	idt, err := p.Verifier("client").Verify(ctx, f.token(t, f.key, nil))
	if err != nil {
		t.Fatal(err)
	}
	u, err := p.UserInfo(ctx, oauth2.StaticSource(&oauth2.Token{AccessToken: "at"}), idt)
	if err != nil || u.Email != "alice@example.com" || !u.EmailVerified {
		t.Fatal(u, err)
	}
	var m map[string]any
	u.Claims(&m)
	if m["locale"] != "en" {
		t.Fatal(m)
	}
	idt.Subject = "mallory"
	if _, err := p.UserInfo(ctx, oauth2.StaticSource(&oauth2.Token{AccessToken: "at"}), idt); err == nil {
		t.Fatal("sub mismatch accepted")
	}
	lu, err := p.EndSessionURL(&EndSessionOptions{IDTokenHint: "tok", PostLogoutRedirectURL: "https://app/bye", State: "s"})
	if err != nil || !strings.HasPrefix(lu, f.URL+"/logout?") || !strings.Contains(lu, "id_token_hint=tok") {
		t.Fatal(lu, err)
	}
}

func TestVerifierNeedsIssuerAndClient(t *testing.T) {
	f := newOP(t)
	set := StaticKeySet(&jose.KeySet{Keys: []*jose.Key{f.key.Public()}})
	// A token with no iss and an empty aud must not pass a Verifier whose
	// Issuer and ClientID were left empty.
	tok := f.token(t, f.key, map[string]any{"iss": nil, "aud": ""})
	v := &Verifier{Keys: set, Algorithms: []string{jose.ES256}}
	if _, err := v.Verify(context.Background(), tok); err == nil {
		t.Fatal("Verifier without Issuer and ClientID accepted a token")
	}
}

func TestVerifyRejectsJSONSerialization(t *testing.T) {
	f := newOP(t)
	set := StaticKeySet(&jose.KeySet{Keys: []*jose.Key{f.key.Public()}})
	v := &Verifier{Issuer: f.URL, ClientID: "client", Keys: set, Algorithms: []string{jose.ES256}}
	// JSON serialization with no protected header and two dots in a value.
	j, err := jose.Sign([]byte(`{"iss":"x","sub":"a","aud":"client"}`), nil,
		jose.Signer{Algorithm: jose.ES256, Key: f.key})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(j)
	in := strings.Replace(string(b), "{", `{"x":"a.b.c",`, 1)
	if _, err := v.Verify(context.Background(), in); err == nil || !strings.Contains(err.Error(), "compact") {
		t.Fatalf("err %v", err)
	}
}

// While the provider is down, verification keeps using the cached keys
// and does not try the network again for every token.
func TestJWKSBackoffWhenDown(t *testing.T) {
	f := newOP(t)
	rk := NewRemoteKeySet(f.URL+"/jwks", f.Client())
	rk.MaxAge = time.Minute
	v := &Verifier{Issuer: f.URL, ClientID: "client", Keys: rk, Algorithms: []string{jose.ES256}}
	tok := f.token(t, f.key, nil)
	if _, err := v.Verify(context.Background(), tok); err != nil {
		t.Fatal(err)
	}
	var tries atomic.Int32
	rk.Client = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		tries.Add(1)
		return nil, fmt.Errorf("provider down")
	})}
	rk.mu.Lock()
	rk.expires = time.Now().Add(-time.Second) // cache has gone stale
	rk.limited = time.Now().Add(-time.Hour)
	rk.mu.Unlock()
	other := f.token(t, newKey("unknown"), nil)
	for i := 0; i < 20; i++ {
		if _, err := v.Verify(context.Background(), tok); err != nil {
			t.Fatal(err)
		}
		if _, err := v.Verify(context.Background(), other); err == nil {
			t.Fatal("token from an unknown key verified")
		}
	}
	if n := tries.Load(); n > 2 {
		t.Fatalf("%d fetch attempts while the provider was down", n)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDiscoverIgnoresKeysMember(t *testing.T) {
	mux := http.NewServeMux()
	var srv *httptest.Server
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"issuer": srv.URL, "jwks_uri": srv.URL + "/jwks", "keys": []int{1, 2}})
	})
	srv = httptest.NewServer(mux)
	defer srv.Close()
	p, err := Discover(context.Background(), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if p.Keys == nil || p.Keys.URL != srv.URL+"/jwks" {
		t.Fatalf("keys %+v", p.Keys)
	}
}

// encoding/json matches claim names case-insensitively; Verify must not
// let a differently-cased name shadow a registered claim, nor accept
// duplicate names.
func TestVerifyRejectsAmbiguousClaimNames(t *testing.T) {
	f := newOP(t)
	ctx := context.Background()
	p, err := Discover(ctx, f.URL)
	if err != nil {
		t.Fatal(err)
	}
	v := p.Verifier("client")
	now := time.Now()
	good := fmt.Sprintf(`"iss":%q,"sub":"alice","aud":"client","exp":%d,"iat":%d,"nonce":"n1"`, f.URL, now.Add(time.Hour).Unix(), now.Unix())
	sign := func(body string) string {
		tok, err := jose.SignCompact([]byte("{"+body+"}"), jose.ES256, f.key, &jose.Header{Type: "JWT"})
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	if _, err := v.Verify(ctx, sign(good)); err != nil {
		t.Fatal(err)
	}
	past := now.Add(-time.Hour).Unix()
	for name, body := range map[string]string{
		"EXP overrides":   fmt.Sprintf(`"iss":%q,"sub":"alice","aud":"client","exp":%d,"iat":%d,"EXP":%d`, f.URL, past, now.Unix(), now.Add(time.Hour).Unix()),
		"NONCE overrides": good + `,"NONCE":"attacker"`,
		"Aud overrides":   good + `,"Aud":"other"`,
		"Sub case":        good + `,"SUB":"mallory"`,
		"nonce twice":     good + `,"nonce":"x","NONCE":"y"`,
		"duplicate":       good + `,"sub":"bob"`,
		"long s sub":      good + `,"\u017fub":"mallory"`,
		"long s iss":      good + `,"i\u017fs":"https://evil"`,
		"at_hash twice":   good + `,"at_hash":"a","AT_HASH":"b"`,
		"kelvin pair":     good + `,"kid":"a","\u212aid":"b"`, // U+212A folds to k
		"unknown folded":  good + `,"email":"a","Email":"b"`,
	} {
		if _, err := v.Verify(ctx, sign(body)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// Other claim names still pass.
	if _, err := v.Verify(ctx, sign(good+`,"email":"a","Name":"b"`)); err != nil {
		t.Fatal(err)
	}
}

// An iat (or auth_time) past year 9999 used to overflow on conversion and
// on adding the leeway, so a token "issued" 292 billion years from now
// passed the issued-in-the-future check. Dates outside years 1 to 9999
// are refused, as auth/jwt refuses them.
func TestVerifyRejectsOutOfRangeDates(t *testing.T) {
	f := newOP(t)
	ctx := context.Background()
	v := &Verifier{Issuer: f.URL, ClientID: "client", Algorithms: []string{jose.ES256},
		Keys: StaticKeySet(&jose.KeySet{Keys: []*jose.Key{f.key.Public()}})}
	for name, claims := range map[string]map[string]any{
		"iat 9.3e18":        {"iat": 9.3e18},
		"iat max int64":     {"iat": json.Number("9223372036854775807")},
		"iat year 10000":    {"iat": int64(253402300800)},
		"exp 1e300":         {"exp": 1e300},
		"exp -1e300":        {"exp": -1e300},
		"auth_time 9.3e18":  {"auth_time": 9.3e18},
		"auth_time -9.3e18": {"auth_time": -9.3e18},
	} {
		if _, err := v.Verify(ctx, f.token(t, f.key, claims)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := v.Verify(ctx, f.token(t, f.key, map[string]any{"exp": int64(253402300799)})); err != nil {
		t.Fatalf("exp in year 9999: %v", err)
	}
}

// TestVerifyCancelStopsKeyFetch is issue #200: Verify passes its ctx to
// the key function, so cancelling it returns at once while the provider
// never answers. (Since #207 the fetch itself runs on, detached, until
// its own timeout.)
func TestVerifyCancelStopsKeyFetch(t *testing.T) {
	entered := make(chan struct{})
	stop := make(chan struct{})
	var once sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		once.Do(func() { close(entered) })
		select { // never answers
		case <-r.Context().Done():
		case <-stop:
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(stop) }) // runs first, so Close does not wait for the fetch
	issuer := "https://op.example"
	key := newKey("k1")
	f := &fakeOP{Server: &httptest.Server{URL: issuer}}
	tok := f.token(t, key, nil)
	v := &Verifier{Issuer: issuer, ClientID: "client", Algorithms: []string{jose.ES256}, Keys: NewRemoteKeySet(srv.URL, srv.Client())}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		<-entered
		cancel()
	}()
	idt, err := v.Verify(ctx, tok)
	if !errors.Is(err, context.Canceled) || idt != nil {
		t.Fatalf("Verify = %v, %v; want an error wrapping context.Canceled", idt, err)
	}
}

// TestVerifyNoKidCapsCandidateKeys is issue #200: a token without a kid
// is checked against every ES256 key in the set, at most
// jose.DefaultMaxCandidateKeys of them.
func TestVerifyNoKidCapsCandidateKeys(t *testing.T) {
	issuer := "https://op.example"
	f := &fakeOP{Server: &httptest.Server{URL: issuer}}
	set := func(n int) (*jose.KeySet, *jose.Key) {
		s := &jose.KeySet{}
		var last *jose.Key
		for i := 0; i < n; i++ {
			last = newKey("")
			s.Keys = append(s.Keys, last.Public())
		}
		return s, last
	}
	verifier := func(s *jose.KeySet) *Verifier {
		return &Verifier{Issuer: issuer, ClientID: "client", Algorithms: []string{jose.ES256}, Keys: StaticKeySet(s)}
	}
	ctx := context.Background()

	s, last := set(jose.DefaultMaxCandidateKeys)
	if _, err := verifier(s).Verify(ctx, f.token(t, last, nil)); err != nil {
		t.Fatalf("%d keys, no kid: %v", jose.DefaultMaxCandidateKeys, err)
	}
	s, last = set(jose.DefaultMaxCandidateKeys + 1)
	_, err := verifier(s).Verify(ctx, f.token(t, last, nil))
	if !errors.Is(err, jose.ErrTooLarge) || !strings.Contains(err.Error(), "no \"kid\"") {
		t.Fatalf("%d keys, no kid: err = %v, want jose.ErrTooLarge", jose.DefaultMaxCandidateKeys+1, err)
	}
}

// slowJWKS is a JWKS endpoint whose requests block until release is
// closed (or the request's ctx is done), so tests can hold a fetch in
// flight.
type slowJWKS struct {
	*httptest.Server
	keys    atomic.Pointer[jose.KeySet]
	hits    atomic.Int32
	entered chan struct{} // gets a value as each request starts
	release chan struct{}
	block   atomic.Bool
	// releaseOnce closes release; safe to call more than once.
	releaseOnce func()
}

func newSlowJWKS(t *testing.T, keys *jose.KeySet) *slowJWKS {
	s := &slowJWKS{entered: make(chan struct{}, 64), release: make(chan struct{})}
	s.keys.Store(keys)
	s.block.Store(true)
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.hits.Add(1)
		s.entered <- struct{}{}
		if s.block.Load() {
			select {
			case <-s.release:
			case <-r.Context().Done():
				return
			}
		}
		w.Header().Set("Cache-Control", "max-age=3600")
		json.NewEncoder(w).Encode(s.keys.Load())
	}))
	var once sync.Once
	s.releaseOnce = func() { once.Do(func() { close(s.release) }) }
	t.Cleanup(func() {
		s.releaseOnce()
		s.Close()
	})
	return s
}

// waitForJoined waits until n callers have joined rk's in-flight fetch.
func waitForJoined(t *testing.T, rk *RemoteKeySet, n int) {
	t.Helper()
	for {
		rk.mu.Lock()
		got := 0
		if rk.fetching != nil {
			got = rk.fetching.joined
		}
		rk.mu.Unlock()
		if got >= n {
			return
		}
		time.Sleep(time.Millisecond)
	}
}

// waitForFetchDone waits until rk has no fetch in flight.
func waitForFetchDone(t *testing.T, rk *RemoteKeySet) {
	t.Helper()
	for {
		rk.mu.Lock()
		busy := rk.fetching != nil
		rk.mu.Unlock()
		if !busy {
			return
		}
		time.Sleep(time.Millisecond)
	}
}

// TestKeySetWaitHonoursContext is issue #207: a Verify whose ctx is done
// stops waiting for a JWKS fetch instead of blocking until it ends.
func TestKeySetWaitHonoursContext(t *testing.T) {
	issuer := "https://op.example"
	key := newKey("k1")
	srv := newSlowJWKS(t, &jose.KeySet{Keys: []*jose.Key{key.Public()}})
	rk := NewRemoteKeySet(srv.URL, srv.Client())
	f := &fakeOP{Server: &httptest.Server{URL: issuer}}
	tok := f.token(t, key, nil)
	v := &Verifier{Issuer: issuer, ClientID: "client", Algorithms: []string{jose.ES256}, Keys: rk}

	// The first caller has no deadline and its fetch hangs.
	first := make(chan error, 1)
	go func() {
		_, err := v.Verify(context.Background(), tok)
		first <- err
	}()
	<-srv.entered

	ctx, cancel := context.WithCancel(context.Background())
	second := make(chan error, 1)
	go func() {
		_, err := v.Verify(ctx, tok)
		second <- err
	}()
	waitForJoined(t, rk, 2)
	cancel()
	if err := <-second; !errors.Is(err, context.Canceled) {
		t.Fatalf("waiting Verify = %v, want an error wrapping context.Canceled", err)
	}
	select {
	case err := <-first:
		t.Fatalf("first Verify returned (%v) before its fetch was released", err)
	default:
	}
	srv.releaseOnce()
	if err := <-first; err != nil {
		t.Fatalf("first Verify: %v", err)
	}
	if n := srv.hits.Load(); n != 1 {
		t.Fatalf("%d JWKS requests, want 1", n)
	}
	// A caller whose ctx is already done still gets cached keys.
	if _, err := rk.KeySet(ctx); err != nil {
		t.Fatalf("cached KeySet with a done ctx: %v", err)
	}
}

// TestExpiredCacheRefreshesDetached is issue #207 after review: with an
// expired cache, KeySet returns the old keys at once, even to a caller
// whose ctx is already done, and the refresh it starts runs detached
// and caches the provider's new keys. A token with the new kid waits for
// that refresh.
func TestExpiredCacheRefreshesDetached(t *testing.T) {
	issuer := "https://op.example"
	oldKey, newK := newKey("old"), newKey("new")
	srv := newSlowJWKS(t, &jose.KeySet{Keys: []*jose.Key{oldKey.Public()}})
	srv.block.Store(false)
	rk := NewRemoteKeySet(srv.URL, srv.Client())
	rk.MinRefresh = time.Hour
	f := &fakeOP{Server: &httptest.Server{URL: issuer}}
	v := &Verifier{Issuer: issuer, ClientID: "client", Algorithms: []string{jose.ES256}, Keys: rk}
	if _, err := v.Verify(context.Background(), f.token(t, oldKey, nil)); err != nil {
		t.Fatal(err)
	}
	<-srv.entered

	// The cache goes stale and the provider rotates its key.
	rk.mu.Lock()
	rk.expires = time.Now().Add(-time.Second)
	rk.mu.Unlock()
	srv.keys.Store(&jose.KeySet{Keys: []*jose.Key{newK.Public()}})
	srv.block.Store(true)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	set, err := rk.KeySet(ctx)
	if err != nil || set == nil || len(set.LookupKeyID("old")) != 1 {
		t.Fatalf("KeySet on an expired cache with a done ctx = %v, %v; want the old keys", set, err)
	}
	<-srv.entered // the refresh started regardless

	verified := make(chan error, 1)
	go func() {
		_, err := v.Verify(context.Background(), f.token(t, newK, nil))
		verified <- err
	}()
	waitForJoined(t, rk, 1)
	srv.releaseOnce()
	if err := <-verified; err != nil {
		t.Fatalf("Verify with the rotated key: %v", err)
	}
	if h := srv.hits.Load(); h != 2 {
		t.Fatalf("%d JWKS requests, want 2", h)
	}
}

// TestWaiterGetsResultOfCancelledCallersFetch is issue #207 after
// review: the caller that started a fetch giving up does not end the
// fetch; the other callers get its result and no second request is made.
func TestWaiterGetsResultOfCancelledCallersFetch(t *testing.T) {
	key := newKey("k1")
	srv := newSlowJWKS(t, &jose.KeySet{Keys: []*jose.Key{key.Public()}})
	rk := NewRemoteKeySet(srv.URL, srv.Client())

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	leader := make(chan error, 1)
	go func() {
		_, err := rk.KeySet(ctx)
		leader <- err
	}()
	<-srv.entered
	type result struct {
		set *jose.KeySet
		err error
	}
	waiter := make(chan result, 1)
	go func() {
		set, err := rk.KeySet(context.Background())
		waiter <- result{set, err}
	}()
	waitForJoined(t, rk, 2)
	cancel()
	if err := <-leader; !errors.Is(err, context.Canceled) {
		t.Fatalf("leader = %v, want an error wrapping context.Canceled", err)
	}
	srv.releaseOnce()
	r := <-waiter
	if r.err != nil || r.set == nil || len(r.set.LookupKeyID("k1")) != 1 {
		t.Fatalf("waiter = %v, %v; want the keys", r.set, r.err)
	}
	if n := srv.hits.Load(); n != 1 {
		t.Fatalf("%d JWKS requests, want 1", n)
	}
}

// TestForgedKidDisconnectingCallersBackoff is the blocker from the #207
// review: callers that send a token with an unknown kid and disconnect
// at once must not get around MinRefresh. All of them share one fetch,
// and once it ends the back-off holds.
func TestForgedKidDisconnectingCallersBackoff(t *testing.T) {
	issuer := "https://op.example"
	good := newKey("k1")
	srv := newSlowJWKS(t, &jose.KeySet{Keys: []*jose.Key{good.Public()}})
	srv.block.Store(false)
	rk := NewRemoteKeySet(srv.URL, srv.Client())
	v := &Verifier{Issuer: issuer, ClientID: "client", Algorithms: []string{jose.ES256}, Keys: rk}
	f := &fakeOP{Server: &httptest.Server{URL: issuer}}
	if _, err := v.Verify(context.Background(), f.token(t, good, nil)); err != nil {
		t.Fatal(err)
	}
	<-srv.entered
	rk.mu.Lock()
	rk.limited = time.Now().Add(-2 * time.Minute) // past MinRefresh; cache still fresh
	rk.mu.Unlock()
	srv.block.Store(true)
	forged := f.token(t, newKey("attacker"), nil)

	const n = 20
	disconnect := func(i int, inFlight bool) {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			_, err := v.Verify(ctx, forged)
			done <- err
		}()
		for inFlight {
			// Wait until this caller has joined the hanging refetch,
			// failing at once if it started a request of its own.
			if h := srv.hits.Load(); h > 2 {
				t.Fatalf("forged token %d started JWKS request %d while a refetch was in flight", i, h)
			}
			rk.mu.Lock()
			joined := rk.fetching != nil && rk.fetching.joined > i
			rk.mu.Unlock()
			if joined {
				break
			}
			time.Sleep(time.Millisecond)
		}
		cancel()
		if err := <-done; err == nil {
			t.Fatal("forged token verified")
		}
	}
	// While the refetch hangs, every forged token joins it.
	for i := 0; i < n; i++ {
		disconnect(i, true)
	}
	srv.releaseOnce()
	waitForFetchDone(t, rk)
	// After it, MinRefresh holds.
	for i := 0; i < n; i++ {
		disconnect(i, false)
	}
	if h := srv.hits.Load(); h != 2 {
		t.Fatalf("%d JWKS requests for %d forged tokens from disconnecting callers, want 2 (the first fetch and one refetch)", h, 2*n)
	}
}

// TestHungProviderServesStaleKeys is the should-fix from the #207
// review: with an expired cache and a provider that never answers,
// callers with a deadline get the old keys at once instead of failing,
// only one request is made, and the fetch ends at Client.Timeout and
// keeps the old keys for another MinRefresh.
func TestHungProviderServesStaleKeys(t *testing.T) {
	issuer := "https://op.example"
	good := newKey("k1")
	srv := newSlowJWKS(t, &jose.KeySet{Keys: []*jose.Key{good.Public()}})
	srv.block.Store(false)
	client := srv.Client()
	rk := NewRemoteKeySet(srv.URL, client)
	v := &Verifier{Issuer: issuer, ClientID: "client", Algorithms: []string{jose.ES256}, Keys: rk}
	f := &fakeOP{Server: &httptest.Server{URL: issuer}}
	tok := f.token(t, good, nil)
	if _, err := v.Verify(context.Background(), tok); err != nil {
		t.Fatal(err)
	}
	<-srv.entered
	rk.mu.Lock()
	rk.expires = time.Now().Add(-time.Second)
	rk.limited = time.Now().Add(-2 * time.Hour)
	// Bound the hanging fetch so the test sees it end.
	rk.Client = &http.Client{Transport: client.Transport, Timeout: 3 * time.Second}
	rk.mu.Unlock()
	srv.block.Store(true) // never released: the request hangs

	for i := 0; i < 5; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		_, err := v.Verify(ctx, tok)
		cancel()
		if err != nil {
			t.Fatalf("Verify %d with a hung provider and stale keys: %v", i, err)
		}
	}
	waitForFetchDone(t, rk)
	rk.mu.Lock()
	fresh := time.Now().Before(rk.expires)
	rk.mu.Unlock()
	if !fresh {
		t.Fatal("a timed-out fetch did not keep the old keys for MinRefresh")
	}
	if _, err := v.Verify(context.Background(), tok); err != nil {
		t.Fatal(err)
	}
	if h := srv.hits.Load(); h != 2 {
		t.Fatalf("%d JWKS requests, want 2", h)
	}
}

// TestFetchPanicIsError: the fetch runs in its own goroutine, so a panic
// in it (here from the client's transport) becomes a fetch error instead
// of crashing the program.
func TestFetchPanicIsError(t *testing.T) {
	rk := NewRemoteKeySet("https://op.example/jwks", &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		panic("transport bug")
	})})
	if _, err := rk.KeySet(context.Background()); err == nil || !strings.Contains(err.Error(), "panicked") {
		t.Fatalf("KeySet = %v, want a fetch-panicked error", err)
	}
}

// TestConcurrentKeySetSharesFetch: callers that need keys at the same
// time share one request.
func TestConcurrentKeySetSharesFetch(t *testing.T) {
	key := newKey("k1")
	srv := newSlowJWKS(t, &jose.KeySet{Keys: []*jose.Key{key.Public()}})
	rk := NewRemoteKeySet(srv.URL, srv.Client())
	const n = 8
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		go func() {
			_, err := rk.KeySet(context.Background())
			errs <- err
		}()
	}
	waitForJoined(t, rk, n)
	srv.releaseOnce()
	for i := 0; i < n; i++ {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	if h := srv.hits.Load(); h != 1 {
		t.Fatalf("%d JWKS requests, want 1", h)
	}
}
