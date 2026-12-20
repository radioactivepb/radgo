package a11y

// Data layouts and argument forms of the UIA provider's COM methods
// (UIA_DESIGN.md sections 10 and 11). No build tag: the layouts are
// asserted under GOARCH=386 and amd64 on Linux, and the 386 argument forms
// are decoded by plain Go on any architecture.

import (
	"math"
	"runtime"
	"unicode/utf16"
	"unsafe"
)

const ptrSize = unsafe.Sizeof(uintptr(0))

// variant is an OLE Automation VARIANT: 16 bytes on 386, 24 on 64-bit,
// the type at offset 0 and the value at offset 8 in both. The value area
// is two words, so the size follows the word size. (UIA_DESIGN.md 10.3
// sketched a uint64 followed by a padding array that is empty on 386;
// Go pads a struct that ends in a zero-size field, which made it 20
// bytes there. TestUIALayout pins the sizes.)
type variant struct {
	vt   uint16
	_    [3]uint16
	data [2]uintptr // I4, BOOL, R8, or a pointer, in the low 8 bytes
}

func (v *variant) val() uint64 { return *(*uint64)(unsafe.Pointer(&v.data)) }

func (v *variant) set(vt uint16, val uint64) {
	*v = variant{vt: vt}
	*(*uint64)(unsafe.Pointer(&v.data)) = val
}

// uiaRect and uiaPoint are UiaRect and UiaPoint: doubles, screen pixels.
type uiaRect struct{ left, top, width, height float64 }

type uiaPoint struct{ x, y float64 }

// safeArray is a one-dimensional SAFEARRAY with its single bound: 24
// bytes on 386, 32 on 64-bit. Only the fake allocator in the tests builds
// one; the provider passes the system's arrays on without reading them.
type safeArray struct {
	dims     uint16
	features uint16
	elemSize uint32
	locks    uint32
	data     uintptr
	count    uint32
	lbound   int32
}

// variantTrue is VARIANT_TRUE, a 16-bit -1, inside a VARIANT.
const variantTrue = 0xFFFF

// ptrAt turns an address that Windows handed us into an unsafe.Pointer.
// The double indirection keeps go vet's unsafeptr check quiet: these
// addresses are never Go heap memory the collector could move or free
// under us (they are system memory, memory outside the Go heap, or Go
// memory kept alive elsewhere for the call's length).
func ptrAt(p uintptr) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&p)) }

func writeWord(p, v uintptr) { *(*uintptr)(ptrAt(p)) = v }

func readWord(p uintptr) uintptr { return *(*uintptr)(ptrAt(p)) }

// The variant setters write the whole structure, zeroing it first
// (section 11). They own nothing: the caller of the COM method owns what
// they store.

func (v *variant) setEmpty() { *v = variant{} }

func (v *variant) setI4(i int32) { v.set(vtI4, uint64(uint32(i))) }

func (v *variant) setBool(b bool) {
	var x uint64
	if b {
		x = variantTrue
	}
	v.set(vtBool, x)
}

func (v *variant) setR8(f float64) { v.set(vtR8, math.Float64bits(f)) }

// setPtr stores an interface pointer or a BSTR; vt is vtUnknown or vtBSTR.
func (v *variant) setPtr(vt uint16, p uintptr) { v.set(vt, uint64(p)) }

func (v *variant) i4() int32     { return int32(uint32(v.val())) }
func (v *variant) boolean() bool { return int16(uint16(v.val())) != 0 }
func (v *variant) r8() float64   { return math.Float64frombits(v.val()) }
func (v *variant) ptr() uintptr  { return uintptr(v.val()) }

// bstrString copies a BSTR into a Go string. A BSTR points at UTF-16
// units and carries its length in bytes in the four bytes before them;
// a NULL BSTR is the empty string. Lengths over maxUnits units report
// false.
func bstrString(b uintptr, maxUnits int) (string, bool) {
	if b == 0 {
		return "", true
	}
	n := int(*(*uint32)(ptrAt(b - 4)) / 2)
	if n > maxUnits {
		return "", false
	}
	return string(utf16.Decode(unsafe.Slice((*uint16)(ptrAt(b)), n))), true
}

// maxInUnits caps strings that arrive from a client: 1 MiB of UTF-16
// units (section 11). The pointer comes from another process's request.
const maxInUnits = 1 << 20

// wstrString copies a NUL-terminated UTF-16 string owned by the caller
// (an LPCWSTR argument) into a Go string, reading at most maxUnits units.
// A string with no terminator within the cap reports false.
func wstrString(p uintptr, maxUnits int) (string, bool) {
	if p == 0 {
		return "", true
	}
	n := 0
	for ; n <= maxUnits; n++ {
		if *(*uint16)(ptrAt(p + uintptr(n)*2)) == 0 {
			return string(utf16.Decode(unsafe.Slice((*uint16)(ptrAt(p)), n))), true
		}
	}
	return "", false
}

// abi names the argument forms of one Windows architecture (section
// 10.1). The forms differ only for doubles, UiaPoint and VARIANT passed
// by value; everything else is one word everywhere.
type abi uint8

