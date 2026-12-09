//go:build linux && amd64 && !cgo

package linuxffi

import _ "unsafe" // for go:linkname

// glibc 2.34+ has dlopen, dlsym and the pthread functions in libc.so.6.
//go:cgo_import_dynamic _ _ "libc.so.6"
//go:cgo_import_dynamic libc_malloc malloc "libc.so.6"
//go:cgo_import_dynamic libc_free free "libc.so.6"
//go:cgo_import_dynamic libc_abort abort "libc.so.6"
//go:cgo_import_dynamic libc_setenv setenv "libc.so.6"
//go:cgo_import_dynamic libc_unsetenv unsetenv "libc.so.6"
//go:cgo_import_dynamic libc_sigfillset sigfillset "libc.so.6"
//go:cgo_import_dynamic libc_pthread_sigmask pthread_sigmask "libc.so.6"
//go:cgo_import_dynamic libc_pthread_attr_init pthread_attr_init "libc.so.6"
//go:cgo_import_dynamic libc_pthread_attr_destroy pthread_attr_destroy "libc.so.6"
//go:cgo_import_dynamic libc_pthread_attr_setdetachstate pthread_attr_setdetachstate "libc.so.6"
//go:cgo_import_dynamic libc_pthread_attr_getstacksize pthread_attr_getstacksize "libc.so.6"
//go:cgo_import_dynamic libc_pthread_create pthread_create "libc.so.6"
//go:cgo_import_dynamic libc_dlopen dlopen "libc.so.6"
//go:cgo_import_dynamic libc_dlsym dlsym "libc.so.6"
//go:cgo_import_dynamic libc_dlerror dlerror "libc.so.6"

// Tell the runtime that cgo is present (runtime/cgo/iscgo.go does the same).
//
//go:linkname _iscgo runtime.iscgo
var _iscgo bool = true

// runtime.main calls set_crosscall2 when iscgo is set; without C-to-Go
// callbacks there is nothing to publish.
//
//go:linkname _set_crosscall2 runtime.set_crosscall2
var _set_crosscall2 = setCrosscall2

func setCrosscall2() {}

// x_cgo_init stores setg_gcc here; threadentry uses it.
var setgGCC uintptr

// The runtime's setenv hooks (runtime/env_posix.go). They point at the
// assembly in fakecgo_linux_amd64.s through these byte symbols, the way
// runtime/cgo/setenv.go does it.
//
//go:linkname x_cgo_setenv_tr x_cgo_setenv_tr
//go:linkname x_cgo_unsetenv_tr x_cgo_unsetenv_tr
//go:linkname _cgo_setenv runtime._cgo_setenv
//go:linkname _cgo_unsetenv runtime._cgo_unsetenv
var x_cgo_setenv_tr, x_cgo_unsetenv_tr byte
var _cgo_setenv = &x_cgo_setenv_tr
var _cgo_unsetenv = &x_cgo_unsetenv_tr
