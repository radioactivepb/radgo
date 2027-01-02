package darwin

import (
	"encoding/binary"
	"errors"
	"runtime"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
)

// CFRelease releases a Core Foundation object.
func CFRelease(p uintptr) {
	if p != 0 {
		ffi.Call(Func("CFRelease"), p)
	}
}

// cfNumber32 returns a new CFNumber holding v.
func cfNumber32(v int32) uintptr {
	const kCFNumberSInt32Type = 3
	n := v
	r := ffi.Call(Func("CFNumberCreate"), 0, kCFNumberSInt32Type, uintptr(unsafe.Pointer(&n)))
	runtime.KeepAlive(&n)
	return r
}

// Surface is an IOSurface: memory shared with the window server, which a
// CALayer can show directly as its contents. The pixel format is BGRA,
// premultiplied, matching gfx.Surface.
type Surface struct {
	Ref    uintptr // IOSurfaceRef
	W, H   int
	Stride int // bytes per row, possibly padded
}

// NewSurface creates a w×h BGRA surface (w and h in pixels). The caller
// owns it and frees it with Release. It returns an error for a size that
// is not positive or when the system cannot create the surface.
func NewSurface(w, h int) (*Surface, error) { return newSurface(w, h, 4, "BGRA", "kCGColorSpaceSRGB") }

// NewWideSurface creates a surface like NewSurface, but with numbers of 16
// bits that have a fraction: red, green, blue and alpha, premultiplied, 8 bytes
// for each pixel. They stand for the same colours as the bytes of NewSurface
// divided by 255, and go on above 1 for what is brighter than white, and below 0
// for colours outside of sRGB.
//
// Experimental: new in 1.5.
func NewWideSurface(w, h int) (*Surface, error) {
	return newSurface(w, h, 8, "RGhA", "kCGColorSpaceExtendedSRGB")
}

func newSurface(w, h, pixel int, format, space string) (*Surface, error) {
	if w <= 0 || h <= 0 {
		return nil, errors.New("darwin: empty surface")
	}
	keys := []string{"IOSurfaceWidth", "IOSurfaceHeight", "IOSurfaceBytesPerElement", "IOSurfacePixelFormat"}
	vals := []int32{int32(w), int32(h), int32(pixel), int32(binary.BigEndian.Uint32([]byte(format)))}
	dict := ffi.Call(Func("CFDictionaryCreateMutable"), 0, 0,
		Symbol("kCFTypeDictionaryKeyCallBacks"), Symbol("kCFTypeDictionaryValueCallBacks"))
	if dict == 0 {
		return nil, errors.New("darwin: CFDictionaryCreateMutable failed")
	}
	defer CFRelease(dict)
	for i, k := range keys {
		key := Global("k" + k) // CFStringRef constants exported by IOSurface
		if key == 0 {
			return nil, errors.New("darwin: missing k" + k)
		}
		num := cfNumber32(vals[i])
		ffi.Call(Func("CFDictionarySetValue"), dict, uintptr(key), num)
		CFRelease(num)
	}
	ref := ffi.Call(Func("IOSurfaceCreate"), dict)
	if ref == 0 {
		return nil, errors.New("darwin: IOSurfaceCreate failed")
	}
	setColorSpace(ref, space)
	stride := int(ffi.Call(Func("IOSurfaceGetBytesPerRow"), ref))
	return &Surface{Ref: ref, W: w, H: h, Stride: stride}, nil
}

// setColorSpace says what the pixels of the IOSurface ref mean. Without a colour
// space the window server shows them in the display's own, which on the
// wide-gamut displays of Macs makes every colour too strong.
func setColorSpace(ref uintptr, space string) {
	key, name := Global("kIOSurfaceColorSpace"), Global(space)
	create, list, set := Func("CGColorSpaceCreateWithName"), Func("CGColorSpaceCopyPropertyList"), Func("IOSurfaceSetValue")
	if key == 0 || name == 0 || create == 0 || list == 0 || set == 0 {
		return
	}
	cs := ffi.Call(create, uintptr(name))
	if cs == 0 {
		return
	}
	defer CFRelease(cs)
	if pl := ffi.Call(list, cs); pl != 0 {
		ffi.Call(set, ref, uintptr(key), pl)
		CFRelease(pl)
	}
}

// Lock maps the surface for CPU access and returns its pixels, valid
// until Unlock. The slice is Stride*H bytes and must not be used after
// Unlock or Release. It returns an error if the system cannot map the
// surface.
func (s *Surface) Lock() ([]byte, error) {
	if r := int32(ffi.Call(Func("IOSurfaceLock"), s.Ref, 0, 0)); r != 0 {
		return nil, errors.New("darwin: IOSurfaceLock failed")
	}
	base := ffi.Call(Func("IOSurfaceGetBaseAddress"), s.Ref)
	if base == 0 {
		return nil, errors.New("darwin: IOSurface has no base address")
	}
	return unsafe.Slice((*byte)(unsafe.Add(unsafe.Pointer(nil), base)), s.Stride*s.H), nil
}

// Unlock ends CPU access.
func (s *Surface) Unlock() { ffi.Call(Func("IOSurfaceUnlock"), s.Ref, 0, 0) }

// InUse reports whether the window server still uses the surface (it is
// shown, or about to be).
func (s *Surface) InUse() bool { return ffi.Call(Func("IOSurfaceIsInUse"), s.Ref)&0xff != 0 }

// Release drops the caller's reference to the surface and zeroes Ref. Do
// not use the surface afterwards.
func (s *Surface) Release() {
	CFRelease(s.Ref)
	s.Ref = 0
}
