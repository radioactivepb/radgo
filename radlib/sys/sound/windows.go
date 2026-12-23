//go:build windows

package sound

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/internal/wincom"
	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// The Windows backend: WASAPI in shared mode, event driven. The audio
// engine converts sample rate and channels (AUTOCONVERTPCM). Every
// object is used on one thread in the multithreaded apartment.

var (
	clsidMMDeviceEnumerator  = wincom.MustGUID("{BCDE0395-E52F-467C-8E3D-C4579291692E}")
	iidIMMDeviceEnumerator   = wincom.MustGUID("{A95664D2-9614-4F35-A746-DE8DB63617E6}")
	iidIMMNotificationClient = wincom.MustGUID("{7991EEC9-7E89-4D85-8390-6C703CEC60C0}")
	iidIAudioClient          = wincom.MustGUID("{1CB9AD4C-DBFA-4C32-B178-C2F568A703B2}")
	iidIAudioRenderClient    = wincom.MustGUID("{F294ACFC-3146-4483-A7BF-ADDCA7C260E2}")
	iidIAudioSessionControl  = wincom.MustGUID("{F4B1A599-7266-4319-A8CA-E70ACB11E8CD}")
	subtypeFloat             = wincom.MustGUID("{00000003-0000-0010-8000-00AA00389B71}")
	pkeyFriendlyName         = propertyKey{wincom.MustGUID("{A45C254E-DF1C-4EFD-8020-67D146A850E0}"), 14}
	pkeyDeviceFormat         = propertyKey{wincom.MustGUID("{F19F064D-082C-4E27-BC73-6882A1BB8E4C}"), 0}
	kernel32                 = win32.NewDLL("kernel32.dll")
	procCreateEvent          = kernel32.Proc("CreateEventW")
	procSetEvent             = kernel32.Proc("SetEvent")
	ole32                    = win32.NewDLL("ole32.dll")
	procCoTaskMemFree        = ole32.Proc("CoTaskMemFree")
	procPropVariantClear     = ole32.Proc("PropVariantClear")
)

// Vtable slots, counted from IUnknown's three.
const (
	slotEnumEndpoints      = 3 // IMMDeviceEnumerator
	slotDefaultEndpoint    = 4
	slotGetDevice          = 5
	slotRegisterCallback   = 6
	slotUnregisterCallback = 7
	slotCollectionCount    = 3 // IMMDeviceCollection
	slotCollectionItem     = 4
	slotActivate           = 3 // IMMDevice
	slotOpenPropertyStore  = 4
	slotGetID              = 5
	slotGetState           = 6
	slotGetValue           = 5 // IPropertyStore
	slotInitialize         = 3 // IAudioClient
	slotGetBufferSize      = 4
	slotGetStreamLatency   = 5
	slotGetCurrentPadding  = 6
	slotGetDevicePeriod    = 9
	slotStart              = 10
	slotStop               = 11
	slotReset              = 12
	slotSetEventHandle     = 13
	slotGetService         = 14
	slotGetBuffer          = 3 // IAudioRenderClient
	slotReleaseBuffer      = 4
	slotSetDisplayName     = 5 // IAudioSessionControl
)

const (
	flowRender        = 0
	roleConsole       = 0
	deviceStateActive = 1
	clsctxAll         = 0x17
	stgmRead          = 0

	streamEventCallback  = 0x00040000
	streamAutoConvertPCM = 0x80000000
	streamSRCDefault     = 0x08000000

	hrNotFound           win32.HRESULT = -0x7FF8FB70 // 0x80070490 ERROR_NOT_FOUND
	hrInvalidArg         win32.HRESULT = -0x7FF8FFA9 // 0x80070057 E_INVALIDARG
	hrServiceNotRunning  win32.HRESULT = -0x7776FFF0 // 0x88890010 AUDCLNT_E_SERVICE_NOT_RUNNING
	hrUnsupportedFormat  win32.HRESULT = -0x7776FFF8 // 0x88890008 AUDCLNT_E_UNSUPPORTED_FORMAT
	hundredNanos                       = 100 * time.Nanosecond
	comTimeout                         = 5 * time.Second
	eventWait                          = 2000 // milliseconds
	vtLPWSTR                           = 31
	vtBlob                             = 65
	waveFormatExtensible               = 0xFFFE
)

