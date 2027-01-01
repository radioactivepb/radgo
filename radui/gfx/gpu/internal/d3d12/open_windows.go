//go:build amd64 || arm64

package d3d12

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// Options for [Open].
type Options struct {
	// Software allows Microsoft's program that stands for a card. It is
	// taken when there is no card.
	Software bool
	// Name, if not empty, must be part of the card's name.
	Name string
	// Log gets the mistakes that Direct3D's debug layer finds, if that is
	// installed. It is slow, so it is on only if Log isn't nil. Windows has
	// one Direct3D 12 device for each card in a process, so of several with
	// a Log any one gets a message.
	Log func(string)
	// Windows is for a device that shows its pictures in windows: it opens
	// Direct3D 11 too, and fails if that can't work together with it.
	Windows bool
	// NoHelper is for [device.Info].
	NoHelper error
}

// Device draws with one graphics card. It is a [device.Device].
type Device struct {
	info device.Info
	dev  object // ID3D12Device, whose methods can be called by several threads
	// notZeroed is the flag for memory that needn't be cleared, if this
	// Windows has it.
	notZeroed uint32

	// life is held for reading while objects are used without mu. It is
	// taken after mu, if both are.
	life  sync.RWMutex
	fence object        // reaches the number of each frame that is drawn
	done  atomic.Uint64 // which the fence had when somebody looked last
	gone  win32.Handle  // the event that the device is lost
	// screen is nil for a device that shows nothing.
	screen *screen

	mu        sync.Mutex // guards what follows
	queue     object
	last      uint64 // the number of the frame submitted last
	messages  object // ID3D12InfoQueue, or none
	log       func(string)
	root      object
	zeros     buffer
	pipelines map[pipelineKey]object
	args      arguments
	barriers  []barrier
	scratch   [len(formats)]*texture // for copies inside a texture
	reader    commands
	lim       limits
	free      []*frame
	flying    []*frame      // in the order they were submitted
	looked    time.Time     // at them, the last time
	sent      time.Time     // when the last one was submitted
	restIn    time.Duration // restAfter, but for tests
	resting   *time.Timer   // until rest, or nil
	graves    []grave       // likewise
	wakers    map[waker]func()
	released  bool

	mem      sync.Mutex // guards what follows; may be taken while mu is held
	live     map[*texture]struct{}
	textures arena // of 64 KB pages
	targets  arena
	views    descriptors // of the textures, to be copied to frames
	outputs  descriptors // for drawing on them
	empty    uintptr     // the view of no texture
	step     uintptr     // from a view to the next one in a heap

	errMu sync.Mutex
	err   error
}

// arguments are structs that calls point to. They are here because the
// arguments of a system call have to stay in their place in memory, and new
// ones for each call would be garbage.
type arguments struct {
	view   viewport
	clip   rect
	from   box
	color  [4]float32
	size   [4]float32
	lists  [1]object
	heaps  [1]object
	buffer vertexBufferView
	output uintptr
	to, at copyLocation

	words bufferView
	views [resources]uintptr // of the textures and the words
	ones  [resources]uint32
	seven uint32
	table uintptr
}

// The debug layer is for the whole process, and turning it on takes away the
// devices that there are.
var debugLayer struct {
	sync.Mutex
	on, never bool
}

// debug turns the debug layer on, if it is wanted and possible.
func debug(wanted bool) {
	l := &debugLayer
	l.Lock()
	defer l.Unlock()
	if !wanted {
		l.never = !l.on
		return
	}
	if l.on || l.never || getDebugInterface.Find() != nil {
		return
	}
	var x object
	if r, _, _ := getDebugInterface.Call(uintptr(unsafe.Pointer(&idDebug)), uintptr(unsafe.Pointer(&x))); int32(uint32(r)) < 0 {
		return // it isn't installed
	}
	x.call(debugEnable)
	x.release()
	l.on = true
}

// Open opens the graphics card that Windows puts first, or the first whose
// name fits.
func Open(o Options) (*Device, error) {
	gone, err := win32.CreateEvent(true, false)
	if err != nil {
		return nil, fmt.Errorf("d3d12: %w", err)
	}
	d := &Device{info: device.Info{NoHelper: o.NoHelper}, pipelines: map[pipelineKey]object{}, wakers: map[waker]func(){}, live: map[*texture]struct{}{}, lim: cardLimits, restIn: restAfter, log: o.Log, gone: gone}
	// Tickets need it for as long as there are any.
	runtime.AddCleanup(d, func(h win32.Handle) { win32.CloseHandle(h) }, gone)
	if err = d.open(o); err != nil {
		// If the card was lost meanwhile, that says why.
		if d.dev != 0 {
			if gone := d.dev.try("the graphics card is gone", devGetRemovedReason); gone != nil {
				err = gone
			}
		}
		d.Close()
		return nil, fmt.Errorf("d3d12: %w", err)
	}
	return d, nil
}

