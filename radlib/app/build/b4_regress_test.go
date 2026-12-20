package build

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
)

// redirectTransport answers every https request with a 307 to the same
// path over plain http on the same host, and records what reaches http.
type redirectTransport struct {
	mu       sync.Mutex
	httpAuth []string // Authorization headers sent over plain http
}

func (rt *redirectTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body != nil {
		io.Copy(io.Discard, req.Body)
		req.Body.Close()
	}
	if req.URL.Scheme == "https" {
		u := *req.URL
		u.Scheme = "http"
		h := http.Header{"Location": {u.String()}}
		return &http.Response{StatusCode: 307, Status: "307 Temporary Redirect", Header: h,
			Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
	}
	rt.mu.Lock()
	rt.httpAuth = append(rt.httpAuth, req.Method+" "+req.URL.String()+" Authorization="+req.Header.Get("Authorization"))
	rt.mu.Unlock()
	return &http.Response{StatusCode: 404, Status: "404 Not Found", Header: http.Header{},
		Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
}

// Publish checks only the first URL with secureURL; http.DefaultClient
// then follows an https -> http redirect on the same host and keeps the
// Authorization header, so the release token crosses the network in the
// clear (audit S2, v0.5.0, never fixed).
func TestB4PublishRedirectToHTTPLeaksToken(t *testing.T) {
	rt := &redirectTransport{}
	old := http.DefaultTransport
	http.DefaultTransport = rt
	defer func() { http.DefaultTransport = old }()

	b, _ := newTest(t, t.TempDir(), "p")
	b.Publish("p", &ForgejoRelease{Server: "https://forge.example", Repo: "me/app", Tag: "v1", Token: "secret-token"})
	err := b.Run(context.Background())
	t.Logf("Run: %v", err)
	rt.mu.Lock()
	defer rt.mu.Unlock()
	for _, r := range rt.httpAuth {
		if strings.Contains(r, "secret-token") {
			t.Errorf("token sent over plain http after a redirect: %s", r)
		}
	}
}
