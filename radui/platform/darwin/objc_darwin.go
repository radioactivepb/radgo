package darwin

import (
	"fmt"
	"math"
	"runtime"
	"sync"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
)

// ID is an Objective-C object pointer. The zero ID is nil.
type ID uintptr

// SEL is a registered selector.
type SEL uintptr

// Point, Size and Rect are NSPoint, NSSize and NSRect (CGFloat is a
// double on every 64-bit Mac).
type (
	Point struct{ X, Y float64 }
	Size  struct{ W, H float64 }
	Rect  struct {
		Origin Point
		Size   Size
	}
)

// Range is an NSRange: a start and a length, in UTF-16 code units for
// strings.
type Range struct{ Loc, Len uint64 }

// Libraries and the C entry points the bridge uses. They are looked up
// once per process: they are immutable facts about the system, not app
// state, so caching them breaks no isolation between apps.
type libs struct {
	objc, cf, iosurface, carbon, appkit, foundation, quartz ffi.Library

	getClass, registerName, msgSend, msgSendStret uintptr
	poolPush, poolPop                             uintptr
}

var (
	loadOnce sync.Once
	loaded   *libs
	loadErr  error
	selCache sync.Map // string -> SEL
	clsCache sync.Map // string -> ID
	symCache sync.Map // string -> uintptr
)

const (
	pathObjC       = "/usr/lib/libobjc.A.dylib"
	pathCF         = "/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation"
	pathFoundation = "/System/Library/Frameworks/Foundation.framework/Foundation"
	pathAppKit     = "/System/Library/Frameworks/AppKit.framework/AppKit"
	pathQuartz     = "/System/Library/Frameworks/QuartzCore.framework/QuartzCore"
	pathIOSurface  = "/System/Library/Frameworks/IOSurface.framework/IOSurface"
	pathCarbon     = "/System/Library/Frameworks/Carbon.framework/Carbon"
)

// The program is linked with AppKit though Load opens it too. An app gets its
// entry in the system's list of apps while it starts, but only if AppKit is
// loaded by then. Later it has to ask for one, which the App Sandbox forbids,
// and AppKit ends the process.
//
//go:cgo_import_dynamic _ _ "/System/Library/Frameworks/AppKit.framework/Versions/C/AppKit"

// Load opens the system libraries and frameworks. Every other function
// needs it to have succeeded; it is cheap to call again, from any
// goroutine, and returns the same result each time. The error is the
// loader's: a library that cannot be opened.
func Load() error {
	loadOnce.Do(func() {
		l := &libs{}
		open := func(p string) ffi.Library {
			if loadErr != nil {
				return 0
			}
			h, err := ffi.Open(p, ffi.RTLD_NOW|ffi.RTLD_GLOBAL)
			if err != nil {
				loadErr = err
			}
			return h
		}
		l.objc = open(pathObjC)
		l.cf = open(pathCF)
		l.foundation = open(pathFoundation)
		l.appkit = open(pathAppKit)
		l.quartz = open(pathQuartz)
		l.iosurface = open(pathIOSurface)
		l.carbon = open(pathCarbon)
		if loadErr != nil {
			return
		}
		sym := func(lib ffi.Library, name string) uintptr {
			if loadErr != nil {
				return 0
			}
			p, err := lib.Sym(name)
			if err != nil {
				loadErr = err
			}
			return p
		}
		l.getClass = sym(l.objc, "objc_getClass")
		l.registerName = sym(l.objc, "sel_registerName")
		l.msgSend = sym(l.objc, "objc_msgSend")
		if runtime.GOARCH == "amd64" {
			l.msgSendStret = sym(l.objc, "objc_msgSend_stret")
		}
		l.poolPush = sym(l.objc, "objc_autoreleasePoolPush")
		l.poolPop = sym(l.objc, "objc_autoreleasePoolPop")
		if loadErr == nil {
			loaded = l
		}
	})
	return loadErr
}

func must() *libs {
	if loaded == nil {
		panic("darwin: Load has not succeeded")
	}
	return loaded
}

// Class returns the class with the given name, or 0.
func Class(name string) ID {
	if v, ok := clsCache.Load(name); ok {
		return v.(ID)
	}
	b := ffi.CString(name)
	c := ID(ffi.Call(must().getClass, uintptr(unsafe.Pointer(&b[0]))))
	runtime.KeepAlive(b)
	if c != 0 {
		clsCache.Store(name, c)
	}
	return c
}