const softwareName = "Microsoft WARP"

func (d *Device) open(o Options) error {
	for _, p := range []*win32.Proc{createDevice, serializeRootSignature, createDXGIFactory} {
		if err := p.Find(); err != nil {
			return err
		}
	}
	debug(o.Log != nil)
	var factory object
	r, _, _ := createDXGIFactory.Call(uintptr(unsafe.Pointer(&idFactory4)), uintptr(unsafe.Pointer(&factory)))
	if err := check("CreateDXGIFactory1", r); err != nil {
		return err
	}
	defer factory.release()
	var failed error
	for i := uintptr(0); ; i++ {
		var a object
		if err := factory.try("EnumAdapters1", factoryEnumAdapters1, i, uintptr(unsafe.Pointer(&a))); err != nil {
			break // there are no more
		}
		ok, err := d.tryCard(a, o)
		a.release()
		if ok {
			return nil
		}
		if d.dev != 0 {
			return err // that is as far as another card would get
		}
		if failed == nil {
			failed = err
		}
	}
	if o.Software && strings.Contains(softwareName, o.Name) {
		var a object
		if err := factory.try("EnumWarpAdapter", factoryEnumWarpAdapter, uintptr(unsafe.Pointer(&idAdapter1)), uintptr(unsafe.Pointer(&a))); err != nil {
			return err
		}
		defer a.release()
		d.info.Software, d.lim = true, softwareLimits
		return d.create(a, softwareName, o)
	}
	switch {
	case failed != nil:
		return failed
	case o.Name != "":
		return fmt.Errorf("there is no graphics card with %q in its name", o.Name)
	}
	return errors.New("there is no graphics card")
}

// tryCard opens a card if it is one and its name fits.
func (d *Device) tryCard(a object, o Options) (bool, error) {
	var desc adapterDesc
	if err := a.try("GetDesc1", adapterGetDesc1, uintptr(unsafe.Pointer(&desc))); err != nil {
		return false, err
	}
	name := syscall.UTF16ToString(desc.Name[:])
	const softwareFlag, microsoft, basicRender = 2, 0x1414, 0x8c
	if desc.Flags&softwareFlag != 0 || desc.Vendor == microsoft && desc.Device == basicRender || !strings.Contains(name, o.Name) {
		return false, nil
	}
	err := d.create(a, name, o)
	return err == nil, err
}

func (d *Device) create(adapter object, name string, o Options) error {
	r, _, _ := createDevice.Call(uintptr(adapter), level11_0, uintptr(unsafe.Pointer(&idDevice)), uintptr(unsafe.Pointer(&d.dev)))
	if err := check("D3D12CreateDevice", r); err != nil {
		return err
	}
	d.info.Name = name + " (Direct3D 12)" // else nobody could tell
	if x, err := d.dev.query(&idDevice8); err == nil {
		d.notZeroed = heapFlagNotZeroed
		x.release()
	}
	if d.log != nil {
		if d.messages, _ = d.dev.query(&idInfoQueue); d.messages != 0 { // without it nothing is logged
			// A clear is as fast as can be only in the colour that the
			// texture was made for. That isn't a mistake.
			ids := [...]uint32{clearColorMismatch}
			var f infoFilter
			var pin runtime.Pinner
			defer pin.Unpin()
			pin.Pin(&ids)
			f.Deny.IDs, f.Deny.PointerToIDs = uint32(len(ids)), uintptr(unsafe.Pointer(&ids))
			if err := d.messages.try("PushStorageFilter", queuePushFilter, uintptr(unsafe.Pointer(&f))); err != nil {
				return err
			}
		}
	}
	if err := d.setup(o); err != nil || !o.Windows {
		return err
	}
	return d.openScreen(adapter, o.Log)
}

func (d *Device) setup(o Options) error {
	d.info.MaxTexture, d.info.DualSource = 16384, true // as every card of level 11
	desc := queueDesc{}
	if err := d.dev.try("CreateCommandQueue", devCreateCommandQueue, uintptr(unsafe.Pointer(&desc)), uintptr(unsafe.Pointer(&idQueue)), uintptr(unsafe.Pointer(&d.queue))); err != nil {
		return err
	}
	var err error
	flags := uintptr(0)
	if o.Windows {
		flags = fenceFlagShared
	}
	if d.fence, err = d.newFence(flags); err != nil {
		return err
	}
	d.views = descriptors{d: d, kind: descriptorsShader}
	d.outputs = descriptors{d: d, kind: descriptorsTarget}
	d.step = d.dev.call(devDescriptorIncrement, descriptorsShader)
	d.args.seven = resources
	for i := range d.args.ones {
		d.args.ones[i] = 1
	}
	if d.empty, err = d.views.take(); err != nil {
		return err
	}
	d.view(0, device.BGRA8, d.empty)
	if d.zeros, err = d.newBuffer(heapUpload, 1); err != nil {
		return err
	}
	clear(d.zeros.mem)
	return d.newPipelines()
}

