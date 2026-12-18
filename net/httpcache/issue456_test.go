package httpcache

import (
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

type rt456 func(*http.Request) (*http.Response, error)

func (f rt456) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func resp456(req *http.Request, code int, h map[string]string, body string) *http.Response {
	hd := http.Header{}
	for k, v := range h {
		hd.Set(k, v)
	}
	return &http.Response{StatusCode: code, Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1, Header: hd,
		Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body)), Request: req}
}

// A 304 for one Vary variant must not update the entry another variant
// stored while the revalidation was in flight (#456).
func TestIssue456RevalidateRace(t *testing.T) {
	for _, tc := range []struct {
		name  string
		store func(t *testing.T) Store
	}{
		{"memory", func(*testing.T) Store { return &MemoryStore{} }},
		{"disk", func(t *testing.T) Store { return &DiskStore{Dir: t.TempDir()} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
			var mu sync.Mutex
			clock := func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
			gate := make(chan struct{})
			entered := make(chan struct{})
			base := rt456(func(r *http.Request) (*http.Response, error) {
				lang := r.Header.Get("Accept-Language")
				h := map[string]string{"Cache-Control": "max-age=10", "Vary": "Accept-Language", "Content-Language": lang,
					"ETag": `"` + lang + `"`, "Date": clock().Format(http.TimeFormat)}
				if r.Header.Get("If-None-Match") == `"en"` {
					close(entered)
					<-gate
					return resp456(r, 304, h, ""), nil
				}
				if lang == "en" {
					return resp456(r, 200, h, "hello"), nil
				}
				return resp456(r, 200, h, "bonjour tout le monde"), nil
			})
			tr := &Transport{Base: base, Store: tc.store(t), Now: clock}
			defer tr.Close()
			get := func(lang string) string {
				req, _ := http.NewRequest("GET", "http://x/", nil)
				req.Header.Set("Accept-Language", lang)
				resp, err := tr.RoundTrip(req)
				if err != nil {
					t.Error(err)
					return ""
				}
				b, _ := io.ReadAll(resp.Body)
				resp.Body.Close()
				if resp.ContentLength >= 0 && resp.ContentLength != int64(len(b)) {
					t.Errorf("%s: ContentLength %d, body %d bytes", lang, resp.ContentLength, len(b))
				}
				return string(b)
			}
			get("en")
			mu.Lock()
			now = now.Add(time.Minute) // stale
			mu.Unlock()
			done := make(chan string)
			go func() { done <- get("en") }() // revalidates; blocked in Base
			<-entered
			if b := get("fr"); b != "bonjour tout le monde" {
				t.Fatalf("fr: %q", b)
			}
			close(gate)
			if b := <-done; b != "hello" {
				t.Fatalf("en revalidated: %q", b)
			}
			if b := get("en"); b != "hello" {
				t.Fatalf("en request served %q (fr body with en headers)", b)
			}
			if b := get("fr"); b != "bonjour tout le monde" {
				t.Fatalf("fr after: %q", b)
			}
		})
	}
}
