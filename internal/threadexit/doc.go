// Package threadexit keeps an OS thread from ending where that ends the
// process: a windows/386 program under the x86 emulation of Windows on
// ARM dies with status 0xC0000409, and says nothing, when one of its
// threads exits (golang/go#84216, radgo #47). The Go runtime ends a
// thread when a goroutine returns while locked to it, which code does on
// purpose with a thread whose state it changed. Such code calls Unlock or
// Park as its last step. Elsewhere both do nothing.
//
// Neither may run on a panic: Park would keep the program from crashing.
package threadexit
