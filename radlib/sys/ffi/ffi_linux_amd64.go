//go:build linux && amd64

package ffi

// intRegs is the number of integer argument registers: rdi, rsi, rdx,
// rcx, r8 and r9 in the System V AMD64 ABI.
const intRegs = 6