func (d *Device) newFence(flags uintptr) (object, error) {
	var x object
	err := d.dev.try("CreateFence", devCreateFence, 0, flags, uintptr(unsafe.Pointer(&idFence)), uintptr(unsafe.Pointer(&x)))
	return x, err
}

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
		d.err = fmt.Errorf("d3d12: %w", err)
		win32.SetEvent(d.gone)
	}
	return d.err
}

// errMemory is part of the errors that only mean that memory is used up.
var errMemory = errors.New("d3d12: out of memory")

// problem sorts errors: running out of memory is an ordinary one, all
// others mean that the device is lost.
func (d *Device) problem(err error) error {
	if errors.Is(err, errMemory) {
		return err
	}
	if code(err) == outOfMemory && d.dev.call(devGetRemovedReason) == 0 {
		return fmt.Errorf("%w: %w", errMemory, err)
	}
	return d.fail(err)
}

// removed finds out if the card is gone, which most calls don't say.
func (d *Device) removed() error {
	if err := d.dev.try("the graphics card is gone", devGetRemovedReason); err != nil {
		return d.fail(err)
	}
	return nil
}

// report gives the messages of the debug layer to log. d.mu is held.
func (d *Device) report() {
	if d.messages == 0 {
		return
	}
	n := d.messages.call(queueCount)
	for i := range n {
		var size uintptr
		d.messages.call(queueGetMessage, i, 0, uintptr(unsafe.Pointer(&size)))
		if size < unsafe.Sizeof(infoMessage{}) {
			continue
		}
		b := make([]uintptr, (size+unsafe.Sizeof(size)-1)/unsafe.Sizeof(size))
		if int32(uint32(d.messages.call(queueGetMessage, i, uintptr(unsafe.Pointer(&b[0])), uintptr(unsafe.Pointer(&size))))) < 0 {
			continue // another device took it
		}
		m := (*infoMessage)(unsafe.Pointer(&b[0]))
		const warning = 2 // 0 is corruption, 1 an error
		if m.Severity <= warning {
			text := unsafe.Slice(win32.FromLParam[byte](m.Description), m.Length)
			d.log(fmt.Sprintf("%s (%d)", bytes.TrimRight(text, "\x00"), m.ID))
		}
		runtime.KeepAlive(b)
	}
	d.messages.call(queueClear)
}

// Lose makes the device lost, as when the card is taken out or its driver
// starts again. It is for tests.
func (d *Device) Lose(err error) { d.fail(err) }

// Close ends the device. Frames that the card hasn't drawn yet count as done.
// It waits for them all the same, as Direct3D doesn't keep what they use.
func (d *Device) Close() {
	d.fail(errors.New("closed"))
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.released {
		return
	}
	d.released = true
	if d.resting != nil {
		d.resting.Stop()
	}
	if d.screen != nil {
		d.screen.giveUp()
	}
	idle := d.fence == 0 || d.idle(d.last, d.lim.slot)
	d.life.Lock()
	defer d.life.Unlock()
	frames := append(d.free, d.flying...)
	d.free, d.flying = nil, nil
	if !idle {
		return // the card may still use everything, so it is left to the process's end
	}
	d.report()
	for _, f := range frames {
		f.release()
	}
	for _, g := range d.graves {
		g.release(d)
	}
	d.graves = nil
	d.reader.release()
	d.zeros.release()
	for _, x := range d.pipelines {
		x.release()
	}
	d.mem.Lock()
	left := slices.Collect(maps.Keys(d.live))
	d.live = nil
	d.mem.Unlock()
	for _, t := range left { // Free does nothing any more
		if t.shared != nil {
			t.shared.texture.Free()
		}
		t.memory.release(d)
	}
	d.mem.Lock()
	defer d.mem.Unlock()
	for _, a := range []*arena{&d.textures, &d.targets} {
		for _, b := range a.blocks {
			object(b.heap).release()
		}
	}
	d.views.release()
	d.outputs.release()
	if d.screen != nil {
		d.screen.close()
	}
	for _, x := range []object{d.root, d.messages, d.queue, d.fence, d.dev} {
		x.release()
	}
	d.dev, d.fence = 0, 0
}

// idle waits until the card has drawn frame n, or is gone, and reports
// whether it did.
func (d *Device) idle(n uint64, timeout time.Duration) bool {
	if d.passed(n) {
		return true
	}
	e, err := win32.CreateEvent(true, false)
	if err != nil {
		return false
	}
	defer closeLater(e)
	if d.fence.try("SetEventOnCompletion", fenceSetEvent, uintptr(n), uintptr(e)) != nil {
		return false
	}
	return wait(timeout, e) == 0
}
