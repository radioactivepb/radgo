//go:build linux && (amd64 || arm64)

package chelper

import (
	"errors"
	"fmt"
	"math/bits"
	"math/rand/v2"
	"os"
	"slices"
	"sync"
	"syscall"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/memfd"
)

// Ptr is an address in the memory that the app and the helper share. It
// is the same number on both sides, so it can be a C function's argument
// or a field of a C struct. Zero is C's NULL. Only this package makes
// them; a number that came from the helper is not one.
type Ptr uint64

// unit is what blocks are rounded up to: a multiple of every page size.
const unit = 64 << 10

// memory is the shared memory and its allocator.
type memory struct {
	fd   int
	size int
	base Ptr
	data []byte // all of it, or nil before it is mapped

	mu     sync.Mutex
	free   []span // sorted, never touching each other
	closed bool
}

type span struct{ off, size int }

// newMemory makes the memory without mapping it. It takes no space until
// it is written to.
func newMemory(size int) (*memory, error) {
	size = (size + unit - 1) &^ (unit - 1)
	const noexecSeal = 0x8 // MFD_NOEXEC_SEAL, which vm.memfd_noexec=2 demands
	fd, err := memfd.Open("chelper", memfd.Cloexec|memfd.AllowSealing|noexecSeal)
	if errors.Is(err, syscall.EINVAL) { // before Linux 6.3
		fd, err = memfd.Open("chelper", memfd.Cloexec|memfd.AllowSealing)
	}
	if err != nil {
		return nil, err
	}
	if err := syscall.Ftruncate(fd, int64(size)); err != nil {
		syscall.Close(fd)
		return nil, os.NewSyscallError("ftruncate", err)
	}
	// Were one side able to cut the file off, the other would crash.
	const addSeals, sealSealShrinkGrow = 1033, 1 | 2 | 4
	if _, _, e := syscall.Syscall(sysFcntl, uintptr(fd), addSeals, sealSealShrinkGrow); e != 0 {
		syscall.Close(fd)
		return nil, os.NewSyscallError("fcntl(F_ADD_SEALS)", e)
	}
	return &memory{fd: fd, size: size, free: []span{{unit, size - unit}}}, nil // the first unit is for words
}

// mmap at an address of our choice; zero lets the kernel choose. Only the
// address comes back, because the kernel doesn't know Go's slices.
func mmapAt(addr uint64, size, fd int) (uint64, error) {
	const readWrite, shared, fixedNoreplace = 3, 1, 0x100000
	flags := uintptr(shared)
	if addr != 0 {
		flags |= fixedNoreplace
	}
	at, _, e := syscall.Syscall6(sysMmap, uintptr(addr), uintptr(size), readWrite, flags, uintptr(fd), 0)
	if e != 0 {
		return 0, os.NewSyscallError("mmap", e)
	}
	return uint64(at), nil
}

func munmap(addr uint64, size int) {
	syscall.Syscall(syscall.SYS_MUNMAP, uintptr(addr), uintptr(size), 0)
}

// mapSomewhere maps the memory where the helper most likely has room too.
// Programs are loaded at two thirds of the address space, libraries at its
// end and Go's heap near its start, so it goes to a random place between
// one and three eighths.
func (m *memory) mapSomewhere() error {
	m.unmap()
	probe, err := mmapAt(0, unit, m.fd) // near the end of the address space
	if err != nil {
		return err
	}
	munmap(probe, unit)
	eighth := uint64(1) << (bits.Len64(probe) - 3)
	if uint64(m.size) >= 2*eighth {
		return fmt.Errorf("no address space for %d bytes", m.size)
	}
	for range 32 {
		at := (eighth + rand.Uint64N(2*eighth-uint64(m.size))) &^ (unit - 1)
		got, err := mmapAt(at, m.size, m.fd)
		if err != nil {
			continue
		}
		if got != at { // before Linux 4.17 the flag is only a wish
			munmap(got, m.size)
			continue
		}
		m.base = Ptr(at)
		m.data = unsafe.Slice((*byte)(*(*unsafe.Pointer)(unsafe.Pointer(&at))), m.size)
		return nil
	}
	return errors.New("no room in the address space")
}

// unmap is for a try that failed: nobody has an address yet.
func (m *memory) unmap() {
	if m.data != nil {
		munmap(uint64(m.base), len(m.data))
		m.data = nil
	}
}

// close gives the memory back. The address range stays, as private zero
// pages that take no space: another goroutine may still hold a pointer
// into it, and a stray access must not crash the app.
func (m *memory) close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.data != nil {
		const readWrite, privateFixedAnonNoreserve = 3, 0x2 | 0x10 | 0x20 | 0x4000
		syscall.Syscall6(sysMmap, uintptr(m.base), uintptr(m.size), readWrite, privateFixedAnonNoreserve, ^uintptr(0), 0)
	}
	syscall.Close(m.fd)
	m.fd, m.free, m.closed = -1, nil, true
}

// ErrNoRoom means that the shared memory is used up. The process is fine.
var ErrNoRoom = errors.New("chelper: no room in the shared memory")

// Block is a piece of the shared memory. It is zero at first.
type Block struct {
	Ptr  Ptr
	Data []byte
	m    *memory
	size int
}

// Alloc returns a block of at least n bytes. Blocks are meant for few and
// large things, since each takes 64 KiB or a multiple of it; a [Batch]
// has room for small ones.
func (p *Process) Alloc(n int) (*Block, error) { return p.mem.alloc(n) }

func (m *memory) alloc(n int) (*Block, error) {
	if n < 0 || n > maxMemory {
		return nil, fmt.Errorf("chelper: a block of %d bytes", n)
	}
	size := max(n+unit-1, unit) &^ (unit - 1)
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, s := range m.free {
		if s.size < size {
			continue
		}
		if s.size == size {
			m.free = slices.Delete(m.free, i, i+1)
		} else {
			m.free[i] = span{s.off + size, s.size - size}
		}
		return &Block{Ptr: m.base + Ptr(s.off), Data: m.data[s.off : s.off+n : s.off+n], m: m, size: size}, nil
	}
	return nil, fmt.Errorf("%w for %d bytes", ErrNoRoom, n)
}

// Free gives the block back. Neither side may use it any more. Freeing it
// twice, or after the process was closed, does nothing.
func (b *Block) Free() {
	m := b.m
	if m == nil {
		return
	}
	b.m, b.Data = nil, nil
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return
	}
	off := int(b.Ptr - m.base)
	// Give the pages back to the system, which also makes them zero.
	const keepSizePunchHole = 1 | 2
	if _, _, e := syscall.Syscall6(sysFallocate, uintptr(m.fd), keepSizePunchHole, uintptr(off), uintptr(b.size), 0, 0); e != 0 {
		clear(m.data[off : off+b.size])
	}
	i, _ := slices.BinarySearchFunc(m.free, off, func(s span, off int) int { return s.off - off })
	m.free = slices.Insert(m.free, i, span{off, b.size})
	if i+1 < len(m.free) && off+b.size == m.free[i+1].off {
		m.free[i].size += m.free[i+1].size
		m.free = slices.Delete(m.free, i+1, i+2)
	}
	if i > 0 && m.free[i-1].off+m.free[i-1].size == off {
		m.free[i-1].size += m.free[i].size
		m.free = slices.Delete(m.free, i, i+1)
	}
}
