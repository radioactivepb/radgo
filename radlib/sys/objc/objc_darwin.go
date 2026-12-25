package objc

import (
	"errors"
	"fmt"
	"math"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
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

type libs struct {
	objc, cf, foundation ffi.Library

	getClass, registerName, msgSend, msgSendStret uintptr
	poolPush, poolPop                             uintptr
}

// The libraries and entry points are looked up once per process: they
// are facts about the system, not program state.
var (
	loadOnce sync.Once
	loaded   *libs
	loadErr  error
	selCache sync.Map // string -> SEL
	clsCache sync.Map // string -> ID
	symCache sync.Map // string -> uintptr
	fwMu     sync.Mutex
	fwCache  = map[string]ffi.Library{}
)

// Load opens libobjc, CoreFoundation and Foundation. Every other
// function needs it to have succeeded; it is cheap to call again.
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
		l.objc = open("/usr/lib/libobjc.A.dylib")
		l.cf = open("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation")
		l.foundation = open("/System/Library/Frameworks/Foundation.framework/Foundation")
		sym := func(name string) uintptr {
			if loadErr != nil {
				return 0
			}
			p, err := l.objc.Sym(name)
			if err != nil {
				loadErr = err
			}
			return p
		}
		l.getClass = sym("objc_getClass")
		l.registerName = sym("sel_registerName")
		l.msgSend = sym("objc_msgSend")
		if runtime.GOARCH == "amd64" {
			l.msgSendStret = sym("objc_msgSend_stret")
		}
		l.poolPush = sym("objc_autoreleasePoolPush")
		l.poolPop = sym("objc_autoreleasePoolPop")
		if loadErr == nil {
			loaded = l
		}
	})
	return loadErr
}

func must() *libs {
	if loaded == nil {
		panic("objc: Load has not succeeded")
	}
	return loaded
}

// Framework opens /System/Library/Frameworks/<name>.framework (AppKit,
// UserNotifications, IOKit, ...) so its classes and symbols can be used.
func Framework(name string) error {
	if err := Load(); err != nil {
		return err
	}
	fwMu.Lock()
	defer fwMu.Unlock()
	if _, ok := fwCache[name]; ok {
		return nil
	}
	h, err := ffi.Open("/System/Library/Frameworks/"+name+".framework/"+name, ffi.RTLD_NOW|ffi.RTLD_GLOBAL)
	if err != nil {
		return err
	}
	fwCache[name] = h
	return nil
}

// Class returns the class with the given name, or 0.
func Class(name string) ID {
	if v, ok := clsCache.Load(name); ok {
		return v.(ID)
	}
	if strings.IndexByte(name, 0) >= 0 {
		return 0 // C would see only the part before the NUL
	}
	b := ffi.CString(name)
	c := ID(ffi.Call(must().getClass, uintptr(unsafe.Pointer(&b[0]))))
	runtime.KeepAlive(b)
	if c != 0 {
		clsCache.Store(name, c)
	}
	return c
}

// Sel returns the selector with the given name. It panics if name
// contains a NUL byte, which would otherwise name a different selector.
func Sel(name string) SEL {
	if v, ok := selCache.Load(name); ok {
		return v.(SEL)
	}
	if strings.IndexByte(name, 0) >= 0 {
		panic("objc: selector name contains NUL: " + strconv.Quote(name))
	}
	b := ffi.CString(name)
	s := SEL(ffi.Call(must().registerName, uintptr(unsafe.Pointer(&b[0]))))
	runtime.KeepAlive(b)
	selCache.Store(name, s)
	return s
}

// AddArgs appends message or function arguments to f following the C
// calling convention for each type. Supported: ID, SEL, uintptr, int,
// int32, uint32, int64, uint64, bool, float64, unsafe.Pointer, Point,
// Size, Rect.
func AddArgs(f *ffi.Frame, args ...any) {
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
			panic(fmt.Sprintf("objc: unsupported argument %T", a))
		}
	}
}

