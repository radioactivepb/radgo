//go:build linux && (amd64 || arm64 || 386) && cgo

package dynlink

/*
#include <dlfcn.h>
#include <errno.h>

static void *dynlink_dlopen(void) { return (void *)dlopen; }
static void *dynlink_dlsym(void) { return (void *)dlsym; }
static void *dynlink_dlerror(void) { return (void *)dlerror; }
static void *dynlink_errno(void) { return (void *)__errno_location; }
*/
import "C"

import (
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/ffi/internal/dl"
)

// With CGO_ENABLED=1, real cgo provides the loader and the runtime hooks
// (runtime/cgo); the fake-cgo files are not built.
func init() {
	dl.Dlopen = uintptr(unsafe.Pointer(C.dynlink_dlopen()))
	dl.Dlsym = uintptr(unsafe.Pointer(C.dynlink_dlsym()))
	dl.Dlerror = uintptr(unsafe.Pointer(C.dynlink_dlerror()))
	dl.ErrnoLocation = uintptr(unsafe.Pointer(C.dynlink_errno()))
	dl.Loader = "cgo"
}
