package websocket

import (
	"context"
	"strings"
	"testing"
)

func TestErrorHidesPassword(t *testing.T) {
	_, _, err := (&Dialer{}).Dial(context.Background(), "wss://me:s3cret%zz@localhost/")
	if err == nil || strings.Contains(err.Error(), "s3cret") {
		t.Errorf("%v", err)
	}
}
