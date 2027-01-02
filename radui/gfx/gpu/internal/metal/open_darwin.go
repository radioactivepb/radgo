//go:build arm64

package metal

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/objc"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// Options for [Open].
type Options struct {
	// Name, if not empty, must be part of the card's name.
	Name string
	// NoHelper is for [device.Info].
	NoHelper error
}

// Device draws with the Mac's graphics card. It is a [device.Device].
type Device struct {
	info       device.Info
	card       objc.ID // an MTLDevice
	queue      objc.ID // of the command buffers
	event      objc.ID // an MTLSharedEvent, whose value is the number of the last frame drawn
	maxBuffer  int     // bytes
	sel        selectors
	functions  [device.NumShaders]functions
	lim        limits
	drawStatus func(objc.ID) uint64 // of a command buffer; tests have another
	schedule   func(objc.ID)        // waits until the driver has taken one over; tests have another

	errMu sync.Mutex
	err   error
	lost  chan struct{} // closed when err is set
	// stuck counts the frames that somebody has waited for in vain and that
	// the driver still hasn't taken over. Nobody else waits meanwhile.
	stuck atomic.Int32

	mu        sync.Mutex // held during calls that use what is below
	call      caller
	pipelines map[pipelineKey]objc.ID
	imports   map[*byte]imported // by the address
	parts     programParts
	programs  []*program // that can be used
	dummy     *texture   // where a draw has no texture
	nothing   objc.ID    // a buffer where a frame has no paints
	free      []*frame
	flying    []*frame // submitted, oldest first
	serial    uint64   // of the last submitted frame
	wakers    map[waker]func()
	released  bool
}

var _ device.Device = (*Device)(nil)

// errNoCard is the error of Open on a Mac without a card.
var errNoCard = errors.New("this Mac has no graphics card that Metal can use")

// systemDevice returns the graphics card, an MTLDevice that the caller
// releases. A Mac with Apple silicon has one.
func systemDevice() (objc.ID, error) {
	if err := objc.Load(); err != nil {
		return 0, err
	}
	for _, name := range []string{"CoreGraphics", "Metal"} { // Metal finds the card through the other
		if err := objc.Framework(name); err != nil {
			return 0, err
		}
	}
	var dev uintptr
	var err error
	pooled(func() { dev, err = objc.CallFunc("MTLCreateSystemDefaultDevice") })
	if err == nil && dev == 0 {
		err = errNoCard
	}
	return objc.ID(dev), err
}

// Open opens the graphics card and compiles the shaders.
func Open(o Options) (*Device, error) {
	card, err := systemDevice()
	if err != nil {
		return nil, fmt.Errorf("metal: %w", err)
	}
	d := &Device{card: card, pipelines: map[pipelineKey]objc.ID{}, imports: map[*byte]imported{}, wakers: map[waker]func(){}, lim: cardLimits, lost: make(chan struct{})}
	pooled(func() { err = d.open(o) })
	if err != nil {
		d.Close()
		return nil, fmt.Errorf("metal: %w", err)
	}
	return d, nil
}

func (d *Device) open(o Options) error {
	d.info = device.Info{
		Name: d.card.Send("name").GoString(),
		// As all cards of Apple silicon have it.
		MaxTexture: 16384, DualSource: true,
		Programs: device.MetalText,
		NoHelper: o.NoHelper,
	}
	if !strings.Contains(d.info.Name, o.Name) {
		return fmt.Errorf("%s is not the card %q", d.info.Name, o.Name)
	}
	d.sel.load()
	d.call.msgSend = objc.Func("objc_msgSend")
	d.drawStatus = func(cb objc.ID) uint64 { return cb.SendUint("status") }
	d.schedule = func(cb objc.ID) { cb.Send("waitUntilScheduled") }
	d.maxBuffer = int(min(d.card.SendUint("maxBufferLength"), math.MaxInt))
	if d.queue = d.card.Send("newCommandQueue"); d.queue == 0 {
		return errors.New("no command queue")
	}
	d.queue.Send("setLabel:", objc.String("radgo"))
	if d.event = d.card.Send("newSharedEvent"); !d.event.RespondsTo("waitUntilSignaledValue:timeoutMS:") {
		return errors.New("macOS is too old")
	}
	for i, name := range shaderNames {
		if name == "" {
			continue // device.Encode: there is no HDR yet
		}
		var err error
		if d.functions[i], err = compile(d.card, name); err != nil {
			return err
		}
	}
	for _, k := range usualPipelines() {
		if _, err := d.pipeline(k); err != nil {
			return err
		}
	}
	t, err := d.newTexture(device.BGRA8, 1, 1, false)
	if err != nil {
		return err
	}
	d.dummy = t
	if d.nothing, _ = d.newBuffer(256); d.nothing == 0 {
		return ErrMemory
	}
	return nil
}

// pipeline returns the pipeline for k. d.mu is held, but in Open.
func (d *Device) pipeline(k pipelineKey) (objc.ID, error) {
	if p, ok := d.pipelines[k]; ok {
		return p, nil
	}
	p, err := newPipeline(d.card, d.functions[k.shader], k)
	if err == nil {
		d.pipelines[k] = p
	}
	return p, err
}

// Info returns what is known about the card.
func (d *Device) Info() device.Info { return d.info }

// Err returns why the device is lost, or nil.
func (d *Device) Err() error {
	d.errMu.Lock()
	defer d.errMu.Unlock()
	return d.err
}

// fail notes that the device is lost, unless it was before, and returns the
// first reason.
func (d *Device) fail(err error) error {
	d.errMu.Lock()
	defer d.errMu.Unlock()
	if d.err == nil {
		d.err = fmt.Errorf("metal: %w", err)
		close(d.lost)
	}
	return d.err
}

// ErrMemory is the error for memory that is used up, after which the device
// goes on.
var ErrMemory = errors.New("metal: out of memory")

// Lose makes the device lost, as when the card fails. It is for tests.
func (d *Device) Lose(err error) { d.fail(err) }

// Close ends the device. Frames that the card hasn't drawn yet count as
// done; Metal keeps what they use until they are.
func (d *Device) Close() {
	d.fail(errors.New("the device is closed"))
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.released {
		return
	}
	d.released = true
	pooled(func() {
		for _, f := range d.flying {
			f.release()
		}
		for _, f := range d.free {
			f.release()
		}
		d.flying, d.free = nil, nil
		for _, p := range d.pipelines {
			p.Release()
		}
		clear(d.pipelines)
		for _, p := range d.programs {
			p.release()
		}
		d.programs = nil
		d.parts.release()
		for _, m := range d.imports {
			m.buffer.Release()
		}
		clear(d.imports)
		for i := range d.functions {
			d.functions[i].release()
		}
		if d.dummy != nil {
			d.dummy.image.Release()
		}
		d.nothing.Release()
		d.event.Release() // tickets have their own hold on it
		d.queue.Release()
		// The card stays: a frame that somebody has may still grow, and
		// there is only one MTLDevice for all.
	})
}

// limits are how long the device waits before it gives up.
type limits struct {
	slot      time.Duration // for frames in flight to finish
	frame     time.Duration // for the card to draw a frame, from its submission
	taken     time.Duration // for the driver to take a frame over, from its submission
	scheduled time.Duration // the same, before device.ErrBusy: a window stands still
}

// macOS stops a frame that takes the card too long by itself. One that is
// busy with a game may take a while all the same.
var cardLimits = limits{slot: 2 * time.Second, frame: 10 * time.Second, taken: 4 * time.Second, scheduled: time.Second}
