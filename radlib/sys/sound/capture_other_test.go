//go:build !linux && !windows && !darwin

package sound

import (
	"context"
	"errors"
	"os"
	"testing"
)

func TestCaptureUnsupported(t *testing.T) {
	if _, err := CaptureProgram(context.Background(), os.Getpid(), nil); !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("the error is %v", err)
	}
}
