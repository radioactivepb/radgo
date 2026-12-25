package doh

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"git.radon.win/radon/radgo/radlib/net/dnsmsg"
)

// serverWords answers every request with status, its own words after it.
func serverWords(status int) http.RoundTripper {
	return statusFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: status, Status: fmt.Sprintf("%d \x1b[31mpay at example.invalid", status),
			Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1, Header: http.Header{}, Body: http.NoBody, Request: r}, nil
	})
}

type statusFunc func(*http.Request) (*http.Response, error)

func (f statusFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestStatusTextIsNotTheServers(t *testing.T) {
	r := &Resolver{URL: "https://doh.test/dns-query", Client: &http.Client{Transport: serverWords(404)}}
	_, err := r.Query(context.Background(), "example.test", dnsmsg.TypeA)
	if err == nil || err.Error() != "doh: server returned 404 Not Found" {
		t.Fatalf("error %q", err)
	}
}
