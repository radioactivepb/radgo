//go:build darwin || linux

package ffi

// cbSlotSize is the size of one callback entry point: CALL rel32.
const cbSlotSize = 5