type propertyKey struct {
	fmtid wincom.GUID
	pid   uint32
}

// propVariant is PROPVARIANT: the type, and the union at offset 8.
type propVariant struct {
	vt   uint16
	_    [3]uint16
	a, b uintptr // for a blob the size (32 bits) and the pointer
}

// waveFormat makes a WAVEFORMATEXTENSIBLE for 32-bit float samples.
func waveFormat(c config) []byte {
	b := binary.LittleEndian.AppendUint16(nil, waveFormatExtensible)
	b = binary.LittleEndian.AppendUint16(b, uint16(c.chans))
	b = binary.LittleEndian.AppendUint32(b, uint32(c.rate))
	b = binary.LittleEndian.AppendUint32(b, uint32(c.rate*c.chans*4))
	b = binary.LittleEndian.AppendUint16(b, uint16(c.chans*4))
	b = binary.LittleEndian.AppendUint16(b, 32)
	b = binary.LittleEndian.AppendUint16(b, 22) // bytes that follow
	b = binary.LittleEndian.AppendUint16(b, 32) // valid bits
	b = binary.LittleEndian.AppendUint32(b, uint32(c.layout))
	g := subtypeFloat
	return append(b, unsafe.Slice((*byte)(unsafe.Pointer(&g)), unsafe.Sizeof(g))...)
}

// mediaErr describes a failed call.
func mediaErr(what string, err error) error {
	return fmt.Errorf("sound: %s: %w", what, err)
}

func hrErr(what string, hr win32.HRESULT) error {
	if hr < 0 {
		return mediaErr(what, hr)
	}
	return nil
}

// takeString copies a string that the caller owns and frees it.
func takeString(p uintptr) string {
	if p == 0 {
		return ""
	}
	s := utf16At(p)
	procCoTaskMemFree.Call(p)
	return s
}

func utf16At(p uintptr) string {
	if p == 0 {
		return ""
	}
	var u []uint16
	for i := uintptr(0); len(u) < 32768; i += 2 {
		c := *win32.FromLParam[uint16](p + i)
		if c == 0 {
			break
		}
		u = append(u, c)
	}
	return syscall.UTF16ToString(u)
}

// newEnumerator makes the object that knows the devices; release it.
func newEnumerator() (uintptr, error) {
	e, err := wincom.CoCreateInstance(&clsidMMDeviceEnumerator, &iidIMMDeviceEnumerator)
	if err != nil {
		return 0, fmt.Errorf("%w: no audio service: %w", ErrNoDevice, err)
	}
	return e, nil
}

// defaultDevice returns the default output device, released by the
// caller, or 0 when there is none.
func defaultDevice(enum uintptr) (uintptr, error) {
	var dev uintptr
	hr := wincom.Call(enum, slotDefaultEndpoint, flowRender, roleConsole, uintptr(unsafe.Pointer(&dev)))
	if hr == hrNotFound {
		return 0, nil
	}
	return dev, hrErr("looking for the default device", hr)
}

func deviceID(dev uintptr) string {
	var p uintptr
	if wincom.Call(dev, slotGetID, uintptr(unsafe.Pointer(&p))) < 0 {
		return ""
	}
	return takeString(p)
}

const systemMinLatency = 0

// openBackend opens a stream on a thread of its own.
func openBackend(ctx context.Context, c config, ev *events) (backend, error) {
	th, err := wincom.StartThread(false)
	if err != nil {
		return nil, mediaErr("starting", err)
	}
	b := &wasapiStream{cfg: c, ev: ev, th: th}
	if err := th.Run(ctx, b.open); err != nil {
		if ctx.Err() != nil {
			// open may still run; release what it made after it.
			go b.close()
			return nil, mediaErr("opening the output", ctx.Err())
		}
		b.close()
		return nil, err
	}
	b.waiting.Add(1)
	go b.wait()
	return b, nil
}

