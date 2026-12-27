package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

// forgeServer answers the latest-release request with release, or with
// status when it is not 0.
func forgeServer(t *testing.T, status int, release any) *Forge {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/git/api/v1/repos/me/app/releases/latest" {
			t.Errorf("asked for %s", r.URL.Path)
		}
		if a := r.Header.Get("Authorization"); a != "" {
			t.Errorf("sent Authorization")
		}
		if status != 0 {
			w.WriteHeader(status)
			return
		}
		if raw, ok := release.(string); ok {
			io.WriteString(w, raw)
			return
		}
		json.NewEncoder(w).Encode(release)
	}))
	t.Cleanup(s.Close)
	return &Forge{Server: s.URL + "/git/", Repo: "me/app", Version: "1.2.0", Client: s.Client()}
}

func release(tag string) map[string]any {
	return map[string]any{
		"tag_name":     tag,
		"body":         "one\r\ntwo\x1b[31m\ttab\u009b",
		"html_url":     "https://127.0.0.1/me/app/releases/tag/" + tag,
		"published_at": "2026-01-02T03:04:05Z",
	}
}

func with(r map[string]any, key string, value any) map[string]any {
	r[key] = value
	return r
}

func TestForgeCheck(t *testing.T) {
	f := forgeServer(t, 0, release("v1.3.0"))
	rel, err := f.Check(context.Background())
	if err != nil || rel == nil {
		t.Fatalf("Check = %v, %v", rel, err)
	}
	if rel.Version != "1.3.0" || rel.Notes != "one\ntwo[31m\ttab" ||
		rel.Page != "https://127.0.0.1/me/app/releases/tag/v1.3.0" ||
		!rel.Date.Equal(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)) {
		t.Errorf("release = %+v", rel.Manifest)
	}
	if err := rel.Download(context.Background(), nil); !errors.Is(err, ErrNoAsset) {
		t.Errorf("Download = %v", err)
	}
	if err := rel.Install(context.Background(), nil); !errors.Is(err, ErrNoAsset) {
		t.Errorf("Install = %v", err)
	}
}

func TestForgeCurrent(t *testing.T) {
	for name, r := range map[string]any{
		"same":               release("v1.2.0"),
		"older":              release("1.1.9"),
		"draft":              with(release("v1.3.0"), "draft", true),
		"marked pre-release": with(release("v1.3.0"), "prerelease", true),
		"pre-release tag":    release("v2.0.0-rc.1"),
	} {
		if rel, err := forgeServer(t, 0, r).Check(context.Background()); rel != nil || err != nil {
			t.Errorf("%s: Check = %v, %v", name, rel, err)
		}
	}
}

func TestForgeTagPrefix(t *testing.T) {
	for _, c := range []struct {
		prefix, tag, want string
	}{
		{"", "v1.3", "1.3"},
		{"", "1.3.0+build.7", "1.3.0+build.7"},
		{"app-v", "app-v1.3.0", "1.3.0"},
		{"release-", "release-2026.10", "2026.10"},
		{"app-v", "v1.3.0", ""},
		{"", "nightly", ""},
		{"", "vv1.3.0", ""},
		{"", "v1..3", ""},
		{"", "v1.3.0 ", ""},
		{"", "v1.3.0-", ""},
		{"v", "vv1.3.0", ""},
		{"", "", ""},
	} {
		f := forgeServer(t, 0, release(c.tag))
		f.TagPrefix = c.prefix
		rel, err := f.Check(context.Background())
		switch {
		case c.want == "" && err == nil:
			t.Errorf("prefix %q, tag %q: no error", c.prefix, c.tag)
		case c.want != "" && (err != nil || rel == nil || rel.Version != c.want):
			t.Errorf("prefix %q, tag %q: %v, %v", c.prefix, c.tag, rel, err)
		}
	}
}

func TestForgeRefuses(t *testing.T) {
	for name, c := range map[string]struct {
		status  int
		release any
		want    string
	}{
		"not found":  {status: 404, want: "404 Not Found"},
		"not JSON":   {release: "<html>SECRET", want: "not a release"},
		"too large":  {release: `{"body":"` + strings.Repeat("x", 1<<20) + `"}`, want: "larger than"},
		"http page":  {release: with(release("v1.3.0"), "html_url", "http://example.org/x"), want: "not an https URL"},
		"no page":    {release: with(release("v1.3.0"), "html_url", ""), want: "not an https URL"},
		"file page":  {release: with(release("v1.3.0"), "html_url", "file:///bin/sh"), want: "not an https URL"},
		"login page": {release: with(release("v1.3.0"), "html_url", "https://u:p@example.org/"), want: "not an https URL"},
	} {
		rel, err := forgeServer(t, c.status, c.release).Check(context.Background())
		if rel != nil || err == nil || !strings.Contains(err.Error(), c.want) || strings.Contains(err.Error(), "SECRET") {
			t.Errorf("%s: Check = %v, %v", name, rel, err)
		}
	}
}