const (
	abi386   abi = iota // stdcall: every argument on the stack in 4-byte words
	abiAMD64            // a double arrives through a trampoline as its bits in one word
	abiARM64            // as amd64, and a UiaPoint arrives in two words
	nABI
)

var abiNames = [nABI]string{"386", "amd64", "arm64"}

// hostABI is the form the running program's callbacks receive. 32-bit
// targets other than 386 never run the Windows code; they use the 386
// form so that the fake client's words can carry every value.
var hostABI = func() abi {
	switch {
	case ptrSize == 4:
		return abi386
	case runtime.GOARCH == "arm64":
		return abiARM64
	}
	return abiAMD64
}()

// param is the kind of one COM method parameter after this.
type param uint8

const (
	pWord    param = iota // pointer, int, enum, BOOL, PROPERTYID, LPCWSTR, BSTR, interface
	pF64                  // double by value
	pPoint                // UiaPoint by value
	pVariant              // VARIANT by value
	oPtr                  // out: interface pointer, BSTR or SAFEARRAY
	oI4                   // out: int, enum or BOOL
	oF64                  // out: double
	oVariant              // out: VARIANT
	oRect                 // out: UiaRect
)

func (p param) isOut() bool { return p >= oPtr }

// words is how many argument words the parameter takes in the form a.
func (p param) words(a abi) int {
	switch p {
	case pF64:
		if a == abi386 {
			return 2
		}
	case pPoint:
		switch a {
		case abi386:
			return 4
		case abiARM64:
			return 2 // D0, D1, moved to integer registers by the trampoline
		}
		// amd64: a struct over 8 bytes is passed as a pointer to a copy.
	case pVariant:
		if a == abi386 {
			return 4 // 16 bytes copied onto the stack
		}
		// 64-bit: passed as a pointer to a copy.
	}
	return 1
}

// outSize is how many bytes an out parameter's target has.
func (p param) outSize() uintptr {
	switch p {
	case oPtr:
		return ptrSize
	case oI4:
		return 4
	case oF64:
		return 8
	case oVariant:
		return unsafe.Sizeof(variant{})
	case oRect:
		return unsafe.Sizeof(uiaRect{})
	}
	return 0
}

// needsTrampoline reports whether a method with these parameters cannot
// be a plain syscall.NewCallback on architecture a, because a double
// arrives in a floating-point register (section 10.1).
func needsTrampoline(a abi, ps []param) bool {
	for _, p := range ps {
		if p == pF64 && a != abi386 || p == pPoint && a == abiARM64 {
			return true
		}
	}
	return false
}

// callArgs gives a method its arguments by parameter index, decoded from
// the words its thunk received in form a. Decoding never reads memory
// except through pointers that the form defines as pointers.
type callArgs struct {
	a     abi
	ps    []param
	words []uintptr
}

// off is the word index of parameter i.
func (c *callArgs) off(i int) int {
	o := 0
	for _, p := range c.ps[:i] {
		o += p.words(c.a)
	}
	return o
}

func (c *callArgs) word(i int) uintptr { return c.words[c.off(i)] }

// out is the address of out parameter i, already checked to be non-NULL
// and zeroed by dispatch.
func (c *callArgs) out(i int) uintptr { return c.words[c.off(i)] }

func (c *callArgs) i32(i int) int32 { return int32(uint32(c.word(i))) }

func (c *callArgs) f64(i int) float64 {
	o := c.off(i)
	if c.a == abi386 {
		return wordsF64(c.words[o], c.words[o+1])
	}
	return math.Float64frombits(uint64(c.words[o]))
}

// point decodes a UiaPoint. ok is false for a NULL pointer on amd64.
func (c *callArgs) point(i int) (pt uiaPoint, ok bool) {
	o := c.off(i)
	w := c.words[o:]
	switch c.a {
	case abi386:
		return uiaPoint{wordsF64(w[0], w[1]), wordsF64(w[2], w[3])}, true
	case abiARM64:
		return uiaPoint{math.Float64frombits(uint64(w[0])), math.Float64frombits(uint64(w[1]))}, true
	}
	if w[0] == 0 {
		return uiaPoint{}, false
	}
	return *(*uiaPoint)(ptrAt(w[0])), true
}

// variantIn decodes a VARIANT passed by value. ok is false for a NULL
// pointer on 64-bit. The copy is borrowed: whatever it points at belongs
// to the caller.
func (c *callArgs) variantIn(i int) (v variant, ok bool) {
	o := c.off(i)
	if c.a == abi386 {
		q := (*[4]uint32)(unsafe.Pointer(&v))
		for k := range q {
			q[k] = uint32(c.words[o+k])
		}
		return v, true
	}
	if c.words[o] == 0 {
		return v, false
	}
	return *(*variant)(ptrAt(c.words[o])), true
}

// wordsF64 joins the two stack words of a double on 386, low word first.
func wordsF64(lo, hi uintptr) float64 {
	return math.Float64frombits(uint64(uint32(lo)) | uint64(uint32(hi))<<32)
}

// zeroOut sets an out parameter's target to its empty value.
func zeroOut(p uintptr, size uintptr) {
	clear(unsafe.Slice((*byte)(ptrAt(p)), size))
}
