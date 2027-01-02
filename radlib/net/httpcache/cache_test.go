package httpcache

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

type clock struct {
	mu   sync.Mutex
	base time.Time
	off  time.Duration
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.base.Add(c.off)
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	c.off += d
	c.mu.Unlock()
}

type env struct {
	t     *testing.T
	srv   *httptest.Server
	tr    *Transport
	clk   *clock
	hits  atomic.Int32
	conds atomic.Int32
}

// newEnv starts a server whose handler h also sees the fake clock.
func newEnv(t *testing.T, store Store, h func(e *env, w http.ResponseWriter, r *http.Request)) *env {
	e := &env{t: t, clk: &clock{base: time.Now().Truncate(time.Second)}}
	e.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e.hits.Add(1)
		if r.Header.Get("If-None-Match") != "" || r.Header.Get("If-Modified-Since") != "" {
			e.conds.Add(1)
		}
		w.Header().Set("Date", e.clk.now().UTC().Format(http.TimeFormat))
		h(e, w, r)
	}))
	t.Cleanup(e.srv.Close)
	if store == nil {
		store = &MemoryStore{}
	}
	e.tr = &Transport{Base: e.srv.Client().Transport, Store: store, Now: e.clk.now}
	return e
}

func (e *env) get(path string, hdr ...string) (*http.Response, string) {
	return e.do(context.Background(), "GET", path, hdr...)
}