func TestForgeAddresses(t *testing.T) {
	for _, c := range []struct {
		server, repo, want string
	}{
		{"https://codeberg.org", "me/app", "https://codeberg.org/api/v1/repos/me/app/releases/latest"},
		{"https://example.org:3000/git/", "me/app.go", "https://example.org:3000/git/api/v1/repos/me/app.go/releases/latest"},
		{"https://github.com", "me/app", "https://api.github.com/repos/me/app/releases/latest"},
		{"https://GitHub.com/", "me/app", "https://api.github.com/repos/me/app/releases/latest"},
		{"http://localhost:3000", "me/app", "http://localhost:3000/api/v1/repos/me/app/releases/latest"},
		{"http://[::1]:3000", "me/app", "http://[::1]:3000/api/v1/repos/me/app/releases/latest"},
		{"http://example.org", "me/app", ""},
		{"http://localhost.example.org", "me/app", ""},
		{"http://github.com", "me/app", ""},
		{"ftp://example.org", "me/app", ""},
		{"example.org", "me/app", ""},
		{"https://me:s3cret@example.org", "me/app", ""},
		{"https://example.org?x=1", "me/app", ""},
		{"https://example.org", "app", ""},
		{"https://example.org", "me/app/x", ""},
		{"https://example.org", "../app", ""},
		{"https://example.org", "me/a%2fb", ""},
		{"https://example.org", "me/a?b", ""},
	} {
		got, err := (&Forge{Server: c.server, Repo: c.repo}).latestURL()
		if got != c.want || (err != nil) != (c.want == "") {
			t.Errorf("%s %s: %q, %v", c.server, c.repo, got, err)
		}
		if err != nil && strings.Contains(err.Error(), "s3cret") {
			t.Errorf("password in %v", err)
		}
	}
}

func TestForgeNoRedirectToHTTP(t *testing.T) {
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("followed a redirect to http")
	}))
	t.Cleanup(plain.Close)
	secure := httptest.NewTLSServer(http.RedirectHandler(plain.URL+"/SECRET", http.StatusFound))
	t.Cleanup(secure.Close)
	f := &Forge{Server: secure.URL, Repo: "me/app", Version: "1.0.0", Client: secure.Client()}
	_, err := f.Check(context.Background())
	if !errors.Is(err, errInsecureRedirect) || strings.Contains(err.Error(), "SECRET") {
		t.Errorf("Check = %v", err)
	}
	if secure.Client().CheckRedirect != nil {
		t.Error("changed the caller's client")
	}
}

func TestForgeChecker(t *testing.T) {
	f := forgeServer(t, 0, release("v1.3.0"))
	// A trial left over from a build that installed updates.
	st := State{Trial: Trial{Version: "9.0.0", PreviousSHA256: "00"}}
	var saved State
	c := NewForgeChecker(f, st, func(s State) error { saved = s; return nil })
	now := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	c.now = func() time.Time { return now }
	c.Jitter = -1
	c.MaxStarts = 1

	if err := c.Start(); err != nil {
		t.Errorf("Start = %v", err)
	}
	if err := c.Healthy(); err != nil {
		t.Errorf("Healthy = %v", err)
	}
	if err := c.Rollback(); !errors.Is(err, ErrNoPrevious) {
		t.Errorf("Rollback = %v", err)
	}
	if c.Updater() != nil {
		t.Error("Updater is not nil")
	}
	rel, err := c.Check(context.Background())
	if err != nil || rel == nil {
		t.Fatalf("Check = %v, %v", rel, err)
	}
	if !saved.NextCheck.Equal(now.Add(DefaultInterval)) {
		t.Errorf("next check %v", saved.NextCheck)
	}
	if !c.ShouldOffer(rel) {
		t.Error("not offered")
	}
	if err := c.Install(context.Background(), rel, nil); !errors.Is(err, ErrNoAsset) {
		t.Errorf("Install = %v", err)
	}
	if err := c.Apply(rel); !errors.Is(err, ErrNoAsset) {
		t.Errorf("Apply = %v", err)
	}
	c.Later()
	if c.ShouldOffer(rel) {
		t.Error("offered after Later")
	}
	now = now.Add(DefaultRemindAfter)
	c.Skip(rel.Version)
	if c.ShouldOffer(rel) {
		t.Error("offered after Skip")
	}
}

