//go:build (linux && (amd64 || arm64 || 386)) || darwin

package ffi

// RTLD_DEFAULT is a Library on every system, so that RTLD_DEFAULT.Sym
// works and code for macOS and Linux can be written once. This does not
// compile while it is a uintptr on one of them.
var _ func(string) (uintptr, error) = RTLD_DEFAULT.Sym
