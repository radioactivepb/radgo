//go:build windows

package d3d11

import (
	"errors"
	"sync"
	"syscall"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/win32"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

func (d *Device) NewFrame() (*device.Frame, error) { return &device.Frame{}, d.Err() }
func (d *Device) Ready(any, func()) (bool, error)  { return d.Err() == nil, d.Err() }
func (d *Device) Drop(f *device.Frame)             {}

func (d *Device) Submit(f *device.Frame) (device.Ticket, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.Err(); err != nil {
		return nil, err
	}
	for _, o := range f.Ops {
		if o.Pass != nil {
			for _, w := range o.Pass.Draws {
				for _, t := range w.Textures {
					if t != nil && t.(*texture).freed {
						return nil, errors.New("freed")
					}
				}
			}
		}
	}
	if err := d.draw(f); err != nil {
		return nil, err
	}
	e, err := win32.CreateEvent(true, false)
	if err != nil {
		return nil, err
	}
	if err := d.dxgi.try("EnqueueSetEvent", dxgiEnqueueSetEvent, uintptr(e)); err != nil {
		return nil, d.fail(err)
	}
	d.report()
	return &ticket{e: e}, d.removed()
}

type ticket struct {
	mu   sync.Mutex
	e    win32.Handle
	done bool
}

func (t *ticket) Done() bool { return t.Wait(0) }
func (t *ticket) Wait(timeout time.Duration) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.done {
		r, _ := syscall.WaitForSingleObject(syscall.Handle(t.e), uint32(timeout/time.Millisecond))
		if t.done = r == 0; t.done {
			win32.CloseHandle(t.e)
		}
	}
	return t.done
}

func (d *Device) Close() {
	d.fail(errors.New("closed"))
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.released {
		return
	}
	d.released = true
	if d.ctx != 0 {
		d.ctx.call(ctxClearState)
	}
	for _, b := range d.blends {
		b.release()
	}
	for _, x := range d.pixel {
		x.release()
	}
	for i := range d.streams {
		d.streams[i].release()
	}
	for _, x := range []object{d.vertex, d.layout, d.raster, d.sizes, d.queue, d.dxgi, d.ctx, d.dev} {
		x.release()
	}
}