func (e *env) do(ctx context.Context, method, path string, hdr ...string) (*http.Response, string) {
	e.t.Helper()
	req, _ := http.NewRequestWithContext(ctx, method, e.srv.URL+path, nil)
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	resp, err := e.tr.RoundTrip(req)
	if err != nil {
		e.t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp, string(b)
}

func etagHandler(cc string) func(e *env, w http.ResponseWriter, r *http.Request) {
	return func(e *env, w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"v1"`)
		w.Header().Set("Cache-Control", cc)
		if r.Header.Get("If-None-Match") == `"v1"` {
			w.WriteHeader(304)
			return
		}
		io.WriteString(w, "body-"+strconv.Itoa(int(e.hits.Load())))
	}
}

func TestFreshAndRevalidate(t *testing.T) {
	e := newEnv(t, nil, etagHandler("max-age=60"))
	_, b := e.get("/a")
	if b != "body-1" {
		t.Fatal(b)
	}
	resp, b := e.get("/a")
	if b != "body-1" || e.hits.Load() != 1 || resp.Header.Get("Cache-Status") != "radlib; hit" {
		t.Fatalf("expected hit: %q hits=%d %q", b, e.hits.Load(), resp.Header.Get("Cache-Status"))
	}
	e.clk.advance(30 * time.Second)
	resp, _ = e.get("/a")
	if age, _ := strconv.Atoi(resp.Header.Get("Age")); age < 30 || age > 31 {
		t.Fatalf("Age %q", resp.Header.Get("Age"))
	}
	e.clk.advance(31 * time.Second)
	resp, b = e.get("/a")
	if b != "body-1" || e.hits.Load() != 2 || e.conds.Load() != 1 || resp.StatusCode != 200 || resp.Header.Get("Cache-Status") != "radlib; fwd=stale; fwd-status=304" {
		t.Fatalf("revalidation: %q hits=%d conds=%d %q", b, e.hits.Load(), e.conds.Load(), resp.Header.Get("Cache-Status"))
	}
	// The 304 refreshed the entry.
	e.get("/a")
	if e.hits.Load() != 2 {
		t.Fatal("entry not refreshed by 304")
	}
	// Request max-age=0 forces validation once the entry has any age.
	e.clk.advance(time.Second)
	e.get("/a", "Cache-Control", "max-age=0")
	if e.conds.Load() != 2 {
		t.Fatal("request max-age=0 did not revalidate")
	}
}

func TestNotStored(t *testing.T) {
	e := newEnv(t, nil, func(e *env, w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/nostore":
			w.Header().Set("Cache-Control", "no-store, max-age=60")
		case "/vary-star":
			w.Header().Set("Cache-Control", "max-age=60")
			w.Header().Set("Vary", "*")
		case "/plain":
			// 200 without validators or lifetime: storable but stale.
		}
		io.WriteString(w, "x")
	})
	for _, p := range []string{"/nostore", "/vary-star", "/plain"} {
		e.hits.Store(0)
		e.get(p)
		e.get(p)
		if e.hits.Load() != 2 {
			t.Errorf("%s: served from cache", p)
		}
	}
}

func TestNoCacheResponse(t *testing.T) {
	e := newEnv(t, nil, etagHandler("no-cache"))
	e.get("/a")
	_, b := e.get("/a")
	if b != "body-1" || e.conds.Load() != 1 {
		t.Fatalf("no-cache: %q conds=%d", b, e.conds.Load())
	}
}

func TestVary(t *testing.T) {
	e := newEnv(t, nil, func(e *env, w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "max-age=60")
		w.Header().Set("Vary", "Accept-Language")
		io.WriteString(w, r.Header.Get("Accept-Language"))
	})
	e.get("/", "Accept-Language", "en")
	if _, b := e.get("/", "Accept-Language", "en"); b != "en" || e.hits.Load() != 1 {
		t.Fatal("same variant missed")
	}
	if _, b := e.get("/", "Accept-Language", "de"); b != "de" || e.hits.Load() != 2 {
		t.Fatal("different variant served")
	}
}

func TestHeuristic(t *testing.T) {
	e := newEnv(t, nil, func(e *env, w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Last-Modified", e.clk.now().Add(-10*24*time.Hour).UTC().Format(http.TimeFormat))
		io.WriteString(w, "x")
	})
	e.get("/")
	e.clk.advance(23 * time.Hour)
	e.get("/")
	if e.hits.Load() != 1 {
		t.Fatal("heuristic freshness (10% of 10 days) not applied")
	}
	e.clk.advance(2 * time.Hour)
	e.get("/")
	if e.conds.Load() != 1 {
		t.Fatal("expected If-Modified-Since revalidation")
	}
}

func TestUnsafeInvalidates(t *testing.T) {
	e := newEnv(t, nil, func(e *env, w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "max-age=600")
		if r.Method == "POST" {
			w.Header().Set("Location", "/other")
			w.WriteHeader(201)
		}
	})
	e.get("/a")
	e.get("/other")
	e.do(context.Background(), "POST", "/a")
	e.get("/a")
	e.get("/other")
	if e.hits.Load() != 5 {
		t.Fatalf("hits %d", e.hits.Load())
	}
}

func TestStaleWhileRevalidate(t *testing.T) {
	e := newEnv(t, nil, etagHandler("max-age=1, stale-while-revalidate=60"))
	e.get("/")
	e.clk.advance(5 * time.Second)
	resp, b := e.get("/")
	if b != "body-1" || resp.Header.Get("Cache-Status") != "radlib; hit; detail=stale-while-revalidate" {
		t.Fatalf("%q %q", b, resp.Header.Get("Cache-Status"))
	}
	deadline := time.Now().Add(testutil.Scale(2 * time.Second))
	for e.conds.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if e.conds.Load() != 1 {
		t.Fatal("no background revalidation")
	}
}

func TestStaleIfError(t *testing.T) {
	var fail atomic.Bool
	e := newEnv(t, nil, func(e *env, w http.ResponseWriter, r *http.Request) {
		if fail.Load() {
			w.WriteHeader(503)
			return
		}
		w.Header().Set("ETag", `"x"`)
		w.Header().Set("Cache-Control", "max-age=1, stale-if-error=60")
		io.WriteString(w, "good")
	})
	e.get("/")
	fail.Store(true)
	e.clk.advance(10 * time.Second)
	resp, b := e.get("/")
	if b != "good" || resp.StatusCode != 200 {
		t.Fatalf("stale-if-error: %d %q", resp.StatusCode, b)
	}
	e.clk.advance(2 * time.Minute)
	resp, _ = e.get("/")
	if resp.StatusCode != 503 {
		t.Fatalf("past stale-if-error: %d", resp.StatusCode)
	}
}

func TestModes(t *testing.T) {
	e := newEnv(t, nil, etagHandler("max-age=1"))
	req, _ := http.NewRequestWithContext(WithMode(context.Background(), ModeOnlyIfCached), "GET", e.srv.URL+"/m", nil)
	if _, err := e.tr.RoundTrip(req); err == nil {
		t.Fatal("only-if-cached miss should fail")
	}
	e.get("/m")
	e.clk.advance(time.Hour)
	if _, b := e.do(WithMode(context.Background(), ModeForceCache), "GET", "/m"); b != "body-1" || e.hits.Load() != 1 {
		t.Fatal("force-cache")
	}
	if _, b := e.do(WithMode(context.Background(), ModeOnlyIfCached), "GET", "/m"); b != "body-1" || e.hits.Load() != 1 {
		t.Fatal("only-if-cached hit")
	}
	if _, b := e.do(WithMode(context.Background(), ModeReload), "GET", "/m"); b != "body-2" || e.conds.Load() != 0 {
		t.Fatalf("reload: %q", b)
	}
	if _, b := e.get("/m"); b != "body-2" {
		t.Fatalf("reload did not store: %q", b)
	}
	e.do(WithMode(context.Background(), ModeNoCache), "GET", "/m")
	if e.conds.Load() != 1 {
		t.Fatal("no-cache mode did not revalidate")
	}
	e.do(WithMode(context.Background(), ModeNoStore), "GET", "/m")
	if e.hits.Load() != 4 {
		t.Fatalf("no-store mode: hits %d", e.hits.Load())
	}
}

func TestAgeCalculation(t *testing.T) {
	tr := &Transport{}
	tr.init()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	m := &Meta{
		Header:       http.Header{"Date": {now.Add(-10 * time.Second).Format(http.TimeFormat)}, "Age": {"100"}, "Cache-Control": {"max-age=200"}},
		RequestTime:  now.Add(-2 * time.Second),
		ResponseTime: now,
	}
	// corrected_age_value = 100 + 2 = 102 > apparent 10; plus 5s resident.
	if got := tr.currentAge(m, now.Add(5*time.Second)); got != 107*time.Second {
		t.Fatalf("age %v", got)
	}
	m.Header.Set("Cache-Control", "max-age=abc")
	if tr.freshness(m) != 0 {
		t.Fatal("invalid max-age must be stale")
	}
	m.Header.Del("Cache-Control")
	m.Header.Set("Expires", now.Add(time.Hour).Format(http.TimeFormat))
	if got := tr.freshness(m); got != time.Hour+10*time.Second {
		t.Fatalf("expires lifetime %v", got)
	}
	m.Header.Set("Expires", "0")
	if tr.freshness(m) != 0 {
		t.Fatal("invalid Expires must be stale")
	}
}

func TestDirectives(t *testing.T) {
	h := http.Header{"Cache-Control": {`max-age=60, private="set-cookie, x", no-cache`, "max-age=30, Must-Revalidate"}}
	d := parseCacheControl(h)
	if v, _ := d.seconds("max-age"); v != 30*time.Second || d["private"] != "set-cookie, x" || !d.has("no-cache") || !d.has("must-revalidate") {
		t.Fatalf("%v", d)
	}
}

func TestDiskStore(t *testing.T) {
	dir := t.TempDir()
	e := newEnv(t, &DiskStore{Dir: dir, MaxBytes: 8 << 10}, etagHandler("max-age=60"))
	e.get("/a")
	if _, b := e.get("/a"); b != "body-1" || e.hits.Load() != 1 {
		t.Fatal("disk hit")
	}
	e.clk.advance(2 * time.Minute)
	if _, b := e.get("/a"); b != "body-1" || e.conds.Load() != 1 {
		t.Fatal("disk revalidate")
	}
	// A fresh store on the same directory sees the entry.
	e.tr = &Transport{Base: e.tr.Base, Store: &DiskStore{Dir: dir, MaxBytes: 8 << 10}, Now: e.clk.now}
	if _, b := e.get("/a"); b != "body-1" || e.hits.Load() != 2 {
		t.Fatal("persisted entry")
	}
	// Eviction keeps the directory under its limit.
	for i := 0; i < 50; i++ {
		e.get("/p" + strconv.Itoa(i))
	}
	ds := e.tr.Store.(*DiskStore)
	ds.mu.Lock()
	size := ds.files.Size
	ds.mu.Unlock()
	if size > 8<<10 {
		t.Fatalf("disk store at %d bytes", size)
	}
}

// A 304 that answers the caller's own conditional request must not be
// stored: later plain requests would get a bodiless 304.
func TestCallerConditionalNotStored(t *testing.T) {
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Header().Set("Cache-Control", "max-age=3600")
		w.Header().Set("ETag", `"v1"`)
		if r.Header.Get("If-None-Match") == `"v1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		io.WriteString(w, "body")
	}))
	defer srv.Close()
	c := &http.Client{Transport: &Transport{}}
	req, _ := http.NewRequest("GET", srv.URL+"/x", nil)
	req.Header.Set("If-None-Match", `"v1"`)
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotModified {
		t.Fatalf("conditional request: status %d", resp.StatusCode)
	}
	resp, err = c.Get(srv.URL + "/x")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || string(b) != "body" {
		t.Fatalf("plain request after a 304: status %d body %q", resp.StatusCode, b)
	}
}

