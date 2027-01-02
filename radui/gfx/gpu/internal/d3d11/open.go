//go:build windows

package d3d11

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/d3d11/shaders"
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
	// installed. It is slow, so it is on only if Log isn't nil.
	Log func(string)
	// Adapter, if not zero, is the IDXGIAdapter of the card to open. The
	// other options but Log have no meaning then.
	Adapter uintptr
	// NoHelper is for [device.Info].
	NoHelper error
}

// Device draws with one graphics card. It is a [device.Device].
type Device struct {
	info device.Info
	dev  object // ID3D11Device, whose methods can be called by several threads

	life     sync.RWMutex // held for reading by calls of dev without mu, taken before it
	mu       sync.Mutex   // held during calls of ctx, and guards what follows
	ctx      object       // ID3D11DeviceContext1
	dxgi     object       // IDXGIDevice2
	queue    object       // ID3D11InfoQueue, or none
	log      func(string)
	vertex   object
	pixel    [device.NumShaders]object
	layout   object
	raster   object
	blends   map[device.Blend]object
	sizes    object // the constant buffer
	parts    programParts
	programs []*program // that can be used
	streams  [2]streamBuffer
	args     arguments
	lim      limits
	free     []*frame
	flying   []flying      // in the order they were submitted
	looked   time.Time     // at them, the last time
	sent     time.Time     // when the last one was submitted
	restIn   time.Duration // restAfter, but for tests
	resting  *time.Timer   // until rest, or nil
	wakers   map[waker]func()
	flush    bool // textures were freed since the last one
	released bool

	errMu sync.Mutex
	err   error
	gone  win32.Handle // the event that the device is lost
}

// arguments are structs that calls point to. They are here because the
// arguments of a system call have to stay in their place in memory, and new
// ones for each call would be garbage.
type arguments struct {
	view     viewport
	clip     rect
	from     box
	color    [4]float32
	resource [resources]object
	sampler  [device.MaxTextures]object
	answer   [2]uint64
	target   object
	buffer   object
	stride   uint32
	offset   uint32
	mapped   mapped
}

// push is the constant buffer of our own shaders.
type push struct {
	target [2]float32
	args   [6]uint32
}

// resources is how many of the pixel shader's slots are used: by our own shaders
// the first for the textures and the words, by programs of apps up to all.
const resources = max(device.Slots+1, device.MaxTextures)

var pixelShaders = [device.NumShaders]string{
	device.Paint: "paint.frag", device.Composite: "composite.frag", device.PaintLCD: "paint_lcd.frag", device.Effects: "effects.frag",
	device.Video: "video.frag", device.Encode: "encode.frag",
}

// Open opens the graphics card that Windows puts first, or the first whose
// name fits.
func Open(o Options) (*Device, error) {
	gone, err := win32.CreateEvent(true, false)
	if err != nil {
		return nil, fmt.Errorf("d3d11: %w", err)
	}
	d := &Device{info: device.Info{NoHelper: o.NoHelper}, blends: map[device.Blend]object{}, wakers: map[waker]func(){}, lim: cardLimits, restIn: restAfter, log: o.Log, gone: gone}
	// Tickets need it for as long as there are any.
	runtime.AddCleanup(d, func(h win32.Handle) { win32.CloseHandle(h) }, gone)
	err = d.open(o)
	if err == nil {
		if err = d.setup(); err != nil {
			// If the card was lost meanwhile, that says why.
			if gone := d.dev.try("the graphics card is gone", devGetRemovedReason); gone != nil {
				err = gone
			}
		}
	}
	if err != nil {
		d.Close()
		return nil, fmt.Errorf("d3d11: %w", err)
	}
	hadCard.Store(true)
	return d, nil
}

