//go:build darwin || linux

package ffi

// cbSlotSize is the size of one callback entry point: MOVD R30, R12;
// BL cbcommon.
const cbSlotSize = 8
