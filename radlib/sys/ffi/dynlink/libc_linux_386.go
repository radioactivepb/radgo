//go:build linux && 386 && !cgo

package dynlink

// glibc 2.34+ has dlopen, dlsym and the pthread functions in libc.so.6.
//
// i386 glibc keeps old versions of some of them for binaries from before
// symbol versioning, and ld.so binds an unversioned reference to the
// oldest one: pthread_attr_init@GLIBC_2.0, for one, leaves the stack size
// unset, so new threads got garbage stack bounds. Every function with
// more than one version is pinned to its current default version here.

//go:cgo_import_dynamic _ _ "libc.so.6"
//go:cgo_import_dynamic libc_malloc malloc "libc.so.6"
//go:cgo_import_dynamic libc_free free "libc.so.6"
//go:cgo_import_dynamic libc_abort abort "libc.so.6"
//go:cgo_import_dynamic libc_nanosleep nanosleep "libc.so.6"
//go:cgo_import_dynamic libc_setenv setenv "libc.so.6"
//go:cgo_import_dynamic libc_unsetenv unsetenv "libc.so.6"
//go:cgo_import_dynamic libc_sigfillset sigfillset "libc.so.6"
//go:cgo_import_dynamic libc_pthread_sigmask pthread_sigmask#GLIBC_2.32 "libc.so.6"
//go:cgo_import_dynamic libc_pthread_self pthread_self "libc.so.6"
//go:cgo_import_dynamic libc_pthread_getattr_np pthread_getattr_np#GLIBC_2.32 "libc.so.6"
//go:cgo_import_dynamic libc_pthread_attr_init pthread_attr_init#GLIBC_2.1 "libc.so.6"
//go:cgo_import_dynamic libc_pthread_attr_destroy pthread_attr_destroy "libc.so.6"
//go:cgo_import_dynamic libc_pthread_attr_getstack pthread_attr_getstack#GLIBC_2.34 "libc.so.6"
//go:cgo_import_dynamic libc_pthread_attr_setdetachstate pthread_attr_setdetachstate "libc.so.6"
//go:cgo_import_dynamic libc_pthread_attr_getstacksize pthread_attr_getstacksize#GLIBC_2.34 "libc.so.6"
//go:cgo_import_dynamic libc_pthread_create pthread_create#GLIBC_2.34 "libc.so.6"
//go:cgo_import_dynamic libc_dlopen dlopen#GLIBC_2.34 "libc.so.6"
//go:cgo_import_dynamic libc_dlsym dlsym#GLIBC_2.34 "libc.so.6"
//go:cgo_import_dynamic libc_dlerror dlerror#GLIBC_2.34 "libc.so.6"
//go:cgo_import_dynamic libc___errno_location __errno_location "libc.so.6"