// wasapiStream is an open IAudioClient. Its COM objects are used only by
// functions that th runs.
type wasapiStream struct {
	cfg config
	ev  *events
	th  *wincom.Thread

	enum     uintptr // IMMDeviceEnumerator
	notify   uintptr // IMMNotificationClient, registered
	client   uintptr // IAudioClient
	render   uintptr // IAudioRenderClient
	event    uintptr // signalled when the engine took samples
	size     int     // frames in the buffer
	delay    int     // frames of the engine and device behind the buffer
	period   time.Duration
	started  bool
	hasAudio bool // since the last underrun

	waiting sync.WaitGroup
	closing atomic.Bool
}

// do runs f on the stream's thread, unless close has released the
// objects.
func (b *wasapiStream) do(f func() error) error {
	ctx, cancel := context.WithTimeout(context.Background(), comTimeout)
	defer cancel()
	return b.th.Run(ctx, func() error {
		if b.client == 0 {
			return ErrClosed
		}
		return f()
	})
}

func (b *wasapiStream) open() error {
	c := b.cfg
	var err error
	if b.enum, err = newEnumerator(); err != nil {
		return err
	}
	if c.device == "" {
		// Before the device is chosen, so that no change is missed.
		// Without it the sound stays on the old device, no more.
		b.notify, _ = watchEndpoints(b.enum, func(k endpointChange) {
			if k == changedDefault {
				b.ev.lost(errDefaultChanged)
			}
		})
	}
	var dev uintptr
	if c.device == "" {
		if dev, err = defaultDevice(b.enum); err != nil {
			return err
		}
		if dev == 0 {
			return ErrNoDevice
		}
	} else {
		id, err := syscall.UTF16PtrFromString(c.device)
		if err != nil {
			return mediaErr("device ID", err)
		}
		hr := wincom.Call(b.enum, slotGetDevice, uintptr(unsafe.Pointer(id)), uintptr(unsafe.Pointer(&dev)))
		if hr == hrNotFound || hr == hrInvalidArg {
			return fmt.Errorf("%w: device %q", ErrNoDevice, c.device)
		}
		if hr < 0 {
			return hrErr("looking for the device", hr)
		}
		var state uint32
		if wincom.Call(dev, slotGetState, uintptr(unsafe.Pointer(&state))) >= 0 && state != deviceStateActive {
			wincom.Release(dev)
			return fmt.Errorf("%w: device %q is not active", ErrNoDevice, c.device)
		}
	}
	defer wincom.Release(dev)

	hr := wincom.Call(dev, slotActivate, uintptr(unsafe.Pointer(&iidIAudioClient)), clsctxAll, 0, uintptr(unsafe.Pointer(&b.client)))
	if hr < 0 {
		return hrErr("activating the device", hr)
	}
	wf := waveFormat(c)
	length := int64(duration(c.latency, c.rate) / hundredNanos)
	args := []uintptr{0 /* shared */, streamEventCallback | streamAutoConvertPCM | streamSRCDefault}
	args = appendInt64(args, length)
	args = appendInt64(args, 0) // the period is the engine's
	hr = callFormat(b.client, slotInitialize, args, &wf[0])
	switch {
	case hr == hrServiceNotRunning:
		return fmt.Errorf("%w: the Windows audio service does not run: %w", ErrNoDevice, hr)
	case hr == hrUnsupportedFormat || hr == hrInvalidArg:
		return fmt.Errorf("sound: %d Hz with %d channels: %w: %w", c.rate, c.chans, errors.ErrUnsupported, hr)
	case hr < 0:
		return hrErr("opening the stream", hr)
	}
	var n uint32
	if hr := wincom.Call(b.client, slotGetBufferSize, uintptr(unsafe.Pointer(&n))); hr < 0 {
		return hrErr("reading the buffer size", hr)
	}
	b.size = int(n)
	var lat, period int64
	if wincom.Call(b.client, slotGetStreamLatency, uintptr(unsafe.Pointer(&lat))) >= 0 {
		b.delay = frames(time.Duration(min(max(lat, 0), 1e7))*hundredNanos, c.rate)
	}
	b.period = 10 * time.Millisecond
	if wincom.Call(b.client, slotGetDevicePeriod, uintptr(unsafe.Pointer(&period)), 0) >= 0 && period > 0 {
		b.period = min(time.Duration(period)*hundredNanos, 100*time.Millisecond)
	}
	e, _, err := procCreateEvent.Call(0, 0, 0, 0)
	if e == 0 {
		return mediaErr("making an event", err)
	}
	b.event = e
	if hr := wincom.Call(b.client, slotSetEventHandle, b.event); hr < 0 {
		return hrErr("setting the event", hr)
	}
	if hr := wincom.Call(b.client, slotGetService, uintptr(unsafe.Pointer(&iidIAudioRenderClient)), uintptr(unsafe.Pointer(&b.render))); hr < 0 {
		return hrErr("opening the buffer", hr)
	}
	if c.name != "" {
		b.setName(c.name)
	}
	return nil
}