func TestForgeCheckerRetries(t *testing.T) {
	var saved State
	c := NewForgeChecker(forgeServer(t, 500, nil), State{}, func(s State) error { saved = s; return nil })
	now := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	c.now = func() time.Time { return now }
	c.Jitter = -1
	if _, err := c.Check(context.Background()); err == nil {
		t.Fatal("no error")
	}
	if !saved.NextCheck.Equal(now.Add(DefaultRetryInterval)) || !saved.LastCheck.IsZero() {
		t.Errorf("state %+v", saved)
	}
}

func ExampleForge() {
	// A stand-in for the server.
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A real server names its own address here.
		fmt.Fprintf(w, `{"tag_name":"v1.5.0","html_url":"https://%s/me/app/releases/tag/v1.5.0"}`, "localhost")
	}))
	defer s.Close()

	server := strings.Replace(s.URL, "127.0.0.1", "localhost", 1)
	f := &Forge{Server: server, Repo: "me/app", Version: "1.4.0"}
	rel, err := f.Check(context.Background())
	if err != nil {
		fmt.Println(err)
		return
	}
	if rel != nil {
		fmt.Println(rel.Version, "is out:", rel.Page)
	}
	// Output: 1.5.0 is out: https://localhost/me/app/releases/tag/v1.5.0
}

// The page of a release is on the server that was asked.
func TestForgePageHost(t *testing.T) {
	for _, c := range []struct {
		server, page string
		ok           bool
	}{
		{"https://git.example.org", "https://git.example.org/a/b/releases/tag/v1", true},
		{"https://git.example.org:443/sub", "https://GIT.example.org/a", true},
		{"https://git.example.org:3000", "https://git.example.org:3000/a", true},
		{"https://git.example.org", "https://git.example.org:8443/a", false},
		{"https://git.example.org", "https://example.org/a", false},
		{"https://git.example.org", "https://git.example.org.evil.example/a", false},
		{"https://github.com", "https://github.com/a/b/releases/tag/v1", true},
		{"https://api.github.com", "https://github.com/a/b", true},
		{"https://www.github.com", "https://github.com/a/b", true},
		{"https://github.com", "https://api.github.com/a", false},
		{"http://localhost:3000", "https://localhost/a", true},
		{"http://localhost:3000", "https://example.org/a", false},
	} {
		server, _ := url.Parse(c.server)
		page, _ := url.Parse(c.page)
		if got := onServer(server, page); got != c.ok {
			t.Errorf("server %s, page %s: %v, want %v", c.server, c.page, got, c.ok)
		}
	}
	f := forgeServer(t, 0, with(release("v1.3.0"), "html_url", "https://elsewhere.example/get"))
	if rel, err := f.Check(context.Background()); rel != nil || err == nil || strings.Contains(err.Error(), "elsewhere") {
		t.Errorf("page on another host: %v, %v", rel, err)
	}
}

// A server that does not answer is given up on.
func TestForgeTimeLimit(t *testing.T) {
	old := forgeTimeout
	forgeTimeout = 50 * time.Millisecond
	defer func() { forgeTimeout = old }()
	quit := make(chan struct{})
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-quit:
		}
	}))
	defer s.Close()
	defer close(quit)
	f := &Forge{Server: s.URL, Repo: "me/app", Version: "1.0.0", Client: s.Client()}
	done := make(chan error, 1)
	go func() {
		_, err := f.Check(context.Background())
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("error %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Error("Check did not give up")
	}
}

// Where a server redirects to is not repeated in the error.
func TestForgeRedirectErrorText(t *testing.T) {
	for _, location := range []string{
		"https://127.0.0.1:1/pay-at-example",
		"https://pay-at-example %zz/",
		"/pay-at-example",
	} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Location", location)
			w.WriteHeader(http.StatusFound)
		}))
		f := &Forge{Server: s.URL, Repo: "me/app", Version: "1.0.0", Client: s.Client()}
		if _, err := f.Check(context.Background()); err == nil || strings.Contains(err.Error(), "pay-at-example") {
			t.Errorf("Location %q: error %v", location, err)
		}
		s.Close()
	}
}

