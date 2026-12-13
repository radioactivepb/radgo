package httpcache

import (
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/v2/internal/testutil"
)

// statusHandler serves a cacheable ETag'd body with the given Cache-Status
// field lines, and a 304 with the lines in notModified.
func statusHandler(lines []string, notModified []string) func(e *env, w http.ResponseWriter, r *http.Request) {
	return func(e *env, w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"v1"`)
		w.Header().Set("Cache-Control", "max-age=60")
		if r.Header.Get("If-None-Match") == `"v1"` {
			for _, l := range notModified {
				w.Header().Add("Cache-Status", l)
			}
			w.WriteHeader(304)
			return
		}
		for _, l := range lines {
			w.Header().Add("Cache-Status", l)
		}
		io.WriteString(w, "body")
	}
}

func cacheStatus(t *testing.T, resp *http.Response, want string) {
	t.Helper()
	if got := resp.Header.Values("Cache-Status"); len(got) != 1 || got[0] != want {
		t.Fatalf("Cache-Status %q, want %q", got, want)
	}
}

func TestCacheStatusAppends(t *testing.T) {
	e := newEnv(t, nil, statusHandler([]string{"OriginCache; hit"}, nil))
	resp, _ := e.get("/a")
	cacheStatus(t, resp, "OriginCache; hit, radlib; fwd=miss; stored")
	// Repeated hits on the stored response: one radlib member each, last.
	for range 3 {
		resp, _ = e.get("/a")
		cacheStatus(t, resp, "OriginCache; hit, radlib; hit")
	}
	if e.hits.Load() != 1 {
		t.Fatalf("hits %d", e.hits.Load())
	}
}

func TestCacheStatusMultipleLines(t *testing.T) {
	e := newEnv(t, nil, statusHandler([]string{"A; hit", " ", `B; fwd=miss; detail="x, y"`, "radlib; hit"}, nil))
	resp, _ := e.get("/a")
	cacheStatus(t, resp, `A; hit, B; fwd=miss; detail="x, y", radlib; hit, radlib; fwd=miss; stored`)
	resp, _ = e.get("/a")
	cacheStatus(t, resp, `A; hit, B; fwd=miss; detail="x, y", radlib; hit, radlib; hit`)
	// Fetch takes out this cache's member, leaving the origin's radlib one.
	m, ok := CutCacheStatus(resp.Header, CacheStatusName)
	if !ok || m != "radlib; hit" {
		t.Fatalf("cut %q %v", m, ok)
	}
	cacheStatus(t, resp, `A; hit, B; fwd=miss; detail="x, y", radlib; hit`)
}

func TestCacheStatusRevalidation(t *testing.T) {
	e := newEnv(t, nil, statusHandler([]string{"Origin; fwd=miss"}, []string{"Edge; hit"}))
	e.get("/a")
	e.clk.advance(61 * time.Second)
	// The 304's Cache-Status replaces the stored one (RFC 9111 3.2).
	resp, b := e.get("/a")
	if b != "body" {
		t.Fatal(b)
	}
	cacheStatus(t, resp, "Edge; hit, radlib; fwd=stale; fwd-status=304")
	resp, _ = e.get("/a")
	cacheStatus(t, resp, "Edge; hit, radlib; hit")

	// A 304 without Cache-Status keeps the stored field.
	e2 := newEnv(t, nil, statusHandler([]string{"Origin; fwd=miss"}, nil))
	e2.get("/a")
	for range 2 {
		e2.clk.advance(61 * time.Second)
		resp, _ = e2.get("/a")
		cacheStatus(t, resp, "Origin; fwd=miss, radlib; fwd=stale; fwd-status=304")
	}
	resp, _ = e2.get("/a")
	cacheStatus(t, resp, "Origin; fwd=miss, radlib; hit")
}

func TestCacheStatusUncached(t *testing.T) {
	e := newEnv(t, nil, func(e *env, w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Status", "Origin; fwd=uri-miss")
		w.Header().Set("Cache-Control", "no-store")
	})
	resp, _ := e.get("/a")
	cacheStatus(t, resp, "Origin; fwd=uri-miss, radlib; fwd=miss")
	resp, _ = e.do(t.Context(), "POST", "/a")
	cacheStatus(t, resp, "Origin; fwd=uri-miss, radlib; fwd=method")
}

func TestCacheStatusMalformed(t *testing.T) {
	for _, tc := range []struct{ upstream, want string }{
		// Kept as is; a strict parser rejects the whole field either way.
		{"1bad;;, ,x", "1bad;;, ,x, radlib; fwd=miss; stored"},
		{`a; detail="q\"", (b c)`, `a; detail="q\"", (b c), radlib; fwd=miss; stored`},
		// An unterminated string would swallow this cache's member: dropped.
		{`a; detail="open`, "radlib; fwd=miss; stored"},
		{`a; detail="esc\`, "radlib; fwd=miss; stored"},
	} {
		e := newEnv(t, nil, statusHandler([]string{tc.upstream}, nil))
		resp, _ := e.get("/a")
		cacheStatus(t, resp, tc.want)
		if m, ok := CutCacheStatus(resp.Header, CacheStatusName); !ok || m != "radlib; fwd=miss; stored" {
			t.Fatalf("%q: cut %q %v", tc.upstream, m, ok)
		}
	}
}

func TestCutCacheStatus(t *testing.T) {
	for _, tc := range []struct {
		lines      []string
		name       string
		member     string
		ok         bool
		rest       []string // nil: field deleted
		restSameAs bool     // field unchanged
	}{
		{lines: nil, name: "radlib"},
		{lines: []string{"radlib; hit"}, name: "radlib", member: "radlib; hit", ok: true},
		{lines: []string{`"radlib";hit`}, name: "radlib", member: `"radlib";hit`, ok: true},
		{lines: []string{"radlib"}, name: "radlib", member: "radlib", ok: true},
		// RFC 9651: no whitespace between an item and its parameters.
		{lines: []string{"radlib ; hit"}, name: "radlib", restSameAs: true},
		{lines: []string{"radlib\t;hit"}, name: "radlib", restSameAs: true},
		{lines: []string{"radlib, a"}, name: "radlib", member: "radlib", ok: true, rest: []string{"a"}},
		{lines: []string{" ,radlib ,a ,b"}, name: "radlib", member: "radlib", ok: true, rest: []string{",a ,b"}},
		{lines: []string{"a ,  radlib;x=1  , b"}, name: "radlib", member: "radlib;x=1", ok: true, rest: []string{"a , b"}},
		{lines: []string{`a; d="x `, `y", radlib`}, name: "radlib", member: "radlib", ok: true, rest: []string{`a; d="x , y"`}},
		{lines: []string{"a, radlib; hit, b"}, name: "radlib", member: "radlib; hit", ok: true, rest: []string{"a, b"}},
		{lines: []string{"radlib; fwd=miss", "radlib; hit"}, name: "radlib", member: "radlib; hit", ok: true, rest: []string{"radlib; fwd=miss"}},
		{lines: []string{`x; detail="radlib, y", z`}, name: "radlib", restSameAs: true},
		{lines: []string{"radlibx; hit", "Radlib", "radlib/x", `"radlib\"`}, name: "radlib", restSameAs: true},
		{lines: []string{`"a\"b"; hit`}, name: `a"b`, member: `"a\"b"; hit`, ok: true},
		{lines: []string{"a:b/c*"}, name: "a:b/c*", member: "a:b/c*", ok: true},
	} {
		h := http.Header{}
		for _, l := range tc.lines {
			h.Add("Cache-Status", l)
		}
		before := strings.Join(h.Values("Cache-Status"), "|")
		pm, pok := CacheStatusMember(h, tc.name)
		if strings.Join(h.Values("Cache-Status"), "|") != before {
			t.Errorf("%q: CacheStatusMember changed h", tc.lines)
		}
		m, ok := CutCacheStatus(h, tc.name)
		if pm != m || pok != ok {
			t.Errorf("%q: CacheStatusMember %q %v, CutCacheStatus %q %v", tc.lines, pm, pok, m, ok)
		}
		if m != tc.member || ok != tc.ok {
			t.Errorf("%q: got %q %v", tc.lines, m, ok)
			continue
		}
		got := h.Values("Cache-Status")
		switch {
		case tc.restSameAs:
			if strings.Join(got, "|") != before {
				t.Errorf("%q: changed to %q", tc.lines, got)
			}
		case ok && strings.Join(got, "|") != strings.Join(tc.rest, "|"):
			t.Errorf("%q: rest %q, want %q", tc.lines, got, tc.rest)
		}
	}
}

// checkCut appends this cache's member to the field lines, cuts it again,
// and checks that the field is the combined input again (absent when the
// input was blank or had an unterminated string).
func checkCut(t *testing.T, lines ...string) {
	h := http.Header{"Cache-Status": lines}
	var nonBlank []string
	for _, l := range lines {
		if strings.Trim(l, " \t") != "" {
			nonBlank = append(nonBlank, l)
		}
	}
	want := strings.Trim(strings.Join(nonBlank, ", "), " \t")
	if _, closed := splitList(want); !closed {
		want = ""
	}
	appendCacheStatus(h, "radlib; hit")
	if v := h.Values("Cache-Status"); len(v) != 1 || !strings.HasSuffix(v[0], "radlib; hit") {
		t.Fatalf("append %q -> %q", lines, v)
	}
	if m, ok := CacheStatusMember(h, CacheStatusName); !ok || m != "radlib; hit" {
		t.Fatalf("%q: member %q %v (field %q)", lines, m, ok, h.Values("Cache-Status"))
	}
	m, ok := CutCacheStatus(h, CacheStatusName)
	if !ok || m != "radlib; hit" {
		t.Fatalf("%q: cut %q %v (field %q)", lines, m, ok, h.Values("Cache-Status"))
	}
	got := h.Values("Cache-Status")
	switch {
	case want == "" && len(got) != 0:
		t.Fatalf("%q: field %q, want none", lines, got)
	case want != "" && (len(got) != 1 || got[0] != want):
		t.Fatalf("%q: field %q, want %q", lines, got, want)
	}
}

func FuzzCutCacheStatus(f *testing.F) {
	for _, s := range []string{"", " ", ",", "radlib; hit", `a, "radlib"; x="1,2", radlib`, `a; d="\"`, "radlib,,radlib", `("a" b), radlib;x=?1`, "a,", "\t,a , "} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) { checkCut(t, s) })
}