// errDefaultChanged makes the Stream open the new default device.
var errDefaultChanged = errors.New("the default device changed")

// setName sets the name in the volume mixer. A failure leaves the name
// that Windows takes from the program.
func (b *wasapiStream) setName(name string) {
	var ctl uintptr
	if wincom.Call(b.client, slotGetService, uintptr(unsafe.Pointer(&iidIAudioSessionControl)), uintptr(unsafe.Pointer(&ctl))) < 0 {
		return
	}
	defer wincom.Release(ctl)
	if p, err := syscall.UTF16PtrFromString(name); err == nil {
		wincom.Call(ctl, slotSetDisplayName, uintptr(unsafe.Pointer(p)), 0)
	}
}

// callFormat calls a method whose arguments after args are a format and
// an unused GUID.
func callFormat(obj uintptr, slot int, args []uintptr, wf *byte) win32.HRESULT {
	var pin runtime.Pinner
	pin.Pin(wf)
	defer pin.Unpin()
	return wincom.Call(obj, slot, append(args, uintptr(unsafe.Pointer(wf)), 0)...)
}

// appendInt64 adds a 64-bit argument: two words on 32-bit Windows.
func appendInt64(args []uintptr, v int64) []uintptr {
	if unsafe.Sizeof(uintptr(0)) == 4 {
		return append(args, uintptr(uint32(v)), uintptr(uint32(v>>32)))
	}
	return append(args, uintptr(v))
}

// wait passes the engine's events on until close.
func (b *wasapiStream) wait() {
	defer b.waiting.Done()
	for {
		syscall.WaitForSingleObject(syscall.Handle(b.event), eventWait)
		if b.closing.Load() {
			return
		}
		b.do(func() error {
			if b.started {
				if pad, err := b.padding(); err != nil {
					b.ev.lost(err)
				} else if pad == 0 && b.hasAudio {
					b.hasAudio = false
					b.ev.underrun()
				}
			}
			return nil
		})
		b.ev.wake()
	}
}

// padding returns the frames in the buffer. It runs on th.
func (b *wasapiStream) padding() (int, error) {
	var n uint32
	if hr := wincom.Call(b.client, slotGetCurrentPadding, uintptr(unsafe.Pointer(&n))); hr < 0 {
		return 0, hrErr("reading the buffer", hr)
	}
	return min(int(n), b.size), nil
}

func (b *wasapiStream) room() (n int, err error) {
	err = b.do(func() error {
		pad, err := b.padding()
		n = b.size - pad
		return err
	})
	return n, err
}

func (b *wasapiStream) write(p []float32) error {
	return b.do(func() error {
		n := len(p) / b.cfg.chans
		var data uintptr
		if hr := wincom.Call(b.render, slotGetBuffer, uintptr(n), uintptr(unsafe.Pointer(&data))); hr < 0 {
			return hrErr("writing", hr)
		}
		if data == 0 {
			return mediaErr("writing", errors.New("no buffer"))
		}
		copy(unsafe.Slice(win32.FromLParam[float32](data), len(p)), p)
		if hr := wincom.Call(b.render, slotReleaseBuffer, uintptr(n), 0); hr < 0 {
			return hrErr("writing", hr)
		}
		b.hasAudio = true
		return nil
	})
}

func (b *wasapiStream) queued() (n int) {
	b.do(func() error {
		pad, err := b.padding()
		if err == nil {
			n = pad + b.delay
		}
		return nil
	})
	return n
}