// A tag with a suffix is a pre-release to Compare. It is offered, as with
// an Updater, to a running version that has a suffix itself.
func TestForgeSuffixedTags(t *testing.T) {
	for _, c := range []struct {
		running, tag string
		offered      bool
	}{
		{"3.0.17-radon.1", "v3.0.17-radon.2", true},
		{"3.0.17-radon.1", "v3.0.18-radon.1", true},
		{"3.0.17-radon.1", "v3.0.18", true},
		{"3.0.17-radon.2", "v3.0.17-radon.2", false},
		{"3.0.17-radon.2", "v3.0.17-radon.1", false},
		{"0.4.0-2", "v0.4.0-10", true},
		{"0.4.0", "v0.4.0-2", false}, // before 0.4.0
		{"0.4.0", "v0.5.0-1", false}, // a pre-release of 0.5.0
		{"1.2.0-7-g1a2b3c4", "v1.3.0-rc.1", false},
		{"1.0.0-7-gabc1234", "v1.0.0", false},
	} {
		f := forgeServer(t, 0, release(c.tag))
		f.Version = c.running
		rel, err := f.Check(context.Background())
		if err != nil || (rel != nil) != c.offered {
			t.Errorf("running %s, tag %s: got %v, %v; offered should be %v", c.running, c.tag, rel, err, c.offered)
		}
	}
	// The server's own mark still counts.
	f := forgeServer(t, 0, with(release("v3.0.17-radon.2"), "prerelease", true))
	f.Version = "3.0.17-radon.1"
	if rel, err := f.Check(context.Background()); rel != nil || err != nil {
		t.Errorf("marked pre-release: %v, %v", rel, err)
	}
}

// An app tells trouble with the server from what is worth saying (#668).
func TestForgeErrorKinds(t *testing.T) {
	check := func(name string, ctx context.Context, f *Forge, want error) {
		t.Helper()
		_, err := f.Check(ctx)
		if err == nil {
			t.Errorf("%s: no error", name)
			return
		}
		for _, kind := range []error{ErrUnavailable, ErrNoRelease} {
			if errors.Is(err, kind) != (kind == want) {
				t.Errorf("%s: errors.Is(%v, %v) = %v", name, err, kind, kind != want)
			}
		}
	}
	bg := context.Background()
	for status, want := range map[int]error{
		404: ErrNoRelease, 408: ErrUnavailable, 429: ErrUnavailable, 500: ErrUnavailable, 503: ErrUnavailable,
		401: nil, 403: nil, 410: nil,
	} {
		check(strconv.Itoa(status), bg, forgeServer(t, status, nil), want)
	}
	check("not JSON", bg, forgeServer(t, 0, "<html>"), nil)

	serve := func(h http.HandlerFunc) *Forge {
		s := httptest.NewServer(h)
		t.Cleanup(s.Close)
		return &Forge{Server: s.URL, Repo: "me/app", Version: "1.0.0", Client: s.Client()}
	}
	for header, value := range map[string]string{"X-RateLimit-Remaining": "0", "Retry-After": "60"} {
		check(header, bg, serve(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set(header, value)
			w.WriteHeader(http.StatusForbidden)
		}), ErrUnavailable)
	}
	check("answer cut off", bg, serve(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100")
		io.WriteString(w, "{")
	}), ErrUnavailable)
	check("redirect to nowhere", bg, serve(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://127.0.0.1:1/", http.StatusFound)
	}), ErrUnavailable)
	check("redirect loop", bg, serve(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, r.URL.Path, http.StatusFound)
	}), nil)
	check("redirect off https", bg, serve(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://example.invalid/", http.StatusFound)
	}), nil)

	gone := serve(func(http.ResponseWriter, *http.Request) {})
	gone.Server = "http://127.0.0.1:1"
	check("no connection", bg, gone, ErrUnavailable)
	var ne net.Error
	if _, err := gone.Check(bg); !errors.As(err, &ne) {
		t.Errorf("no net.Error in %v", err)
	}

	block := make(chan struct{})
	slow := serve(func(http.ResponseWriter, *http.Request) { <-block })
	t.Cleanup(func() { close(block) }) // before the server closes
	late, stop := context.WithTimeout(bg, 50*time.Millisecond)
	defer stop()
	check("caller's deadline", late, slow, ErrUnavailable)
	cancelled, cancel := context.WithCancel(bg)
	cancel()
	check("cancelled", cancelled, slow, nil)
	if _, err := slow.Check(cancelled); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}
