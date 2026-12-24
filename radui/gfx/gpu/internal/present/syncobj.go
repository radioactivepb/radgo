//go:build linux && (amd64 || arm64)

package present

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

// timeline is a DRM syncobj: a row of points, each of which is signalled
// once. The compositor and the graphics cards wait for them and signal
// them without the app.
type timeline interface {
	// FD returns a new descriptor for the compositor.
	FD() (int, error)
	// Set makes point follow a sync_file, or signals it now for -1. It
	// closes the sync_file.
	Set(point uint64, syncFile int) error
	// Wait waits until point is signalled, and reports whether it is.
	Wait(point uint64, timeout time.Duration) (bool, error)
	Close()
}

// openNode opens the card's node with one of the numbers.
func openNode(numbers ...uint64) (int, error) {
	names, _ := filepath.Glob("/dev/dri/renderD*")
	cards, _ := filepath.Glob("/dev/dri/card*")
	err := errors.New("present: the card has no node in /dev/dri")
	for _, name := range append(names, cards...) {
		var st syscall.Stat_t
		if e := syscall.Stat(name, &st); e != nil {
			continue
		}
		for _, n := range numbers {
			if n == 0 || st.Rdev != n {
				continue
			}
			fd, e := syscall.Open(name, syscall.O_RDWR|syscall.O_CLOEXEC, 0)
			if e == nil {
				return fd, nil
			}
			err = &os.PathError{Op: "open", Path: name, Err: e}
		}
	}
	return -1, err
}

// The structs and numbers of drm.h.
type (
	syncobjCreate struct{ handle, flags uint32 }
	syncobjHandle struct {
		handle, flags uint32
		fd            int32
		_             uint32
	}
	syncobjWait struct {
		handles, points  uint64
		timeout          int64
		count, flags     uint32
		firstSignaled, _ uint32
	}
	syncobjArray struct {
		handles, points uint64
		count, flags    uint32
	}
	syncobjTransfer struct {
		src, dst           uint32
		srcPoint, dstPoint uint64
		flags, _           uint32
	}
)

const (
	nrCreate, nrDestroy, nrHandleToFD, nrFDToHandle = 0xbf, 0xc0, 0xc1, 0xc2
	nrTimelineWait, nrTransfer, nrTimelineSignal    = 0xca, 0xcc, 0xcd
	syncFile                                        = 1 // for nrFDToHandle: the descriptor is a sync_file
	waitForSubmit                                   = 2 // the point may have no fence yet
)

// drmIoctl makes a DRM_IOWR call of the number nr.
func drmIoctl[T any](fd int, nr uintptr, arg *T) error {
	return ioctl(fd, 3<<30|unsafe.Sizeof(*arg)<<16|'d'<<8|nr, unsafe.Pointer(arg))
}

func ioctl(fd int, request uintptr, arg unsafe.Pointer) error {
	for {
		_, _, e := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), request, uintptr(arg))
		switch e {
		case 0:
			return nil
		case syscall.EINTR, syscall.EAGAIN:
		default:
			return e
		}
	}
}

// drmTimeline is a timeline on an open node.
type drmTimeline struct {
	node    int
	handle  uint32
	scratch uint32 // a syncobj with one fence, to carry it to a point
}

// newTimeline makes a timeline. The node must stay open.
func newTimeline(node int) (*drmTimeline, error) {
	var a, b syncobjCreate
	if err := drmIoctl(node, nrCreate, &a); err != nil {
		return nil, fmt.Errorf("present: make a syncobj: %w", err)
	}
	t := &drmTimeline{node: node, handle: a.handle}
	if err := drmIoctl(node, nrCreate, &b); err != nil {
		t.Close()
		return nil, fmt.Errorf("present: make a syncobj: %w", err)
	}
	t.scratch = b.handle
	return t, nil
}

func (t *drmTimeline) Close() {
	for _, h := range []uint32{t.handle, t.scratch} {
		if h != 0 {
			drmIoctl(t.node, nrDestroy, &syncobjCreate{handle: h})
		}
	}
	t.handle, t.scratch = 0, 0
}

func (t *drmTimeline) FD() (int, error) {
	a := syncobjHandle{handle: t.handle, fd: -1}
	if err := drmIoctl(t.node, nrHandleToFD, &a); err != nil {
		return -1, fmt.Errorf("present: export a syncobj: %w", err)
	}
	syscall.CloseOnExec(int(a.fd))
	return int(a.fd), nil
}

