package download

import (
	"context"
	"fmt"
	"net/http"
	"path/filepath"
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
	_, err := File(context.Background(), "http://example.test/f", filepath.Join(t.TempDir(), "f"),
		&Options{Client: &http.Client{Transport: serverWords(404)}})
	if err == nil || !strings.HasSuffix(err.Error(), "download: unexpected status 404 Not Found") {
		t.Fatalf("error %q", err)
	}
}
