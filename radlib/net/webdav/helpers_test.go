package webdav

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// rtFunc is an http.RoundTripper made of a function.
type rtFunc func(*http.Request) (*http.Response, error)

func (f rtFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// seen records the requests a fake transport received.
type seen struct {
	mu   sync.Mutex
	reqs []*http.Request
	body []string
}

func (s *seen) add(r *http.Request) {
	var b string
	if r.Body != nil {
		bb, _ := io.ReadAll(r.Body)
		b = string(bb)
	}
	s.mu.Lock()
	s.reqs = append(s.reqs, r)
	s.body = append(s.body, b)
	s.mu.Unlock()
}

func (s *seen) last() (*http.Request, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.reqs) == 0 {
		return nil, ""
	}
	return s.reqs[len(s.reqs)-1], s.body[len(s.body)-1]
}

// fakeClient serves every request, whatever its host, with h, without
// a network. The request body is read before h runs and is available as
// a fresh reader to h.
func fakeClient(h http.HandlerFunc, s *seen) *http.Client {
	return &http.Client{Transport: rtFunc(func(r *http.Request) (*http.Response, error) {
		if s != nil {
			s.add(r)
			_, b := s.last()
			r.Body = io.NopCloser(strings.NewReader(b))
		}
		if r.Body == nil {
			r.Body = http.NoBody // as a real server sees it
		}
		rec := httptest.NewRecorder()
		h(rec, r)
		resp := rec.Result()
		resp.Request = r
		return resp, nil
	})}
}

func newTest(t *testing.T, endpoint string, h http.HandlerFunc, s *seen, o *Options) *Client {
	t.Helper()
	var opt Options
	if o != nil {
		opt = *o
	}
	opt.Client = fakeClient(h, s)
	c, err := New(endpoint, &opt)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func multistatus207(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", `application/xml; charset="utf-8"`)
		w.WriteHeader(207)
		io.WriteString(w, body)
	}
}

var ctx = context.Background()
