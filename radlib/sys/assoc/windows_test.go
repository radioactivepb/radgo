//go:build windows

package assoc

import (
	"context"
	"errors"
	"testing"
)

func TestOpenWindowsArgs(t *testing.T) {
	if err := Open(context.Background(), ""); err == nil {
		t.Error("empty target accepted")
	}
	if err := Open(context.Background(), "a\x00b"); err == nil {
		t.Error("NUL in target accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := Open(ctx, "https://example.com"); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled context: %v", err)
	}
}