func (id ID) frame(sel string, args []any) *ffi.Frame {
	f := new(ffi.Frame)
	f.Int(uintptr(id)).Int(uintptr(Sel(sel)))
	AddArgs(f, args...)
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

// SendPoint is Send for an NSPoint result.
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
	AddArgs(f, args...)
	call(f, must().msgSendStret)
	runtime.KeepAlive(&r)
	return r
}

// New returns [[cls alloc] init], owned by the caller (Release it).
func New(cls string) ID { return Class(cls).Send("alloc").Send("init") }

// Release sends release.
func (id ID) Release() { id.Send("release") }

// Retain sends retain.
func (id ID) Retain() ID { return id.Send("retain") }

// RespondsTo reports whether the object answers sel. A name with a NUL
// byte names no selector, so the answer is false (Sel would panic).
func (id ID) RespondsTo(sel string) bool {
	if id == 0 || strings.IndexByte(sel, 0) >= 0 {
		return false
	}
	return id.SendBool("respondsToSelector:", Sel(sel))
}

// PoolPush starts an autorelease pool; pass its result to PoolPop on the
// same goroutine. An autorelease pool belongs to the thread that pushed
// it, so PoolPush locks the goroutine to its OS thread (see
// runtime.LockOSThread; locks nest) until the matching PoolPop. Without
// that, a goroutine moved to another thread in between would pop a pool
// that is not that thread's, which the Objective-C runtime treats as
// corruption, and its autoreleased objects could be released by another
// goroutine's pool on the first thread while still in use.
func PoolPush() uintptr {
	l := must()
	runtime.LockOSThread()
	return ffi.Call(l.poolPush)
}

// PoolPop drains the pool started by PoolPush and undoes its thread lock.
func PoolPop(p uintptr) {
	l := must()
	ffi.Call(l.poolPop, p)
	runtime.UnlockOSThread()
}

// String returns an autoreleased NSString with the text of s. Each run of
// bytes in s that are not valid UTF-8 becomes one U+FFFD, as with
// strings.ToValidUTF8: NSString would otherwise refuse the whole string
// and return nil, which many AppKit methods reject with an exception that
// ends the process.
func String(s string) ID {
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "\uFFFD")
	}
	b := []byte(s)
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

// GoString converts an NSString to a Go string. It must only be called on
// an NSString: any other object ends the process.
func (id ID) GoString() string {
	if id == 0 {
		return ""
	}
	return ffi.GoString(uintptr(id.Send("UTF8String")))
}

// Format prints the address, as for a uintptr, whatever the verb. Without
// it package fmt would call GoString for %#v, and so end the process for
// every object that is not an NSString.
func (id ID) Format(s fmt.State, verb rune) {
	fmt.Fprintf(s, fmt.FormatString(s, verb), uintptr(id))
}

// URL returns an autoreleased NSURL for a URL string, or 0 if it is not
// a valid URL.
func URL(s string) ID { return Class("NSURL").Send("URLWithString:", String(s)) }

// FileURL returns an autoreleased file NSURL for a path.
func FileURL(path string) ID { return Class("NSURL").Send("fileURLWithPath:", String(path)) }

// Data returns an autoreleased NSData holding a copy of b.
func Data(b []byte) ID {
	if len(b) == 0 {
		return Class("NSData").Send("data")
	}
	d := Class("NSData").Send("dataWithBytes:length:", unsafe.Pointer(&b[0]), len(b))
	runtime.KeepAlive(b)
	return d
}

// Bytes copies the contents of an NSData.
func (id ID) Bytes() []byte {
	if id == 0 {
		return nil
	}
	n := int(id.SendUint("length"))
	if n == 0 {
		return []byte{}
	}
	p := uintptr(id.Send("bytes"))
	return append([]byte(nil), unsafe.Slice((*byte)(unsafe.Add(unsafe.Pointer(nil), p)), n)...)
}

// Count is [id count], for NSArray, NSSet and NSDictionary.
func (id ID) Count() int { return int(id.SendUint("count")) }

