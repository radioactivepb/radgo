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
	used bool   // the address range was a spare one

	mu     sync.Mutex
	free   []span // sorted, never touching each other
	live   int    // blocks that aren't freed
	closed bool
	zeroed bool // closed, and the range holds zero pages that nobody else has
}

type span struct{ off, size int }

// spares are address ranges of closed memory that no [Block] points into
// any more. They stay mapped, as zero pages, until another Start takes one,
// so that closing and starting again takes no further address space.
var spares struct {
	sync.Mutex
	at []spare
}

type spare struct {
	base Ptr
	size int
}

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

// The flags of mmap.
const (
	mapShared         = 0x1
	mapPrivate        = 0x2
	mapFixed          = 0x10
	mapAnonymous      = 0x20
	mapNoReserve      = 0x4000
	mapFixedNoreplace = 0x100000
)

// Only the address comes back, because the kernel doesn't know Go's slices.
func mmap(addr uint64, size, flags, fd int) (uint64, error) {
	const readWrite = 3
	at, _, e := syscall.Syscall6(sysMmap, uintptr(addr), uintptr(size), readWrite, uintptr(flags), uintptr(fd), 0)
	if e != 0 {
		return 0, os.NewSyscallError("mmap", e)
	}
	return uint64(at), nil
}

// mmap at an address of our choice; zero lets the kernel choose.
func mmapAt(addr uint64, size, fd int) (uint64, error) {
	flags := mapShared
	if addr != 0 {
		flags |= mapFixedNoreplace
	}
	return mmap(addr, size, flags, fd)
}

func munmap(addr uint64, size int) {
	syscall.Syscall(syscall.SYS_MUNMAP, uintptr(addr), uintptr(size), 0)
}

// zeroPages replaces a mapping with private pages of zeros, which take no
// space until they are written.
func zeroPages(at Ptr, size int) error {
	_, err := mmap(uint64(at), size, mapPrivate|mapFixed|mapAnonymous|mapNoReserve, -1)
	return err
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
		m.mapped(at)
		return nil
	}
	return errors.New("no room in the address space")
}

// reuse maps the memory over a spare range of its size.
func (m *memory) reuse() bool {
	spares.Lock()
	defer spares.Unlock()
	i := slices.IndexFunc(spares.at, func(s spare) bool { return s.size == m.size })
	if i < 0 {
		return false
	}
	at := uint64(spares.at[i].base)
	spares.at = slices.Delete(spares.at, i, i+1)
	// A range where this fails is in a state that nobody knows: forget it.
	if got, err := mmap(at, m.size, mapShared|mapFixed, m.fd); err != nil || got != at {
		return false
	}
	m.mapped(at)
	m.used = true
	return true
}

func (m *memory) mapped(at uint64) {
	m.base = Ptr(at)
	m.data = unsafe.Slice((*byte)(*(*unsafe.Pointer)(unsafe.Pointer(&at))), m.size)
}

// unmap is for a try that failed: nobody has an address yet.
func (m *memory) unmap() {
	switch {
	case m.data == nil:
	case m.used: // as it was
		if zeroPages(m.base, m.size) == nil {
			m.zeroed = true
			m.park()
		}
	default:
		munmap(uint64(m.base), m.size)
	}
	m.data, m.used = nil, false
}

// close gives the memory back. Another goroutine may still hold a pointer
// into it, and a stray access must not crash the app: the address range
// stays, as zero pages, and goes to another Start once no Block is left.
func (m *memory) close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.data != nil {
		if zeroPages(m.base, m.size) == nil {
			m.zeroed = true
		} else {
			// The mapping stays then, but its pages can go.
			punch(m.fd, 0, m.size)
		}
	}
	syscall.Close(m.fd)
	m.fd, m.free, m.closed = -1, nil, true
	m.park()
}

// park makes the range of closed memory spare if nothing points into it.
// The caller holds m.mu or is alone with m.
func (m *memory) park() {
	if m.zeroed && m.live == 0 {
		m.zeroed = false
		spares.Lock()
		defer spares.Unlock()
		spares.at = append(spares.at, spare{m.base, m.size})
	}
}

// punch gives pages of the file back to the system, which also makes them
// zero.
func punch(fd, off, size int) error {
	const keepSizePunchHole = 1 | 2
	if _, _, e := syscall.Syscall6(sysFallocate, uintptr(fd), keepSizePunchHole, uintptr(off), uintptr(size), 0, 0); e != 0 {
		return e
	}
	return nil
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
	if m.closed {
		return nil, fmt.Errorf("chelper: a block of %d bytes: %w", n, ErrEnded)
	}
	for i, s := range m.free {
		if s.size < size {
			continue
		}
		if s.size == size {
			m.free = slices.Delete(m.free, i, i+1)
		} else {
			m.free[i] = span{s.off + size, s.size - size}
		}
		m.live++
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
	m.live--
	if m.closed {
		m.park()
		return
	}
	off := int(b.Ptr - m.base)
	if punch(m.fd, off, b.size) != nil {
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
