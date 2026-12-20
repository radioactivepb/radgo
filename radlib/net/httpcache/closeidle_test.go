package httpcache

import (
	"net/http"
	"testing"
)

type idleCounter struct {
	http.RoundTripper
	n int
}

func (c *idleCounter) CloseIdleConnections() { c.n++ }

// TestCloseIdleConnections: http.Client.CloseIdleConnections reaches Base
// through the cache (api-review/radlib.md).
func TestCloseIdleConnections(t *testing.T) {
	base := &idleCounter{RoundTripper: http.DefaultTransport}
	c := &http.Client{Transport: &Transport{Base: base}}
	c.CloseIdleConnections()
	if base.n != 1 {
		t.Fatalf("Base.CloseIdleConnections called %d times", base.n)
	}
	// A Base without the method is fine.
	(&Transport{Base: roundTripFunc(nil)}).CloseIdleConnections()
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
