package sse

import (
	"context"
	"strings"
	"testing"
)

func TestErrorHidesPassword(t *testing.T) {
	c := &Client{}
	err := c.Stream(context.Background(), "http://me:s3cret%zz@localhost/", func(Event) error { return nil })
	if err == nil || strings.Contains(err.Error(), "s3cret") {
		t.Errorf("%v", err)
	}
}