// Index is [id objectAtIndex:i].
func (id ID) Index(i int) ID { return id.Send("objectAtIndex:", i) }

// Items returns the elements of an NSArray.
func (id ID) Items() []ID {
	n := id.Count()
	out := make([]ID, n)
	for i := range out {
		out[i] = id.Index(i)
	}
	return out
}

// Global returns the value of an exported pointer-sized C global, such
// as an NSString constant, from a loaded framework.
func Global(name string) ID {
	if p := Func(name); p != 0 {
		return ID(ffi.Deref(p))
	}
	return 0
}

// Func returns the address of an exported C symbol (a function or a
// global's storage) in any loaded image, or 0.
func Func(name string) uintptr {
	if v, ok := symCache.Load(name); ok {
		return v.(uintptr)
	}
	must()
	p, err := ffi.Library(ffi.RTLD_DEFAULT).Sym(name)
	if err != nil {
		return 0
	}
	symCache.Store(name, p)
	return p
}

// CallFunc calls the C function name with the given arguments (see
// AddArgs) and returns its integer result. It returns an error if no
// loaded image has the symbol.
func CallFunc(name string, args ...any) (uintptr, error) {
	fn := Func(name)
	if fn == 0 {
		return 0, errors.New("objc: no symbol " + name)
	}
	f := new(ffi.Frame)
	AddArgs(f, args...)
	if err := f.Call(fn); err != nil {
		return 0, err
	}
	return f.R0, nil
}

// A block literal, laid out as the Blocks ABI wants: isa, flags,
// reserved, invoke, descriptor.
type blockLiteral struct {
	isa      uintptr
	flags    int32
	reserved int32
	invoke   uintptr
	desc     *blockDescriptor
}

type blockDescriptor struct{ reserved, size uintptr }

var (
	noopOnce  sync.Once
	noopBlock *blockLiteral
	noopDesc  = &blockDescriptor{size: unsafe.Sizeof(blockLiteral{})}
)

// NoopBlock returns a global block that does nothing when called, for
// APIs that require a completion handler. Its invoke function is
// libSystem's getpid, which ignores whatever arguments it gets. It must
// only stand in for blocks whose return value is unused.
func NoopBlock() ID {
	noopOnce.Do(func() {
		const blockIsGlobal = 1 << 28
		noopBlock = &blockLiteral{
			isa:    Func("_NSConcreteGlobalBlock"),
			flags:  blockIsGlobal,
			invoke: Func("getpid"),
			desc:   noopDesc,
		}
	})
	if noopBlock.isa == 0 || noopBlock.invoke == 0 {
		return 0
	}
	return ID(unsafe.Pointer(noopBlock))
}

// Collector is an NSMutableArray used as a callback-free receiver: set
// it as the target of an action, or the observer of a notification, with
// the selector "addObject:", and the sender or the NSNotification lands
// in the array for Drain to collect. An NSMutableArray is not safe for
// concurrent use: call Drain on the thread the messages arrive on, which
// for AppKit is the main thread.
type Collector struct{ arr ID }

// NewCollector makes a Collector. It holds a retained array; call Free
// when done.
func NewCollector() *Collector { return &Collector{arr: New("NSMutableArray")} }

// ID returns the array, to pass as a target or observer.
func (c *Collector) ID() ID { return c.arr }

// Sel is the selector to pair with the Collector: addObject:.
func (c *Collector) Sel() SEL { return Sel("addObject:") }

// Drain returns what was collected since the last call, each retained
// (Release them), and empties the array.
func (c *Collector) Drain() []ID {
	n := c.arr.Count()
	if n == 0 {
		return nil
	}
	out := make([]ID, n)
	for i := range out {
		out[i] = c.arr.Index(i).Retain()
	}
	c.arr.Send("removeAllObjects")
	return out
}

// Free releases the array.
func (c *Collector) Free() {
	if c.arr != 0 {
		c.arr.Release()
		c.arr = 0
	}
}
