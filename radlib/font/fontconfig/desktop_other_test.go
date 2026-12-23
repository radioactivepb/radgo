//go:build !unix || darwin || ios

package fontconfig

import (
	"context"
	"errors"
	"testing"
)

func TestReadDesktopUnsupported(t *testing.T) {
	d, err := ReadDesktop(context.Background(), nil)
	if !errors.Is(err, errors.ErrUnsupported) || d == nil {
		t.Errorf("ReadDesktop = %v, %v", d, err)
	}
}
