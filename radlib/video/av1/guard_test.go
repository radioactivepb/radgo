//go:build linux && (amd64 || arm64) && !purego

package av1

import (
	"runtime/debug"
	"syscall"
	"testing"
	"unsafe"
)

// TestGuardWiener runs the Wiener filter of a decoder with a scratch buffer of
// just the size that grow gives it, before a page that can't be accessed.
func TestGuardWiener(t *testing.T) {
	page := syscall.Getpagesize()
	const pages = 32
	b, err := syscall.Mmap(-1, 0, (pages+1)*page, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_ANON|syscall.MAP_PRIVATE)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mprotect(b[pages*page:], syscall.PROT_NONE); err != nil {
		t.Fatal(err)
	}
	mem := unsafe.Slice((*uint16)(unsafe.Pointer(&b[0])), pages*page/2)
	ts := &frameState{}
	ts.seq = &SequenceHeader{}
	ts.seq.BitDepth = 8
	coeff := &[2][3]int8{{3, -7, 15}, {3, -7, 15}}
	for w := 1; w <= 100; w++ {
		const h = 28
		n := w * (h + 7)
		s := &filterScratch{tmp: mem[len(mem)-n:]}
		src := make([]uint16, (w+8)*(h+7)+16)
		dst := make([]uint16, w*h+16)
		func() {
			defer debug.SetPanicOnFault(debug.SetPanicOnFault(true))
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("unit %dx%d (width mod 8 is %d): %v", w, h, w&7, r)
				}
			}()
			ts.wiener(dst, w, src, w+8, w, h, coeff, s)
		}()
	}
}

// TestHeapEdgeWiener needs no guard page: it runs the Wiener filter with new
// scratch buffers, all of them made by grow in the ordinary heap, until one is
// the last object of the memory that the runtime has mapped.
func TestHeapEdgeWiener(t *testing.T) {
	const w, h = 117, 28 // 117*35 samples are 8190 bytes, in a span of 8192
	ts := &frameState{}
	ts.seq = &SequenceHeader{}
	ts.seq.BitDepth = 8
	coeff := &[2][3]int8{{3, -7, 15}, {3, -7, 15}}
	src := make([]uint16, (w+8)*(h+7)+16)
	dst := make([]uint16, w*h+16)
	var keep []*filterScratch
	for i := range 20000 {
		s := &filterScratch{}
		keep = append(keep, s)
		fault := func() (f any) {
			defer debug.SetPanicOnFault(debug.SetPanicOnFault(true))
			defer func() { f = recover() }()
			ts.wiener(dst, w, src, w+8, w, h, coeff, s)
			return nil
		}()
		if fault != nil {
			end := uintptr(unsafe.Pointer(&s.tmp[0])) + uintptr(2*len(s.tmp))
			t.Fatalf("buffer %d, which ends at %#x in the Go heap: %v at %#x", i, end, fault, fault.(interface{ Addr() uintptr }).Addr())
		}
	}
}
