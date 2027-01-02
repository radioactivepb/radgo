//go:build amd64 || arm64

package main

import (
	"image"
	"os"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/vulkan"
)

// openCard opens the card whose name RADUI_GPU_TEST is a part of, or the
// best one if that is empty or "need".
func openCard(tb testing.TB) *vulkan.Device {
	o := vulkan.Options{Software: true, Name: os.Getenv("RADUI_GPU_TEST")}
	if o.Name == "need" {
		o.Name = ""
	}
	d, err := vulkan.Open(o)
	if err != nil {
		tb.Skip(err)
	}
	return d
}

// BenchmarkResize is how long a window waits for a picture of a new size
// that the compositor can show.
func BenchmarkResize(b *testing.B) {
	d := openCard(b)
	defer d.Close()
	mods, err := d.Modifiers(device.BGRA8)
	if err != nil {
		b.Skip(err)
	}
	n := 0
	for b.Loop() {
		n++
		size := image.Pt(speedW-n%64, speedH-n%32)
		s, err := d.NewShared(device.BGRA8, size.X, size.Y, mods)
		if err != nil {
			b.Skip(err)
		}
		s.Free()
	}
}

var began = time.Now()

// now returns the time on a clock that is good for short times.
func now() time.Duration { return time.Since(began) }
