//go:build darwin

package darwin

import (
	"testing"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
)

// A surface without a colour space is shown in the display's own, too
// strong on a wide-gamut one.
func TestSurfaceIsSRGB(t *testing.T) {
	space(t, NewSurface, 4, "kCGColorSpaceSRGB")
	space(t, NewWideSurface, 8, "kCGColorSpaceExtendedSRGB")
}

// space looks at the colour space of a surface, and at the bytes of a pixel.
func space(t *testing.T, create func(w, h int) (*Surface, error), pixel int, want string) {
	t.Helper()
	if err := Load(); err != nil {
		t.Fatal(err)
	}
	s, err := create(4, 4)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Release()
	if n := ffi.Call(Func("IOSurfaceGetBytesPerElement"), s.Ref); int(n) != pixel || s.Stride < 4*pixel {
		t.Errorf("%d bytes for a pixel, %d for a row", n, s.Stride)
	}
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
	if got := ID(name).GoString(); got != want {
		t.Errorf("colour space %q", got)
	}
}
