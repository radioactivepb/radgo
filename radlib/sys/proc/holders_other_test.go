//go:build !linux && !darwin

package proc

import (
	"context"
	"errors"
	"testing"
)

func TestHoldersUnsupported(t *testing.T) {
	h, complete, err := Holders(context.Background(), t.TempDir())
	if !errors.Is(err, errors.ErrUnsupported) || h != nil || complete {
		t.Errorf("Holders = %v, %v, %v", h, complete, err)
	}
}
