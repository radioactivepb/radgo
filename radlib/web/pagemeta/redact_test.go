package pagemeta

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestErrorsHidePassword(t *testing.T) {
	ts := httptest.NewServer(http.NotFoundHandler())
	defer ts.Close()
	for _, u := range []string{strings.Replace(ts.URL, "http://", "http://me:s3cret@", 1), "http://me:s3cret%zz@localhost/"} {
		_, err := Fetch(context.Background(), u, nil)
		if err == nil || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("%v", err)
		}
	}
}