// Sel returns the selector with the given name.
func Sel(name string) SEL {
	if v, ok := selCache.Load(name); ok {
		return v.(SEL)
	}
	b := ffi.CString(name)
	s := SEL(ffi.Call(must().registerName, uintptr(unsafe.Pointer(&b[0]))))
	runtime.KeepAlive(b)
	selCache.Store(name, s)
	return s
}

// addArgs appends message arguments to f following the C calling
// convention for each type. Supported: ID, SEL, uintptr, int, int32,
// uint32, int64, uint64, bool, float64, unsafe.Pointer, Point, Size, Rect,
// Range.
func addArgs(f *ffi.Frame, args []any) {
	for _, a := range args {
		switch v := a.(type) {
		case ID:
			f.Int(uintptr(v))
		case SEL:
			f.Int(uintptr(v))
		case uintptr:
			f.Int(v)
		case int:
			f.Int(uintptr(v))
		case int32:
			f.Int(uintptr(uint32(v)))
		case uint32:
			f.Int(uintptr(v))
		case int64:
			f.Int(uintptr(v))
		case uint64:
			f.Int(uintptr(v))
		case bool:
			f.Bool(v)
		case float64:
			f.Float(v)
		case unsafe.Pointer:
			f.Ptr(v)
		case Point:
			f.Float(v.X).Float(v.Y)
		case Size:
			f.Float(v.W).Float(v.H)
		case Range:
			// Two integers: two registers on arm64 and amd64.
			f.Int(uintptr(v.Loc)).Int(uintptr(v.Len))
		case Rect:
			// arm64: a homogeneous aggregate of four doubles goes in four
			// floating-point registers. amd64: a 32-byte struct is passed
			// in memory, in stack slots.
			if runtime.GOARCH == "arm64" {
				f.Float(v.Origin.X).Float(v.Origin.Y).Float(v.Size.W).Float(v.Size.H)
			} else {
				for _, d := range [4]float64{v.Origin.X, v.Origin.Y, v.Size.W, v.Size.H} {
					f.Stack(uintptr(math.Float64bits(d)))
				}
			}
		default:
			panic(fmt.Sprintf("darwin: unsupported message argument %T", a))
		}
	}
}

func (id ID) frame(sel string, args []any) *ffi.Frame {
	f := new(ffi.Frame)
	f.Int(uintptr(id)).Int(uintptr(Sel(sel)))
	addArgs(f, args)
	return f
}

func call(f *ffi.Frame, fn uintptr) {
	if err := f.Call(fn); err != nil {
		panic(err)
	}
}

// Send sends a message and returns an object (or any integer-sized)
// result. Sending to nil returns 0, as in Objective-C.
func (id ID) Send(sel string, args ...any) ID {
	if id == 0 {
		return 0
	}
	f := id.frame(sel, args)
	call(f, must().msgSend)
	return ID(f.R0)
}

// SendUint is Send for an integer result.
func (id ID) SendUint(sel string, args ...any) uint64 { return uint64(id.Send(sel, args...)) }

// SendBool is Send for a BOOL result.
func (id ID) SendBool(sel string, args ...any) bool { return id.Send(sel, args...)&0xff != 0 }

// SendFloat is Send for a double (CGFloat) result.
func (id ID) SendFloat(sel string, args ...any) float64 {
	if id == 0 {
		return 0
	}
	f := id.frame(sel, args)
	call(f, must().msgSend)
	return f.F[0]
}

// SendPoint is Send for an NSPoint result; SendSize for NSSize. Both
// come back in two floating-point registers on arm64 and amd64.
func (id ID) SendPoint(sel string, args ...any) Point {
	if id == 0 {
		return Point{}
	}
	f := id.frame(sel, args)
	call(f, must().msgSend)
	return Point{f.F[0], f.F[1]}
}

// SendSize is Send for an NSSize result.
func (id ID) SendSize(sel string, args ...any) Size {
	p := id.SendPoint(sel, args...)
	return Size{p.X, p.Y}
}