func (d *Device) open(o Options) error {
	if err := createDevice.Find(); err != nil {
		return err
	}
	if a := object(o.Adapter); a != 0 {
		var err error
		if d.info.Name, d.info.Software, err = describe(a); err != nil {
			return err
		}
		if d.info.Software {
			d.lim = softwareLimits
		}
		return d.create(a, driverUnknown, o.Log != nil)
	}
	if err := createDXGIFactory.Find(); err != nil {
		return err
	}
	var factory object
	r, _, _ := createDXGIFactory.Call(uintptr(unsafe.Pointer(&idFactory1)), uintptr(unsafe.Pointer(&factory)))
	if err := check("CreateDXGIFactory1", r); err != nil {
		return err
	}
	defer factory.release()
	var failed error
	var warp object // the program, as the system's list has it
	defer func() { warp.release() }()
	for i := uintptr(0); ; i++ {
		var a object
		if err := factory.try("EnumAdapters1", factoryEnumAdapters1, i, uintptr(unsafe.Pointer(&a))); err != nil {
			break // there are no more
		}
		name, software, err := describe(a)
		if err == nil && !software && strings.Contains(name, o.Name) {
			if err = d.create(a, driverUnknown, o.Log != nil); err == nil {
				a.release()
				d.info.Name = name
				return nil
			}
		}
		if err == nil && software && warp == 0 {
			warp = a
			continue
		}
		a.release()
		if err != nil && failed == nil {
			failed = err
		}
	}
	if o.Software && strings.Contains(softwareName, o.Name) {
		d.info.Name, d.info.Software, d.lim = softwareName, true, softwareLimits
		if warp != 0 { // so that a decoder can open the same one
			return d.create(warp, driverUnknown, o.Log != nil)
		}
		return d.create(0, driverWARP, o.Log != nil)
	}
	if failed == nil {
		failed = ErrNoCard
		if o.Name != "" {
			failed = fmt.Errorf("%w with %q in its name", ErrNoCard, o.Name)
		}
	}
	return failed
}

var instanceName = [...]byte{'I', 'N', 'S', 'T', 'A', 'N', 'C', 'E', 0}

const softwareName = "Microsoft WARP"

func describe(adapter object) (name string, software bool, err error) {
	var a adapterDesc
	err = adapter.try("GetDesc1", adapterGetDesc1, uintptr(unsafe.Pointer(&a)))
	const softwareFlag, microsoft, basicRender = 2, 0x1414, 0x8c
	return syscall.UTF16ToString(a.Name[:]), a.Flags&softwareFlag != 0 || a.Vendor == microsoft && a.Device == basicRender, err
}

func (d *Device) create(adapter object, driver uintptr, debug bool) error {
	flags := uintptr(createBGRA)
	if debug {
		flags |= createDebug
	}
	levels := [...]uint32{level11_1, level11_0}
	var level uint32
	var ctx object
	r, _, _ := createDevice.Call(uintptr(adapter), driver, 0, flags, uintptr(unsafe.Pointer(&levels)), uintptr(len(levels)), 7,
		uintptr(unsafe.Pointer(&d.dev)), uintptr(unsafe.Pointer(&level)), uintptr(unsafe.Pointer(&ctx)))
	if uint32(r) == sdkLayersMissing && debug {
		return d.create(adapter, driver, false)
	}
	if err := check("D3D11CreateDevice", r); err != nil {
		return err
	}
	defer ctx.release()
	var err error
	if d.ctx, err = ctx.query(&idContext1); err != nil {
		return err
	}
	if d.dxgi, err = d.dev.query(&idDXGIDevice); err != nil {
		return err
	}
	var a object
	if err := d.dxgi.try("GetAdapter", dxgiGetAdapter, uintptr(unsafe.Pointer(&a))); err != nil {
		return err
	}
	defer a.release()
	var about adapterDesc
	if err := a.try("GetDesc1", adapterGetDesc1, uintptr(unsafe.Pointer(&about))); err != nil {
		return err
	}
	binary.LittleEndian.PutUint32(d.info.Card[:], about.LUID[0])
	binary.LittleEndian.PutUint32(d.info.Card[4:], about.LUID[1])
	// Present waits for the card when this many frames of all windows are
	// under way, 3 unless told otherwise, and other Apps would wait with it.
	// Each window has a lower limit of its own.
	const most = 16
	if err := d.dxgi.try("SetMaximumFrameLatency", dxgiSetMaximumFrameLatency, most); err != nil {
		return err
	}
	if debug {
		d.queue, _ = d.dev.query(&idInfoQueue) // without it nothing is logged
	}
	return nil
}