func (b *wasapiStream) run(on bool) error {
	return b.do(func() error {
		if on == b.started {
			return nil
		}
		slot := slotStop
		if on {
			slot = slotStart
		}
		if hr := wincom.Call(b.client, slot); hr < 0 {
			return hrErr("starting or stopping", hr)
		}
		b.started = on
		return nil
	})
}

func (b *wasapiStream) flush() error {
	return b.do(func() error {
		b.hasAudio = false
		return hrErr("dropping the queue", wincom.Call(b.client, slotReset))
	})
}

func (b *wasapiStream) drain(stop <-chan struct{}) error {
	for {
		var pad int
		err := b.do(func() (err error) {
			pad, err = b.padding()
			return err
		})
		if err != nil {
			return err
		}
		wait := duration(pad, b.cfg.rate)/2 + b.period/2
		if pad == 0 {
			// The engine has the last samples, for a period to mix
			// and the delay to be heard.
			wait = duration(b.delay, b.cfg.rate) + 2*b.period
		}
		select {
		case <-stop:
			return errStopped
		case <-time.After(wait):
		}
		if pad == 0 {
			return nil
		}
	}
}

func (b *wasapiStream) close() {
	b.closing.Store(true)
	if b.event != 0 {
		procSetEvent.Call(b.event)
	}
	// Not waited for: closing a device that is gone can take a while.
	go func() {
		b.waiting.Wait()
		b.th.Run(context.Background(), func() error {
			if b.notify != 0 {
				wincom.Call(b.enum, slotUnregisterCallback, b.notify)
			}
			if b.client != 0 && b.started {
				wincom.Call(b.client, slotStop)
			}
			wincom.Release(b.render)
			wincom.Release(b.client)
			wincom.Release(b.notify)
			wincom.Release(b.enum)
			// A drain may still ask, see do.
			b.render, b.client, b.notify, b.enum = 0, 0, 0, 0
			if b.event != 0 {
				syscall.CloseHandle(syscall.Handle(b.event))
			}
			return nil
		})
		b.th.Close()
	}()
}

// endpointChange is what a notification says.
type endpointChange int

const (
	changedList    endpointChange = iota // a device came, went or changed
	changedDefault                       // another default device
)

// notificationClient is IMMNotificationClient. Its methods run on threads
// of Windows and must not wait or call the enumerator.
var notificationClient = &wincom.Interface{IID: iidIMMNotificationClient, Methods: []any{
	func(this, id, state uintptr) uintptr { return endpointChanged(this, changedList) },
	func(this, id uintptr) uintptr { return endpointChanged(this, changedList) },
	func(this, id uintptr) uintptr { return endpointChanged(this, changedList) },
	func(this, flow, role, id uintptr) uintptr {
		if uint32(flow) == flowRender && uint32(role) == roleConsole {
			return endpointChanged(this, changedDefault)
		}
		return 0
	},
	onPropertyValueChanged,
}}

func endpointChanged(this uintptr, k endpointChange) uintptr {
	if f, ok := wincom.ObjectState(this).(func(endpointChange)); ok {
		f(k)
	}
	return 0
}

// watchEndpoints registers f, which must not block. Unregister and
// release the result.
func watchEndpoints(enum uintptr, f func(endpointChange)) (uintptr, error) {
	obj, err := wincom.NewObject(notificationClient, f)
	if err != nil {
		return 0, err
	}
	if hr := wincom.Call(enum, slotRegisterCallback, obj); hr < 0 {
		wincom.Release(obj)
		return 0, hrErr("watching devices", hr)
	}
	return obj, nil
}

// readDevices lists the active output devices. It runs on a COM thread.
func readDevices(enum uintptr) ([]Device, error) {
	def := ""
	dev, err := defaultDevice(enum)
	if err != nil {
		return nil, err
	}
	if dev != 0 {
		def = deviceID(dev)
		wincom.Release(dev)
	}
	var coll uintptr
	if hr := wincom.Call(enum, slotEnumEndpoints, flowRender, deviceStateActive, uintptr(unsafe.Pointer(&coll))); hr < 0 {
		return nil, hrErr("listing devices", hr)
	}
	defer wincom.Release(coll)
	var n uint32
	if hr := wincom.Call(coll, slotCollectionCount, uintptr(unsafe.Pointer(&n))); hr < 0 {
		return nil, hrErr("listing devices", hr)
	}
	out := []Device{}
	for i := range n {
		var dev uintptr
		if wincom.Call(coll, slotCollectionItem, uintptr(i), uintptr(unsafe.Pointer(&dev))) < 0 {
			continue // unplugged just now
		}
		d := Device{ID: deviceID(dev)}
		d.Default = d.ID == def
		d.readProperties(dev)
		wincom.Release(dev)
		if d.ID != "" {
			out = append(out, d)
		}
	}
	return out, nil
}

