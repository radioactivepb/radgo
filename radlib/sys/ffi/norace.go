//go:build !race && (darwin || (linux && (amd64 || arm64 || 386)))

package ffi

const raceEnabled = false