func TestDiskStoreTruncatedFile(t *testing.T) {
	s := &DiskStore{Dir: t.TempDir()}
	m := &Meta{URL: "k", Status: 200, Header: http.Header{}, BodySize: 10}
	if err := s.Put("k", m, []byte("0123456789")); err != nil {
		t.Fatal(err)
	}
	p := s.path("k")
	fi, _ := os.Stat(p)
	if err := os.Truncate(p, fi.Size()-3); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Get("k"); err != ErrNotFound {
		t.Fatalf("truncated entry: err = %v, want ErrNotFound", err)
	}
}

func TestPartitions(t *testing.T) {
	for _, disk := range []bool{false, true} {
		var store Store
		if disk {
			store = &DiskStore{Dir: t.TempDir()}
		}
		e := newEnv(t, store, etagHandler("max-age=60"))
		a := WithPartition(context.Background(), "https://a.example")
		b := WithPartition(context.Background(), "https://b.example")
		none := context.Background()
		get := func(ctx context.Context) string {
			_, body := e.do(ctx, "GET", "/x")
			return body
		}
		if got := get(a); got != "body-1" {
			t.Fatal(got)
		}
		// Another partition and the shared cache both miss.
		if got := get(b); got != "body-2" {
			t.Fatalf("partition b saw %q", got)
		}
		if got := get(none); got != "body-3" {
			t.Fatalf("no partition saw %q", got)
		}
		// Each hits its own entry.
		if get(a) != "body-1" || get(b) != "body-2" || get(none) != "body-3" || e.hits.Load() != 3 {
			t.Fatalf("hits %d", e.hits.Load())
		}
		// An unsafe method invalidates only in its own partition.
		e.do(b, "POST", "/x")
		if get(a) != "body-1" || get(none) != "body-3" {
			t.Fatal("POST in b invalidated another partition")
		}
		if got := get(b); got != "body-5" {
			t.Fatalf("after POST, b saw %q", got)
		}
		// only-if-cached in a partition with nothing stored fails.
		req, _ := http.NewRequestWithContext(WithMode(WithPartition(context.Background(), "https://c.example"), ModeOnlyIfCached), "GET", e.srv.URL+"/x", nil)
		if _, err := e.tr.RoundTrip(req); !errors.Is(err, ErrOnlyIfCached) {
			t.Fatalf("only-if-cached in c: %v", err)
		}
	}
}

