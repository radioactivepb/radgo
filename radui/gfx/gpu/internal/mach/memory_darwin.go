package mach

import (
	"errors"
	"fmt"
	"math"
	"os"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radlib/sys/objc"
)

// Values from the headers in mach/.
const (
	readWrite   = 1 | 2
	namedCreate = 0x20000 // MAP_MEM_NAMED_CREATE
	anywhere    = 1       // VM_FLAGS_ANYWHERE
	inheritNone = 2
)

// Memory is memory that processes share. It has whole pages and begins as
// zeros.
type Memory struct {
	bytes []byte
	right Right
}

// NewMemory makes at least n bytes of memory.
func NewMemory(n int) (*Memory, error) {
	page := os.Getpagesize()
	if n <= 0 || n > math.MaxInt-page {
		return nil, fmt.Errorf("mach: %d bytes of memory", n)
	}
	if err := objc.Load(); err != nil {
		return nil, err
	}
	n = (n + page - 1) &^ (page - 1)
	size, right := uint64(n), uint32(0)
	if err := call("mach_make_memory_entry_64", self(), uintptr(unsafe.Pointer(&size)), 0,
		namedCreate|readWrite, uintptr(unsafe.Pointer(&right)), 0); err != nil {
		return nil, err
	}
	if size < uint64(n) {
		Right(right).Drop()
		return nil, errors.New("mach: too little memory")
	}
	m, err := OpenMemory(Right(right), n)
	if err != nil {
		Right(right).Drop()
	}
	return m, err
}

// OpenMemory returns the memory that another process has sent the right to,
// and which has n bytes there. The right is the Memory's then, unless there
// is an error.
func OpenMemory(r Right, n int) (*Memory, error) {
	fn := objc.Func("mach_vm_map")
	if fn == 0 {
		return nil, errors.New("mach: macOS has no mach_vm_map")
	}
	at := new(uintptr)
	var f ffi.Frame
	f.Int(self()).Ptr(unsafe.Pointer(at)).Int(uintptr(n)).Int(0).Int(anywhere).Int(uintptr(r)).
		Int(0).Int(0). // from its start on, not a copy
		Uint32(readWrite).Uint32(readWrite).Uint32(inheritNone)
	if err := f.Call(fn); err != nil {
		return nil, err
	}
	if err := result("mach_vm_map", f.Uint32Result()); err != nil {
		return nil, err
	}
	return &Memory{unsafe.Slice((*byte)(unsafe.Add(unsafe.Pointer(nil), *at)), n), r}, nil
}

// Bytes returns the memory. It is gone after Close.
func (m *Memory) Bytes() []byte { return m.bytes }

// Right is what [Port.Send] takes. It stays the Memory's.
func (m *Memory) Right() Right { return m.right }

// Close gives the memory back in this process.
func (m *Memory) Close() {
	if m.bytes != nil {
		_ = call("mach_vm_deallocate", self(), uintptr(unsafe.Pointer(unsafe.SliceData(m.bytes))), uintptr(len(m.bytes)))
		m.bytes = nil
	}
	m.right.Drop()
	m.right = 0
}