func FuzzCutCacheStatusLines(f *testing.F) {
	for _, s := range [][2]string{{"", ""}, {"a", "b"}, {`a; d="x `, `y"`}, {"  ", "radlib; hit"}, {`"`, `"`}, {"a,", ",b"}} {
		f.Add(s[0], s[1])
	}
	f.Fuzz(func(t *testing.T, a, b string) { checkCut(t, a, b) })
}

// TestCacheStatusMembers checks the exact field on each path.
func TestCacheStatusMembers(t *testing.T) {
	up := "Up; fwd=miss"
	waitConds := func(e *env) {
		deadline := time.Now().Add(testutil.Scale(2 * time.Second))
		for e.conds.Load() == 0 && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
		}
	}
	for _, tc := range []struct {
		name string
		cc   string
		run  func(e *env, fail *atomic.Bool) *http.Response
		want string
	}{
		{"stale-while-revalidate", "max-age=1, stale-while-revalidate=60", func(e *env, _ *atomic.Bool) *http.Response {
			e.get("/")
			e.clk.advance(5 * time.Second)
			resp, _ := e.get("/")
			waitConds(e)
			return resp
		}, up + ", radlib; hit; detail=stale-while-revalidate"},
		{"stale-if-error", "max-age=1, stale-if-error=60", func(e *env, fail *atomic.Bool) *http.Response {
			e.get("/")
			fail.Store(true)
			e.clk.advance(5 * time.Second)
			resp, _ := e.get("/")
			return resp
		}, up + ", radlib; hit; detail=stale-if-error"},
		{"error past stale-if-error", "max-age=1, stale-if-error=1", func(e *env, fail *atomic.Bool) *http.Response {
			e.get("/")
			fail.Store(true)
			e.clk.advance(time.Minute)
			resp, _ := e.get("/")
			return resp
		}, "Err; fwd=miss, radlib; fwd=stale"},
		{"range bypass", "max-age=60", func(e *env, _ *atomic.Bool) *http.Response {
			resp, _ := e.get("/", "Range", "bytes=0-1")
			return resp
		}, up + ", radlib; fwd=bypass"},
		{"no-store bypass", "max-age=60", func(e *env, _ *atomic.Bool) *http.Response {
			resp, _ := e.get("/", "Cache-Control", "no-store")
			return resp
		}, up + ", radlib; fwd=bypass"},
		{"200 replaces entry", "max-age=1", func(e *env, _ *atomic.Bool) *http.Response {
			e.get("/")
			e.clk.advance(5 * time.Second)
			resp, b := e.get("/") // the ETag changed: a full 200
			if b != "body-2" {
				e.t.Fatal(b)
			}
			return resp
		}, up + ", radlib; fwd=stale; stored"},
		{"head hit", "max-age=60", func(e *env, _ *atomic.Bool) *http.Response {
			e.get("/")
			resp, _ := e.do(e.t.Context(), "HEAD", "/")
			return resp
		}, up + ", radlib; hit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var fail atomic.Bool
			e := newEnv(t, nil, func(e *env, w http.ResponseWriter, r *http.Request) {
				if fail.Load() {
					w.Header().Set("Cache-Status", "Err; fwd=miss")
					w.WriteHeader(503)
					return
				}
				n := e.hits.Load()
				w.Header().Set("ETag", `"v`+strconv.Itoa(int(n))+`"`)
				w.Header().Set("Cache-Control", tc.cc)
				w.Header().Set("Cache-Status", up)
				if r.Header.Get("If-None-Match") == `"v`+strconv.Itoa(int(n))+`"` {
					w.WriteHeader(304)
					return
				}
				io.WriteString(w, "body-"+strconv.Itoa(int(n)))
			})
			cacheStatus(t, tc.run(e, &fail), tc.want)
		})
	}
}
