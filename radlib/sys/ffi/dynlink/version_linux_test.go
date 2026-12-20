//go:build linux && (amd64 || arm64 || (386 && dynlink386)) && !ffi_unverified_go

package dynlink_test

import (
	"runtime"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/sys/ffi/dynlink"
)

// TestGoVersion fails loudly on a Go release the shim has not been
// verified with (see rc-check.sh), rather than letting it crash later.
func TestGoVersion(t *testing.T) {
	v := runtime.Version()
	for _, ok := range dynlink.Verified {
		if v == ok || strings.HasPrefix(v, ok+".") {
			return
		}
	}
	t.Fatalf("sys/ffi/dynlink is not verified for %s (verified: %v); run sys/ffi/dynlink/rc-check.sh %s before using this Go release", v, dynlink.Verified, v)
}