// readProperties reads the name and format of a device.
func (d *Device) readProperties(dev uintptr) {
	d.Name = d.ID
	var store uintptr
	if wincom.Call(dev, slotOpenPropertyStore, stgmRead, uintptr(unsafe.Pointer(&store))) < 0 {
		return
	}
	defer wincom.Release(store)
	var v propVariant
	key := pkeyFriendlyName
	if wincom.Call(store, slotGetValue, uintptr(unsafe.Pointer(&key)), uintptr(unsafe.Pointer(&v))) >= 0 {
		if v.vt == vtLPWSTR {
			if s := utf16At(v.a); s != "" {
				d.Name = s
			}
		}
		procPropVariantClear.Call(uintptr(unsafe.Pointer(&v)))
	}
	var f propVariant
	key = pkeyDeviceFormat
	if wincom.Call(store, slotGetValue, uintptr(unsafe.Pointer(&key)), uintptr(unsafe.Pointer(&f))) >= 0 {
		if f.vt == vtBlob && uint32(f.a) >= 16 && f.b != 0 {
			b := unsafe.Slice(win32.FromLParam[byte](f.b), 16)
			d.Channels = int(binary.LittleEndian.Uint16(b[2:]))
			d.SampleRate = int(min(binary.LittleEndian.Uint32(b[4:]), math.MaxInt32))
		}
		procPropVariantClear.Call(uintptr(unsafe.Pointer(&f)))
	}
}

func listDevices(ctx context.Context) ([]Device, error) {
	th, err := wincom.StartThread(false)
	if err != nil {
		return nil, mediaErr("listing devices", err)
	}
	defer func() { go th.Close() }()
	res := make(chan []Device, 1)
	err = th.Run(ctx, func() error {
		enum, err := newEnumerator()
		if err != nil {
			return err
		}
		defer wincom.Release(enum)
		d, err := readDevices(enum)
		res <- d
		return err
	})
	if err != nil {
		if ctx.Err() != nil {
			err = mediaErr("listing devices", ctx.Err())
		}
		return nil, err
	}
	return <-res, nil
}

func watchDevices(ctx context.Context, onChange func([]Device)) error {
	th, err := wincom.StartThread(false)
	if err != nil {
		return mediaErr("watching devices", err)
	}
	changed := make(chan struct{}, 1)
	// The objects are released by functions on th, which run after one
	// that ctx did not wait for.
	var enum, notify uintptr
	defer func() {
		go func() {
			th.Run(context.Background(), func() error {
				if notify != 0 {
					wincom.Call(enum, slotUnregisterCallback, notify)
					wincom.Release(notify)
				}
				wincom.Release(enum)
				return nil
			})
			th.Close()
		}()
	}()
	err = th.Run(ctx, func() (err error) {
		if enum, err = newEnumerator(); err != nil {
			return err
		}
		notify, err = watchEndpoints(enum, func(endpointChange) {
			select {
			case changed <- struct{}{}:
			default:
			}
		})
		return err
	})
	for err == nil {
		res := make(chan []Device, 1)
		if err = th.Run(ctx, func() error {
			d, err := readDevices(enum)
			res <- d
			return err
		}); err != nil {
			break
		}
		onChange(<-res)
		select {
		case <-changed:
			// A new device comes with a burst of notifications.
			select {
			case <-time.After(50 * time.Millisecond):
			case <-ctx.Done():
			}
			select {
			case <-changed:
			default:
			}
		case <-ctx.Done():
			err = ctx.Err()
		}
	}
	if ctx.Err() != nil {
		return mediaErr("watching devices", ctx.Err())
	}
	return err
}
