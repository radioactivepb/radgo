//go:build !windows

package assoc

import "context"

// ShowDefaultAppsSettings opens the system's default-apps settings on
// Windows; elsewhere it returns ErrUnsupported (RegisterContext sets the
// defaults itself there).
func ShowDefaultAppsSettings(ctx context.Context) error { return ErrUnsupported }
