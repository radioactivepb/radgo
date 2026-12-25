package doh

import (
	"context"
	"strings"
	"testing"
)

func TestErrorHidesPassword(t *testing.T) {
	r := &Resolver{URL: "https://me:s3cret%zz@localhost/dns-query"}
	_, err := r.Exchange(context.Background(), make([]byte, 12))
	if err == nil || strings.Contains(err.Error(), "s3cret") {
		t.Errorf("%v", err)
	}
}
