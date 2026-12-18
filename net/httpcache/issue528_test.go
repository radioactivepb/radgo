package httpcache

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// Two virtual hosts reached through one URL (req.Host set, as with a
// load-balancer address or an IP URL) must not share a cache entry, and
// neither may share one with the URL asked without an override (#528).
func TestIssue528HostOverrideHasOwnEntry(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Cache-Control", "max-age=600")
		io.WriteString(w, "site "+r.Host)
	}))
	defer srv.Close()
	tr := &Transport{}
	defer tr.Close()
	cl := &http.Client{Transport: tr}
	get := func(host string) (string, string) {
		t.Helper()
		req, _ := http.NewRequest("GET", srv.URL+"/index", nil)
		req.Host = host
		resp, err := cl.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return string(b), resp.Header.Get("Cache-Status")
	}
	own := srv.Listener.Addr().String()
	for _, host := range []string{"a.example", "b.example", ""} {
		want := "site " + host
		if host == "" {
			want = "site " + own
		}
		if got, _ := get(host); got != want {
			t.Errorf("Host %q: got %q, want %q (answered from another host's entry)", host, got, want)
		}
	}
	// Each host is now answered from its own entry; case and a Host equal
	// to the URL's are not overrides.
	before := hits.Load()
	for _, tc := range []struct{ host, want string }{
		{"a.example", "site a.example"},
		{"A.Example", "site a.example"},
		{"b.example", "site b.example"},
		{"", "site " + own},
		{own, "site " + own},
	} {
		got, status := get(tc.host)
		if got != tc.want || status != "radlib; hit" {
			t.Errorf("Host %q: got %q (Cache-Status %q), want %q from the cache", tc.host, got, status, tc.want)
		}
	}
	if n := hits.Load() - before; n != 0 {
		t.Errorf("%d requests reached the server, want 0", n)
	}
}

// An unsafe request with a Host override invalidates that host's entries
// (its URL and a same-origin Location, which the server writes with the
// Host it was asked for) and no other host's.
func TestIssue528HostOverrideInvalidation(t *testing.T) {
	var backend string // srv's address, set before the first request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			if r.URL.Path == "/post-backend" {
				// A server that names itself by the address it was
				// reached at, not by the Host it was asked for.
				w.Header().Set("Location", "http://"+backend+"/backend-item")
			} else {
				w.Header().Set("Location", "http://"+r.Host+"/item")
				w.Header().Set("Content-Location", "/list")
			}
			w.WriteHeader(201)
			return
		}
		w.Header().Set("Cache-Control", "max-age=600")
		io.WriteString(w, r.Host+r.URL.Path)
	}))
	defer srv.Close()
	backend = srv.Listener.Addr().String()
	tr := &Transport{}
	defer tr.Close()
	cl := &http.Client{Transport: tr}
	do := func(method, host, path string) string {
		t.Helper()
		req, _ := http.NewRequest(method, srv.URL+path, nil)
		req.Host = host
		resp, err := cl.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		io.Copy(io.Discard, resp.Body)
		return resp.Header.Get("Cache-Status")
	}
	paths := []string{"/post", "/item", "/list"}
	for _, host := range []string{"a.example", "b.example", ""} {
		for _, p := range paths {
			do("GET", host, p)
		}
	}
	do("POST", "a.example", "/post")
	for _, p := range paths {
		if s := do("GET", "a.example", p); s != "radlib; fwd=miss; stored" {
			t.Errorf("a.example%s after POST: Cache-Status %q, want a miss", p, s)
		}
		for _, host := range []string{"b.example", ""} {
			if s := do("GET", host, p); s != "radlib; hit" {
				t.Errorf("Host %q %s after POST to a.example: Cache-Status %q, want a hit", host, p, s)
			}
		}
	}

	// A Location with the backend's address (req.URL.Host) is the same
	// server too: it invalidates the entry of the same Host override.
	for _, host := range []string{"a.example", "b.example", ""} {
		do("GET", host, "/backend-item")
	}
	do("POST", "a.example", "/post-backend")
	if s := do("GET", "a.example", "/backend-item"); s != "radlib; fwd=miss; stored" {
		t.Errorf("a.example/backend-item after POST: Cache-Status %q, want a miss", s)
	}
	for _, host := range []string{"b.example", ""} {
		if s := do("GET", host, "/backend-item"); s != "radlib; hit" {
			t.Errorf("Host %q /backend-item after POST to a.example: Cache-Status %q, want a hit", host, s)
		}
	}
}