func TestPartitionKey(t *testing.T) {
	u := func(s string) *url.URL {
		v, err := url.Parse(s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	if PartitionKey("", u("https://x.example/a#f")) != "https://x.example/a" {
		t.Error("empty partition is not Key")
	}
	seen := map[string]string{}
	for _, c := range []struct{ p, u string }{
		{"a", "https://x.example/b c"},
		{"a b", "https://x.example/c"},
		{"a", "https://x.example/"},
		{"a ", "https://x.example/"},
		{" 1:a", "https://x.example/"},
		{"", "/%201:a%20https://x.example/"},
		{"https://a.example", "https://x.example/"},
		{"https://a.example https://x.example/", "https://y.example/"},
	} {
		k := PartitionKey(c.p, u(c.u))
		if prev, dup := seen[k]; dup {
			t.Errorf("%q and %q share key %q", prev, c.p+"|"+c.u, k)
		}
		seen[k] = c.p + "|" + c.u
	}
}

// RFC 9111 4.3.4: a 304 updates the stored response only when its
// validators select it; otherwise the cache fetches the full response.
func TestNotModifiedSelection(t *testing.T) {
	for _, c := range []struct {
		name           string
		stored, notMod [2]string // ETag, Last-Modified
		updated        bool
	}{
		{"same strong etag", [2]string{`"v1"`, ""}, [2]string{`"v1"`, ""}, true},
		{"other strong etag", [2]string{`"v1"`, ""}, [2]string{`"v2"`, ""}, false},
		{"weak matches weak", [2]string{`W/"v1"`, ""}, [2]string{`W/"v1"`, ""}, true},
		{"weak 304 matches strong stored", [2]string{`"v1"`, ""}, [2]string{`W/"v1"`, ""}, true},
		{"strong 304 does not match weak stored", [2]string{`W/"v1"`, ""}, [2]string{`"v1"`, ""}, false},
		{"etag where none was stored", [2]string{"", "Mon, 01 Jan 2024 00:00:00 GMT"}, [2]string{`"v1"`, ""}, false},
		{"same last-modified", [2]string{"", "Mon, 01 Jan 2024 00:00:00 GMT"}, [2]string{"", "Mon, 01 Jan 2024 00:00:00 GMT"}, true},
		{"other last-modified", [2]string{"", "Mon, 01 Jan 2024 00:00:00 GMT"}, [2]string{"", "Tue, 02 Jan 2024 00:00:00 GMT"}, false},
		{"no validators in the 304", [2]string{`"v1"`, ""}, [2]string{"", ""}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t, nil, func(e *env, w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Cache-Control", "max-age=10")
				conditional := r.Header.Get("If-None-Match") != "" || r.Header.Get("If-Modified-Since") != ""
				v := c.stored
				if e.hits.Load() > 1 {
					v = c.notMod
				}
				if v[0] != "" {
					w.Header().Set("ETag", v[0])
				}
				if v[1] != "" {
					w.Header().Set("Last-Modified", v[1])
				}
				if conditional {
					w.WriteHeader(304)
					return
				}
				io.WriteString(w, "body-"+strconv.Itoa(int(e.hits.Load())))
			})
			e.get("/a")
			e.clk.advance(20 * time.Second)
			resp, b := e.get("/a")
			if c.updated {
				if b != "body-1" || e.hits.Load() != 2 || resp.Header.Get("Cache-Status") != "radlib; fwd=stale; fwd-status=304" {
					t.Fatalf("not updated: %q hits %d %q", b, e.hits.Load(), resp.Header.Get("Cache-Status"))
				}
				return
			}
			if b != "body-3" || e.hits.Load() != 3 {
				t.Fatalf("304 used: %q hits %d", b, e.hits.Load())
			}
			// The full response replaced the entry.
			if _, b := e.get("/a"); b != "body-3" || e.hits.Load() != 3 {
				t.Fatalf("after refetch: %q hits %d", b, e.hits.Load())
			}
		})
	}
}

