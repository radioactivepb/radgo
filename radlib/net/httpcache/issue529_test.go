package httpcache

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// RFC 9111 5.2.2.2: once a must-revalidate response is stale it must not
// be reused until the origin has validated it, so stale-while-revalidate
// and stale-if-error do not apply to it (#529).
func TestIssue529MustRevalidateBeatsStaleExtensions(t *testing.T) {
	errDown := errors.New("origin down")
	for _, tc := range []struct {
		name string
		cc   string
		// second answers the request made once the entry is stale.
		second     func(req *http.Request) (*http.Response, error)
		wantCode   int // 0: want errDown
		wantBody   string
		wantStatus string
	}{
		{"swr, origin validates", "max-age=1, must-revalidate, stale-while-revalidate=600",
			func(req *http.Request) (*http.Response, error) {
				return resp456(req, 304, map[string]string{"ETag": `"v1"`}, ""), nil
			}, 200, "balance: 100", "radlib; fwd=stale; fwd-status=304"},
		{"swr, origin changed", "max-age=1, must-revalidate, stale-while-revalidate=600",
			func(req *http.Request) (*http.Response, error) {
				return resp456(req, 200, map[string]string{"Cache-Control": "max-age=1", "ETag": `"v2"`}, "balance: 0"), nil
			}, 200, "balance: 0", "radlib; fwd=stale; stored"},
		{"swr, origin 503", "max-age=1, must-revalidate, stale-while-revalidate=600",
			func(req *http.Request) (*http.Response, error) {
				return resp456(req, 503, nil, "down"), nil
			}, 503, "down", "radlib; fwd=stale"},
		{"sie, origin 503", "max-age=1, must-revalidate, stale-if-error=600",
			func(req *http.Request) (*http.Response, error) {
				return resp456(req, 503, nil, "down"), nil
			}, 503, "down", "radlib; fwd=stale"},
		{"sie, origin unreachable", "max-age=1, must-revalidate, stale-if-error=600",
			func(req *http.Request) (*http.Response, error) { return nil, errDown }, 0, "", ""},
		{"both, origin unreachable", "max-age=1, stale-while-revalidate=600, stale-if-error=600, must-revalidate",
			func(req *http.Request) (*http.Response, error) { return nil, errDown }, 0, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var hits atomic.Int32
			clk := &clock{base: time.Now()}
			tr := &Transport{
				Now: clk.now,
				Base: rt456(func(req *http.Request) (*http.Response, error) {
					if hits.Add(1) == 1 {
						return resp456(req, 200, map[string]string{"Cache-Control": tc.cc, "ETag": `"v1"`}, "balance: 100"), nil
					}
					if req.Header.Get("If-None-Match") != `"v1"` {
						t.Errorf("request for the stale entry is not conditional: %v", req.Header)
					}
					return tc.second(req)
				}),
			}
			defer tr.Close()
			get := func() (*http.Response, string, error) {
				req, _ := http.NewRequest("GET", "http://example.test/account", nil)
				resp, err := tr.RoundTrip(req)
				if err != nil {
					return nil, "", err
				}
				defer resp.Body.Close()
				b, _ := io.ReadAll(resp.Body)
				return resp, string(b), nil
			}
			if _, body, err := get(); err != nil || body != "balance: 100" {
				t.Fatalf("first request: %q, %v", body, err)
			}
			clk.advance(10 * time.Second) // stale, inside both windows
			resp, body, err := get()
			if hits.Load() != 2 {
				t.Fatalf("%d requests reached the origin before the answer, want 2 (validate first)", hits.Load())
			}
			if tc.wantCode == 0 {
				if !errors.Is(err, errDown) {
					t.Fatalf("got %v, %q; want the origin's error", err, body)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			status := resp.Header.Get("Cache-Status")
			if resp.StatusCode != tc.wantCode || body != tc.wantBody || status != tc.wantStatus {
				t.Errorf("got %d %q (Cache-Status %q), want %d %q (%q)", resp.StatusCode, body, status, tc.wantCode, tc.wantBody, tc.wantStatus)
			}
			if strings.Contains(status, "detail=stale") {
				t.Errorf("stale must-revalidate response reused without validation: Cache-Status %q", status)
			}
		})
	}
}

// Without must-revalidate both extensions still apply.
func TestIssue529StaleExtensionsStillWork(t *testing.T) {
	for _, tc := range []struct{ cc, want string }{
		{"max-age=1, stale-while-revalidate=600", "radlib; hit; detail=stale-while-revalidate"},
		{"max-age=1, stale-if-error=600", "radlib; hit; detail=stale-if-error"},
	} {
		var hits atomic.Int32
		// The stale-while-revalidate case starts a background
		// revalidation that reads the clock while the loop advances it,
		// so the clock must be safe for concurrent use.
		clk := &clock{base: time.Now()}
		tr := &Transport{
			Now: clk.now,
			Base: rt456(func(req *http.Request) (*http.Response, error) {
				if hits.Add(1) == 1 {
					return resp456(req, 200, map[string]string{"Cache-Control": tc.cc, "ETag": `"v1"`}, "balance: 100"), nil
				}
				return resp456(req, 503, nil, "down"), nil
			}),
		}
		for i := 0; i < 2; i++ {
			req, _ := http.NewRequest("GET", "http://example.test/account", nil)
			resp, err := tr.RoundTrip(req)
			if err != nil {
				t.Fatal(err)
			}
			b, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if i == 1 && (string(b) != "balance: 100" || resp.Header.Get("Cache-Status") != tc.want) {
				t.Errorf("%s: got %q (Cache-Status %q), want the stored response (%q)", tc.cc, b, resp.Header.Get("Cache-Status"), tc.want)
			}
			clk.advance(10 * time.Second)
		}
		tr.Close()
	}
}