// SendRect is Send for an NSRect result: four floating-point registers
// on arm64, and objc_msgSend_stret with a hidden result pointer on amd64.
func (id ID) SendRect(sel string, args ...any) Rect {
	if id == 0 {
		return Rect{}
	}
	if runtime.GOARCH == "arm64" {
		f := id.frame(sel, args)
		call(f, must().msgSend)
		return Rect{Point{f.F[0], f.F[1]}, Size{f.F[2], f.F[3]}}
	}
	var r Rect
	f := new(ffi.Frame)
	f.Ptr(unsafe.Pointer(&r)).Int(uintptr(id)).Int(uintptr(Sel(sel)))
	addArgs(f, args)
	call(f, must().msgSendStret)
	runtime.KeepAlive(&r)
	return r
}

// Alloc returns [[cls alloc] init].
func Alloc(cls string) ID { return Class(cls).Send("alloc").Send("init") }

// Release sends release.
func (id ID) Release() { id.Send("release") }

// Retain sends retain.
func (id ID) Retain() ID { return id.Send("retain") }

// PoolPush starts an autorelease pool; pass its result to PoolPop on the
// same goroutine. An autorelease pool belongs to the thread that pushed
// it, so PoolPush locks the goroutine to its OS thread (see
// runtime.LockOSThread; locks nest, so the main thread's own lock is
// unaffected) until the matching PoolPop. Without that, a goroutine moved
// to another thread in between would pop a pool that is not that
// thread's, which the Objective-C runtime treats as corruption, and its
// autoreleased objects could be released by another goroutine's pool on
// the first thread while still in use.
func PoolPush() uintptr {
	l := must()
	return lockedPush(func() uintptr { return ffi.Call(l.poolPush) })
}

// PoolPop drains the pool started by PoolPush and undoes its thread lock.
func PoolPop(p uintptr) {
	l := must()
	lockedPop(func(p uintptr) { ffi.Call(l.poolPop, p) }, p)
}

// String returns an autoreleased NSString with the text of s. Bytes of s
// that are not valid UTF-8 become U+FFFD: NSString would otherwise refuse
// the whole string and return nil, which many AppKit methods (setTitle:,
// setStringValue:, pasteboard writes) reject with an exception that ends
// the process.
func String(s string) ID {
	b := utf8Bytes(s)
	if len(b) == 0 {
		return Class("NSString").Send("string")
	}
	// initWithBytes:length:encoding: copies, and unlike
	// stringWithUTF8String: it accepts NUL bytes inside s.
	str := Class("NSString").Send("alloc").Send("initWithBytes:length:encoding:",
		unsafe.Pointer(&b[0]), len(b), uintptr(4)) // NSUTF8StringEncoding
	runtime.KeepAlive(b)
	return str.Send("autorelease")
}

// GoString converts an NSString to a Go string. NUL characters inside
// it are kept, as String keeps them: the bytes come from an NSData of
// known length, not the C string of UTF8String, which ends at the first
// NUL (#164). It needs an autorelease pool, as UTF8String did.
func (id ID) GoString() string {
	if id == 0 {
		return ""
	}
	data := id.Send("dataUsingEncoding:", uintptr(4)) // NSUTF8StringEncoding
	if data == 0 {
		// Not convertible (a lone UTF-16 surrogate): what UTF8String
		// makes of it, as before.
		return ffi.GoString(uintptr(id.Send("UTF8String")))
	}
	n := int(data.SendUint("length"))
	if n == 0 {
		return ""
	}
	p := uintptr(data.Send("bytes"))
	return string(unsafe.Slice((*byte)(unsafe.Add(unsafe.Pointer(nil), p)), n))
}

// Global returns the value of an exported pointer-sized C global, such as
// an NSString constant, from one of the loaded frameworks.
func Global(name string) ID {
	if p := Symbol(name); p != 0 {
		return ID(ffi.Deref(p))
	}
	return 0
}

// Func returns the address of a C function in one of the loaded
// frameworks, or 0.
func Func(name string) uintptr { return Symbol(name) }

// Symbol returns the address of an exported C symbol (a function or a
// global's storage) in one of the loaded frameworks, or 0.
func Symbol(name string) uintptr {
	if v, ok := symCache.Load(name); ok {
		return v.(uintptr)
	}
	l := must()
	for _, lib := range []ffi.Library{l.cf, l.iosurface, l.carbon, l.appkit, l.foundation, l.quartz, l.objc} {
		if p, err := lib.Sym(name); err == nil {
			symCache.Store(name, p)
			return p
		}
	}
	return 0
}