// fillDiskStore puts 50 entries of 512 bytes into s (MaxBytes 8 KiB)
// next to foreign files under dir, and checks that the foreign files
// survive, are not counted, and that the store's files stay under the
// limit.
func fillDiskStore(t *testing.T, s *DiskStore, dir string) {
	t.Helper()
	foreign := map[string]string{
		"mine.txt":                         strings.Repeat("m", 2048),
		"cd":                               "a file named like a subdirectory",
		filepath.Join("notes", "todo.txt"): strings.Repeat("n", 2048),
		filepath.Join("ab", "readme"):      "not an entry name",
		filepath.Join("ab", strings.Repeat("c", 64)): "hex name under the wrong prefix",
		filepath.Join("Ef", strings.Repeat("e", 64)): "wrong prefix under an upper-case directory",
	}
	for name, data := range foreign {
		p := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(p), 0o700)
		if err := os.WriteFile(p, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		old := time.Now().Add(-time.Hour)
		os.Chtimes(p, old, old) // older than every entry: first in line if counted
	}
	// An entry in a directory that differs from Put's only in case, as on
	// a case-insensitive file system that already had "Ef": counted, and
	// evicted first as the oldest.
	mixed := filepath.Join(dir, "Ef", "ef"+strings.Repeat("0", 62))
	if err := os.WriteFile(mixed, []byte(strings.Repeat("z", 1024)), 0o600); err != nil {
		t.Fatal(err)
	}
	older := time.Now().Add(-2 * time.Hour)
	os.Chtimes(mixed, older, older)
	pre := &DiskStore{Dir: s.Dir, MaxBytes: 8 << 10}
	pre.mu.Lock()
	pre.scanLocked()
	if pre.files.Size != 1024 {
		t.Errorf("scan before filling counted %d bytes, want 1024", pre.files.Size)
	}
	pre.mu.Unlock()
	body := strings.Repeat("x", 512)
	for i := 0; i < 50; i++ {
		m := &Meta{URL: strconv.Itoa(i), Status: 200, Header: http.Header{}, BodySize: int64(len(body))}
		if err := s.Put(m.URL, m, []byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	for name, data := range foreign {
		p := filepath.Join(dir, name)
		if b, err := os.ReadFile(p); err != nil || string(b) != data {
			t.Errorf("foreign file %s: %v", name, err)
		}
	}
	if _, err := os.Stat(mixed); !os.IsNotExist(err) {
		t.Errorf("entry under Ef not evicted: %v", err)
	}
	var own int64
	s.mu.Lock()
	s.files.Walk(func(_ string, fi os.FileInfo) { own += fi.Size() })
	size := s.files.Size
	s.mu.Unlock()
	if own > 8<<10 || own == 0 || size != own {
		t.Fatalf("store files %d bytes, counted %d", own, size)
	}
	_, b, err := s.Get("49")
	if err != nil {
		t.Fatalf("newest entry: %v", err)
	}
	b.Close()
	// A fresh scan does not count the foreign files either.
	s2 := &DiskStore{Dir: s.Dir, MaxBytes: 8 << 10}
	s2.mu.Lock()
	s2.scanLocked()
	if s2.files.Size != own {
		t.Errorf("rescan counted %d bytes, want %d", s2.files.Size, own)
	}
	s2.mu.Unlock()
}

func TestDiskStoreForeignFiles(t *testing.T) {
	dir := t.TempDir()
	fillDiskStore(t, &DiskStore{Dir: dir, MaxBytes: 8 << 10}, dir)
}

// An empty Dir fails closed: every method returns ErrNoDir and nothing is
// written to the current directory (api-review/radlib.md; before
// v1.0.0 it meant the current directory).
func TestDiskStoreEmptyDir(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	s := &DiskStore{}
	if err := s.Put("k", &Meta{}, []byte("body")); !errors.Is(err, ErrNoDir) {
		t.Errorf("Put: %v, want ErrNoDir", err)
	}
	if _, _, err := s.Get("k"); !errors.Is(err, ErrNoDir) {
		t.Errorf("Get: %v, want ErrNoDir", err)
	}
	if err := s.UpdateMeta("k", &Meta{}); !errors.Is(err, ErrNoDir) {
		t.Errorf("UpdateMeta: %v, want ErrNoDir", err)
	}
	if err := s.Delete("k"); !errors.Is(err, ErrNoDir) {
		t.Errorf("Delete: %v, want ErrNoDir", err)
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 0 {
		t.Errorf("wrote %d entries into the current directory", len(ents))
	}
	// Through a Transport, the store's errors are misses: requests still work.
	e := newEnv(t, &DiskStore{}, etagHandler("max-age=60"))
	for i := 0; i < 2; i++ {
		if resp, _ := e.get("/a"); resp.StatusCode != 200 {
			t.Fatalf("status %d", resp.StatusCode)
		}
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 0 {
		t.Errorf("Transport wrote %d entries into the current directory", len(ents))
	}
}

// An empty Request.Method means GET (net/http): it must be served from the
// cache, not forwarded as an unsafe method that deletes the entry (bug
// hunt 2 C4).
func TestEmptyMethodIsGET(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Cache-Control", "max-age=3600")
		io.WriteString(w, "hello")
	}))
	defer srv.Close()
	c := &http.Client{Transport: &Transport{Base: srv.Client().Transport}}
	u, _ := url.Parse(srv.URL)
	get := func(method string) string {
		resp, err := c.Do(&http.Request{Method: method, URL: u, Header: http.Header{}})
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if string(b) != "hello" {
			t.Fatalf("%q: body %q", method, b)
		}
		return resp.Header.Get("Cache-Status")
	}
	get("GET")
	for _, m := range []string{"", "GET"} {
		if st := get(m); !strings.Contains(st, "hit") {
			t.Errorf("method %q: Cache-Status %q, want a hit", m, st)
		}
	}
	if n := hits.Load(); n != 1 {
		t.Errorf("server hit %d times, want 1", n)
	}
}

// A HEAD that revalidates a stored GET response and gets a 200 must not
// delete the entry (bug hunt 2 C5).
func TestHeadRevalidateKeepsEntry(t *testing.T) {
	var gets atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("ETag", `"v1"`)
		if r.Method == "GET" && r.Header.Get("If-None-Match") == `"v1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		if r.Method == "GET" {
			gets.Add(1)
		}
		io.WriteString(w, "hello")
	}))
	defer srv.Close()
	c := &http.Client{Transport: &Transport{Base: srv.Client().Transport}}
	do := func(m string) string {
		req, _ := http.NewRequest(m, srv.URL, nil)
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		io.ReadAll(resp.Body)
		resp.Body.Close()
		return resp.Header.Get("Cache-Status")
	}
	do("GET")
	do("HEAD")
	if st := do("GET"); strings.Contains(st, "miss") {
		t.Errorf("GET after HEAD: Cache-Status %q, want a revalidated hit", st)
	}
	if n := gets.Load(); n != 1 {
		t.Errorf("server sent the full body to %d GETs, want 1", n)
	}
}
