//go:build linux && (amd64 || arm64 || 386) && !cgo && go1.28 && !ffi_unverified_go

package dynlink

// The fake-cgo shim has not been checked against this Go release. Run
// rc-check.sh with -tags ffi_unverified_go, then add the release to
// Verified and move this guard to the next release.
var _ = fake_cgo_not_verified_for_this_Go_release_see_rc_check_sh
