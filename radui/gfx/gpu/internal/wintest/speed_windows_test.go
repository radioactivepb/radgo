//go:build amd64 || arm64

package main

import (
	"os"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/d3d11"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/d3d12"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// openCard opens the card whose name RADUI_GPU_TEST is a part of, or the first
// one if that is empty or "need": with Direct3D 12 if RADUI_GPU is d3d12.
func openCard(tb testing.TB) device.Device {
	name := os.Getenv("RADUI_GPU_TEST")
	if name == "need" {
		name = ""
	}
	var d device.Device
	var err error
	if os.Getenv("RADUI_GPU") == "d3d12" {
		d, err = d3d12.Open(d3d12.Options{Software: true, Name: name})
	} else {
		d, err = d3d11.Open(d3d11.Options{Software: true, Name: name})
	}
	if err != nil {
		tb.Skip(err)
	}
	return d
}

var (
	counter   = win32.NewDLL("kernel32.dll").Proc("QueryPerformanceCounter")
	frequency = win32.NewDLL("kernel32.dll").Proc("QueryPerformanceFrequency")
)

// now returns the time on a clock that is good for short times, which that of
// package time isn't on Windows.
func now() time.Duration {
	var n, f int64
	counter.Call(uintptr(unsafe.Pointer(&n)))
	frequency.Call(uintptr(unsafe.Pointer(&f)))
	return time.Duration(float64(n) / float64(f) * float64(time.Second))
}
