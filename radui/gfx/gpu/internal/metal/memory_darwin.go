//go:build arm64

package metal

import (
	"errors"
	"fmt"
	"os"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/objc"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// imported is memory of the caller's that the card can read, such as some
// that processes share.
type imported struct {
	size   int
	buffer objc.ID // an MTLBuffer
}

// Import has the stream i of f (0 Instances, 1 Paints, 2 Texels) hold the
// first n bytes of mem, which the card then reads without a copy. mem has
// whole pages that aren't Go's. They must stay until the frame is drawn, and
// the device keeps them in mind until Forget.
func (d *Device) Import(f *device.Frame, i int, mem []byte, n int) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	x, err := d.own(f)
	if err != nil {
		return err
	}
	if i < instances || i > texels || n < 0 || n > len(mem) {
		return errors.New("metal: import of a stream that isn't there, or of too much")
	}
	if n == 0 {
		x.streams()[i].Set(nil, 0)
		return nil // whatever mem is
	}
	b, err := d.imported(mem)
	if err != nil {
		return err
	}
	x.buffers[i].Release()
	x.buffers[i], x.lent = b.Retain(), true
	x.streams()[i].Set(mem, n)
	return nil
}

// imported returns the buffer for mem. d.mu is held.
func (d *Device) imported(mem []byte) (objc.ID, error) {
	page := uintptr(os.Getpagesize())
	at := unsafe.SliceData(mem)
	if len(mem) == 0 || len(mem) > d.maxBuffer || uintptr(unsafe.Pointer(at))%page != 0 || uintptr(len(mem))%page != 0 {
		return 0, fmt.Errorf("metal: import of %d bytes at %p", len(mem), at)
	}
	if m, ok := d.imports[at]; ok {
		if m.size != len(mem) {
			return 0, errors.New("metal: import of a part of other memory")
		}
		return m.buffer, nil
	}
	if err := d.Err(); err != nil {
		return 0, err
	}
	var b objc.ID
	pooled(func() {
		b = d.card.Send("newBufferWithBytesNoCopy:length:options:deallocator:", unsafe.Pointer(at), len(mem), 0, 0)
	})
	if b == 0 {
		return 0, fmt.Errorf("%w for an import of %d bytes", ErrMemory, len(mem))
	}
	d.imports[at] = imported{len(mem), b}
	return b, nil
}

// Forget says that memory will go away that Import has seen. No frame that
// uses it is in flight any more.
func (d *Device) Forget(mem []byte) {
	d.mu.Lock()
	defer d.mu.Unlock()
	at := unsafe.SliceData(mem)
	if m, ok := d.imports[at]; ok {
		_ = d.collect() // the frames that are done let go of it too
		m.buffer.Release()
		delete(d.imports, at)
	}
}
