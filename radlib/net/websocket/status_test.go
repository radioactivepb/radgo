package websocket

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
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
	d := &Dialer{Transport: serverWords(403)}
	_, _, err := d.Dial(context.Background(), "ws://example.test/")
	if err == nil || !strings.HasSuffix(err.Error(), ": status 403 Forbidden") {
		t.Fatalf("error %q", err)
	}
}
