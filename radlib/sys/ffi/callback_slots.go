//go:build (darwin && (amd64 || arm64)) || (linux && (amd64 || arm64))

package ffi

// cbslots is the table of MaxCallbacks entry points; see
// callback_$GOOS_$GOARCH.s.
func cbslots()

var cbslotsABI0 uintptr // set in assembly

const callbacksSupported = true

var errCallbackUnsupported error

func cbSlotAddr(i int) uintptr { return cbslotsABI0 + uintptr(i)*cbSlotSize }
