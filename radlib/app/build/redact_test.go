package build

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A password in RuntimeURL or in a release server's address is not in the
// log or an error.
func TestMessagesHidePassword(t *testing.T) {
	ts := httptest.NewServer(http.NotFoundHandler())
	defer ts.Close()
	b, _ := newTest(t, t.TempDir(), "x")
	var log bytes.Buffer
	r := &Run{b: b, Stderr: &log}
	for _, u := range []string{strings.Replace(ts.URL, "http://", "http://me:s3cret@", 1) + "/%s", "https://me:s3cret%%zz@localhost/%s"} {
		_, err := b.appImageRuntime(context.Background(), r, &AppImageOptions{RuntimeURL: u}, "x86_64")
		if err == nil || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("%v", err)
		}
	}
	if s := log.String(); !strings.Contains(s, "downloading") || strings.Contains(s, "s3cret") {
		t.Errorf("log: %q", s)
	}
	if err := secureURL("https://me:s3cret%zz@localhost/"); err == nil || strings.Contains(err.Error(), "s3cret") {
		t.Errorf("%v", err)
	}
}
