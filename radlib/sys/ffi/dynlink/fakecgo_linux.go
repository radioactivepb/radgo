//go:build linux && (amd64 || arm64 || 386) && !cgo

// Adapted: from the Go runtime's runtime/cgo, Go 1.24.7 (BSD-style
// license; see NOTICE for the parts and the license text).

package dynlink

import (
	_ "unsafe" // for go:linkname

	"git.radon.win/radon/radlib-go/v2/sys/ffi/internal/dl"
)

// The libc functions the shim calls are imported in libc_linux_$GOARCH.go.

// Tell the runtime that cgo is present (runtime/cgo/iscgo.go does the same).
//
//go:linkname _iscgo runtime.iscgo
var _iscgo bool = true

// runtime.main calls set_crosscall2 when iscgo is set; without callbacks
// from C there is nothing to publish.
//
//go:linkname _set_crosscall2 runtime.set_crosscall2
var _set_crosscall2 = setCrosscall2

func setCrosscall2() {}

// x_cgo_init stores setg_gcc here; threadentry uses it.
var setgGCC uintptr

// The runtime's setenv hooks (runtime/env_posix.go), pointing at the
// assembly through these byte symbols as runtime/cgo/setenv.go does.
//
//go:linkname x_cgo_setenv_tr x_cgo_setenv_tr
//go:linkname x_cgo_unsetenv_tr x_cgo_unsetenv_tr
//go:linkname _cgo_setenv runtime._cgo_setenv
//go:linkname _cgo_unsetenv runtime._cgo_unsetenv
var x_cgo_setenv_tr, x_cgo_unsetenv_tr byte
var _cgo_setenv = &x_cgo_setenv_tr
var _cgo_unsetenv = &x_cgo_unsetenv_tr

// Set by loader_linux_$GOARCH.s: PLT entries of the loader functions.
var dlopenAddr, dlsymAddr, dlerrorAddr, errnoAddr uintptr

func init() {
	dl.Dlopen, dl.Dlsym, dl.Dlerror, dl.ErrnoLocation = dlopenAddr, dlsymAddr, dlerrorAddr, errnoAddr
	dl.Loader = "fake cgo"
}