func (d *Device) setup() error {
	d.info.MaxTexture, d.info.DualSource = 16384, true // as every card of level 11
	if d3dCompile.Find() == nil {
		d.info.Programs = device.HLSL
	}
	vs, err := shaders.Compiled("paint.vert")
	if err != nil {
		return err
	}
	if err := d.dev.try("CreateVertexShader", devCreateVertexShader, uintptr(unsafe.Pointer(&vs[0])), uintptr(len(vs)), 0, uintptr(unsafe.Pointer(&d.vertex))); err != nil {
		return err
	}
	for i, name := range pixelShaders {
		ps, err := shaders.Compiled(name)
		if err != nil {
			return err
		}
		if err := d.dev.try("CreatePixelShader", devCreatePixelShader, uintptr(unsafe.Pointer(&ps[0])), uintptr(len(ps)), 0, uintptr(unsafe.Pointer(&d.pixel[i]))); err != nil {
			return err
		}
	}
	// The six words of a device.Instance.
	elements := make([]inputElement, device.InstanceSize/4)
	for i := range elements {
		elements[i] = inputElement{
			Name: uintptr(unsafe.Pointer(&instanceName[0])), Index: uint32(i), Format: formatR32UInt, Offset: uint32(4 * i), Class: 1, N: 1,
		}
	}
	err = d.dev.try("CreateInputLayout", devCreateInputLayout, uintptr(unsafe.Pointer(&elements[0])), uintptr(len(elements)),
		uintptr(unsafe.Pointer(&vs[0])), uintptr(len(vs)), uintptr(unsafe.Pointer(&d.layout)))
	if err != nil {
		return err
	}
	raster := rasterizerDesc{Fill: 3, Cull: 1, DepthClip: 1, Scissor: 1}
	if err := d.dev.try("CreateRasterizerState", devCreateRasterizerState, uintptr(unsafe.Pointer(&raster)), uintptr(unsafe.Pointer(&d.raster))); err != nil {
		return err
	}
	if d.sizes, err = d.newBuffer(bufferDesc{Size: uint32(unsafe.Sizeof(push{})), Usage: usageDynamic, Bind: bindConstant, CPU: cpuWrite}); err != nil {
		return err
	}
	return nil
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
		d.err = fmt.Errorf("d3d11: %w", err)
		win32.SetEvent(d.gone)
	}
	return d.err
}

// errMemory is part of the errors that only mean that memory is used up.
var errMemory = errors.New("d3d11: out of memory")

// problem sorts errors: running out of memory is an ordinary one, all
// others mean that the device is lost.
func (d *Device) problem(err error) error {
	var c *callError
	if errors.As(err, &c) && uint32(c.result) == outOfMemory {
		if r := d.dev.call(devGetRemovedReason); r == 0 {
			return fmt.Errorf("%w: %w", errMemory, err)
		}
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
	if d.queue == 0 {
		return
	}
	n := d.queue.call(queueCount) // of 64 bits, but there are never so many
	for i := range n {
		var size uintptr
		d.message(i, 0, &size)
		if size < unsafe.Sizeof(infoMessage{}) {
			continue
		}
		b := make([]uintptr, (size+unsafe.Sizeof(size)-1)/unsafe.Sizeof(size))
		d.message(i, uintptr(unsafe.Pointer(&b[0])), &size)
		m := (*infoMessage)(unsafe.Pointer(&b[0]))
		const warning = 2 // 0 is corruption, 1 an error
		if m.Severity <= warning {
			text := unsafe.Slice(win32.FromLParam[byte](m.Description), m.Length)
			d.log(string(bytes.TrimRight(text, "\x00")))
		}
		runtime.KeepAlive(b)
	}
	d.queue.call(queueClear)
}

// message copies message i to the memory at to, or returns its size.
//
//go:uintptrescapes
func (d *Device) message(i, to uintptr, size *uintptr) {
	if unsafe.Sizeof(i) == 4 {
		d.queue.call(queueGetMessage, i, 0, to, uintptr(unsafe.Pointer(size)))
	} else {
		d.queue.call(queueGetMessage, i, to, uintptr(unsafe.Pointer(size)))
	}
}

// Lose makes the device lost, as when the card is taken out or its driver
// starts again. It is for tests.
func (d *Device) Lose(err error) { d.fail(err) }

// Close ends the device. Frames that the card hasn't drawn yet count as done.
func (d *Device) Close() {
	d.fail(errors.New("closed"))
	d.life.Lock()
	defer d.life.Unlock()
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.released {
		return
	}
	d.released = true
	if d.resting != nil {
		d.resting.Stop()
	}
	for _, f := range d.flying {
		f.Done() // closes its event
	}
	d.free, d.flying = nil, nil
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
	for _, p := range d.programs {
		p.release()
	}
	d.programs = nil
	d.parts.release()
	for _, x := range []object{d.vertex, d.layout, d.raster, d.sizes, d.queue, d.dxgi, d.ctx, d.dev} {
		x.release()
	}
}
