package build

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

type statusFunc func(*http.Request) (*http.Response, error)

func (f statusFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// A refused publish says why, without the server's status words or
// control characters.
func TestPublishErrorText(t *testing.T) {
	client := &http.Client{Transport: statusFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 422, Status: "422 \x1b[31mpay at example.invalid", Header: http.Header{},
			Body: io.NopCloser(strings.NewReader("tag exists\x1b[2J\r\n")), Request: r}, nil
	})}
	c := &forge{rel: &Release{Token: "t"}, client: client}
	req, err := http.NewRequest("POST", "https://example.test/releases", nil)
	if err != nil {
		t.Fatal(err)
	}
	err = c.send(req, "releases", nil)
	if err == nil || err.Error() != "publish: POST releases: 422 Unprocessable Entity: tag exists[2J" {
		t.Fatalf("error %q", err)
	}
}

// So does the download of the AppImage runtime.
func TestRuntimeStatusText(t *testing.T) {
	old := http.DefaultClient.Transport
	defer func() { http.DefaultClient.Transport = old }()
	http.DefaultClient.Transport = statusFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 404, Status: "404 \x1b[31mpay at example.invalid", Header: http.Header{}, Body: http.NoBody, Request: r}, nil
	})
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	b, _ := newTest(t, t.TempDir(), "x")
	_, err := b.appImageRuntime(context.Background(), &Run{b: b, Stderr: io.Discard}, &AppImageOptions{RuntimeURL: "https://example.test/runtime-%s"}, "x86_64")
	if err == nil || err.Error() != "downloading https://example.test/runtime-x86_64: 404 Not Found" {
		t.Fatalf("error %q", err)
	}
}
