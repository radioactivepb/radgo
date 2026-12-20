//go:build linux && 386

package ffi

import "git.radon.win/radon/radgo/radlib/internal/errs"

// No callback entry points on 386: a cdecl function returning float or
// double leaves it in x87 st0, and one returning a struct pops the
// hidden result pointer, so the entry point would need the signature.
const callbacksSupported = false

var errCallbackUnsupported = errs.Unsupported("ffi: callbacks are not supported on linux/386")

func cbSlotAddr(int) uintptr { return 0 }
