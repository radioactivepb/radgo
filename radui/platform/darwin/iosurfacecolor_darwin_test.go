//go:build darwin

package darwin

import (
	"testing"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
)

// A surface without a colour space is shown in the display's own, too
// strong on a wide-gamut one.
func TestSurfaceIsSRGB(t *testing.T) {
	if err := Load(); err != nil {
		t.Fatal(err)
	}
	s, err := NewSurface(4, 4)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Release()
	pl := ffi.Call(Func("IOSurfaceCopyValue"), s.Ref, uintptr(Global("kIOSurfaceColorSpace")))
	if pl == 0 {
		t.Fatal("the surface has no colour space")
	}
	defer CFRelease(pl)
	cs := ffi.Call(Func("CGColorSpaceCreateWithPropertyList"), pl)
	if cs == 0 {
		t.Fatal("not a colour space")
	}
	defer CFRelease(cs)
	name := ffi.Call(Func("CGColorSpaceCopyName"), cs)
	if name == 0 {
		t.Fatal("the colour space has no name")
	}
	defer CFRelease(name)
	if got := ID(name).GoString(); got != "kCGColorSpaceSRGB" {
		t.Errorf("colour space %q", got)
	}
}
