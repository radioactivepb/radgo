//go:build !windows

package assoc

import (
	"context"
	"errors"
	"testing"
)

func TestShowDefaultAppsSettingsUnsupported(t *testing.T) {
	if err := ShowDefaultAppsSettings(context.Background()); !errors.Is(err, ErrUnsupported) {
		t.Errorf("err = %v, want ErrUnsupported", err)
	}
}
