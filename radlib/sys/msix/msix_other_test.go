//go:build !windows

package msix_test

import (
	"errors"
	"testing"

	"git.radon.win/radon/radgo/radlib/sys/msix"
)

func TestUnsupported(t *testing.T) {
	if family, ok := msix.PackageIdentity(); ok || family != "" {
		t.Error(family, ok)
	}
	if _, err := msix.AppDataRedirected(); !errors.Is(err, errors.ErrUnsupported) {
		t.Error(err)
	}
	if _, found, err := msix.FindPackage("a_b"); found || !errors.Is(err, errors.ErrUnsupported) {
		t.Error(found, err)
	}
}
