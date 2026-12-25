//go:build !windows

package msix

import (
	"errors"
	"fmt"
)

func packageIdentity() (string, bool) { return "", false }

func appDataRedirected() (bool, error) {
	return false, fmt.Errorf("msix: %w", errors.ErrUnsupported)
}

func findPackage(string) (Package, bool, error) {
	return Package{}, false, fmt.Errorf("msix: %w", errors.ErrUnsupported)
}