func (t *drmTimeline) Set(point uint64, file int) error {
	if file < 0 {
		var pin runtime.Pinner
		defer pin.Unpin()
		a := syncobjArray{handles: address(&pin, &t.handle), points: address(&pin, &point), count: 1}
		if err := drmIoctl(t.node, nrTimelineSignal, &a); err != nil {
			return fmt.Errorf("present: signal a syncobj: %w", err)
		}
		return nil
	}
	defer syscall.Close(file)
	a := syncobjHandle{handle: t.scratch, flags: syncFile, fd: int32(file)}
	if err := drmIoctl(t.node, nrFDToHandle, &a); err != nil {
		return fmt.Errorf("present: import a sync_file: %w", err)
	}
	b := syncobjTransfer{src: t.scratch, dst: t.handle, dstPoint: point}
	if err := drmIoctl(t.node, nrTransfer, &b); err != nil {
		return fmt.Errorf("present: set a point: %w", err)
	}
	return nil
}

func (t *drmTimeline) Wait(point uint64, timeout time.Duration) (bool, error) {
	return waitAny([]timeline{t}, []uint64{point}, timeout)
}

// waitAny waits until one of the timelines, all of one node, is at its
// point.
func waitAny(ls []timeline, points []uint64, timeout time.Duration) (bool, error) {
	var now syscall.Timespec
	const monotonic = 1
	if _, _, e := syscall.RawSyscall(syscall.SYS_CLOCK_GETTIME, monotonic, uintptr(unsafe.Pointer(&now)), 0); e != 0 {
		return false, e
	}
	handles := make([]uint32, len(ls))
	for i, l := range ls {
		handles[i] = l.(*drmTimeline).handle
	}
	var pin runtime.Pinner
	defer pin.Unpin()
	a := syncobjWait{
		handles: address(&pin, &handles[0]), points: address(&pin, &points[0]), count: uint32(len(ls)), flags: waitForSubmit,
		timeout: now.Nano() + int64(timeout), // a time, not a length
	}
	err := drmIoctl(ls[0].(*drmTimeline).node, nrTimelineWait, &a)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, syscall.ETIME):
		return false, nil
	}
	return false, fmt.Errorf("present: wait for a point: %w", err)
}

// address returns the address of *p, which stays there until pin is undone.
func address[T any](pin *runtime.Pinner, p *T) uint64 {
	pin.Pin(p)
	return uint64(uintptr(unsafe.Pointer(p)))
}

// Where the compositor knows no explicit synchronization, both sides find
// the fences in the dma-buf itself.
type dmaBufSyncFile struct {
	flags uint32
	fd    int32
}

// attach adds the sync_file, which it closes, to the dma-buf as a write.
func attach(dmaBuf, file int) error {
	if file < 0 {
		return nil
	}
	defer syscall.Close(file)
	const write, importSyncFile = 2, 1<<30 | 8<<16 | 'b'<<8 | 3 // DMA_BUF_SYNC_WRITE, DMA_BUF_IOCTL_IMPORT_SYNC_FILE
	a := dmaBufSyncFile{flags: write, fd: int32(file)}
	if err := ioctl(dmaBuf, importSyncFile, unsafe.Pointer(&a)); err != nil {
		return fmt.Errorf("present: add a fence to a dma-buf: %w", err)
	}
	return nil
}

// canAttach reports whether the kernel has what attach needs, which came
// with this call.
func canAttach(dmaBuf int) error {
	const read, exportSyncFile = 1, 3<<30 | 8<<16 | 'b'<<8 | 2 // DMA_BUF_SYNC_READ, DMA_BUF_IOCTL_EXPORT_SYNC_FILE
	a := dmaBufSyncFile{flags: read, fd: -1}
	if err := ioctl(dmaBuf, exportSyncFile, unsafe.Pointer(&a)); err != nil {
		return fmt.Errorf("present: this kernel has no fences for dma-bufs: %w", err)
	}
	syscall.Close(int(a.fd))
	return nil
}

func eventFD() (int, error) {
	fd, _, e := syscall.Syscall(syscall.SYS_EVENTFD2, 0, syscall.O_CLOEXEC|syscall.O_NONBLOCK, 0)
	if e != 0 {
		return -1, os.NewSyscallError("eventfd2", e)
	}
	return int(fd), nil
}

// ready reports whether nobody reads or writes one of the dma-bufs any
// more. The first of several descriptors is an eventfd, which is ready when
// it isn't zero.
func ready(timeout time.Duration, fds ...int) bool {
	const in, out = 1, 4
	type pollFD struct {
		fd              int32
		events, revents int16
	}
	ps := make([]pollFD, len(fds))
	for i, fd := range fds {
		ps[i] = pollFD{fd: int32(fd), events: out}
	}
	if len(fds) > 1 {
		ps[0].events = in
	}
	end := time.Now().Add(timeout)
	for {
		ts := syscall.NsecToTimespec(max(0, int64(time.Until(end))))
		n, _, e := syscall.Syscall6(syscall.SYS_PPOLL, uintptr(unsafe.Pointer(&ps[0])), uintptr(len(ps)), uintptr(unsafe.Pointer(&ts)), 0, 0, 0)
		if e != syscall.EINTR {
			return e == 0 && n > 0
		}
	}
}
