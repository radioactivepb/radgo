//go:build darwin

package sound

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radlib/sys/objc"
)

// The macOS backend: an AudioQueue, which converts sample rate and
// channels and follows the default device by itself. The queue takes the
// samples in buffers and gives each back through a callback when it has
// played it.

const (
	aqDefaultDevice = 1 // kAudioObjectSystemObject

	propDevices       = 'd'<<24 | 'e'<<16 | 'v'<<8 | '#'
	propDefaultOutput = 'd'<<24 | 'O'<<16 | 'u'<<8 | 't'
	propName          = 'l'<<24 | 'n'<<16 | 'a'<<8 | 'm'
	propUID           = 'u'<<24 | 'i'<<16 | 'd'<<8 | ' '
	propRate          = 'n'<<24 | 's'<<16 | 'r'<<8 | 't'
	propStreams       = 's'<<24 | 'l'<<16 | 'a'<<8 | 'y' // the channels of each stream
	propHidden        = 'h'<<24 | 'i'<<16 | 'd'<<8 | 'n'
	propAlive         = 'l'<<24 | 'i'<<16 | 'v'<<8 | 'n'
	propLatency       = 'l'<<24 | 't'<<16 | 'n'<<8 | 'c'
	propSafety        = 's'<<24 | 'a'<<16 | 'f'<<8 | 't'
	propBufferSize    = 'f'<<24 | 's'<<16 | 'i'<<8 | 'z'
	scopeGlobal       = 'g'<<24 | 'l'<<16 | 'o'<<8 | 'b'
	scopeOutput       = 'o'<<24 | 'u'<<16 | 't'<<8 | 'p'

	queueDevice = 'a'<<24 | 'q'<<16 | 'c'<<8 | 'd' // kAudioQueueProperty_CurrentDevice
	queueLayout = 'a'<<24 | 'q'<<16 | 'c'<<8 | 'l' // kAudioQueueProperty_ChannelLayout

	formatLinearPCM = 'l'<<24 | 'p'<<16 | 'c'<<8 | 'm'
	flagsFloat      = 1 | 8   // float, packed; native byte order
	layoutBitmap    = 1 << 16 // kAudioChannelLayoutTag_UseChannelBitmap
	encodingUTF8    = 0x08000100

	errFormat = 'f'<<24 | 'm'<<16 | 't'<<8 | '?' // kAudioFormatUnsupportedDataFormatError
	errParam  = -50

	maxDevices = 4096
)

// frameworks are the C functions used here.
var frameworks struct {
	once sync.Once
	err  error

	queueNew, queueAlloc, queueEnqueue, queueStart, queuePause uintptr
	queueStop, queueDispose, queueSetProperty                  uintptr
	getData, getDataSize                                       uintptr
	stringCreate, release                                      uintptr
}

func loadFrameworks() error {
	fw := &frameworks
	fw.once.Do(func() {
		load := func(name string, syms map[string]*uintptr) {
			if fw.err != nil {
				return
			}
			lib, err := ffi.Open("/System/Library/Frameworks/"+name+".framework/"+name, ffi.RTLD_LAZY)
			for s, p := range syms {
				if err == nil {
					*p, err = lib.Sym(s)
				}
			}
			if err != nil {
				fw.err = fmt.Errorf("sound: loading %s: %w", name, err)
			}
		}
		load("AudioToolbox", map[string]*uintptr{
			"AudioQueueNewOutput": &fw.queueNew, "AudioQueueAllocateBuffer": &fw.queueAlloc,
			"AudioQueueEnqueueBuffer": &fw.queueEnqueue, "AudioQueueStart": &fw.queueStart,
			"AudioQueuePause": &fw.queuePause, "AudioQueueStop": &fw.queueStop,
			"AudioQueueDispose": &fw.queueDispose, "AudioQueueSetProperty": &fw.queueSetProperty,
		})
		load("CoreAudio", map[string]*uintptr{
			"AudioObjectGetPropertyData": &fw.getData, "AudioObjectGetPropertyDataSize": &fw.getDataSize,
		})
		load("CoreFoundation", map[string]*uintptr{
			"CFStringCreateWithCString": &fw.stringCreate, "CFRelease": &fw.release,
		})
	})
	return fw.err
}

// osStatus is an error of these frameworks. Most are four letters.
type osStatus int32

func (s osStatus) Error() string {
	b := []byte{byte(s >> 24), byte(s >> 16), byte(s >> 8), byte(s)}
	for _, c := range b {
		if c < ' ' || c > '~' {
			return fmt.Sprintf("OSStatus %d", int32(s))
		}
	}
	return fmt.Sprintf("OSStatus '%s'", b)
}

// call calls fn and turns its OSStatus into an error.
func call(what string, fn uintptr, f *ffi.Frame) error {
	if err := f.Call(fn); err != nil {
		return fmt.Errorf("sound: %s: %w", what, err)
	}
	if s := f.Int32Result(); s != 0 {
		return fmt.Errorf("sound: %s: %w", what, osStatus(s))
	}
	return nil
}

func frame() *ffi.Frame { return new(ffi.Frame) }

// property is an AudioObjectPropertyAddress.
type property struct{ selector, scope, element uint32 }

// getProperty reads a property of fixed size into v.
func getProperty[T any](object uint32, selector, scope uint32, v *T) error {
	addr := property{selector, scope, 0}
	want := uint32(unsafe.Sizeof(*v))
	size := want
	err := call("reading a device", frameworks.getData, frame().Uint32(object).Ptr(unsafe.Pointer(&addr)).
		Uint32(0).Int(0).Ptr(unsafe.Pointer(&size)).Ptr(unsafe.Pointer(v)))
	if err == nil && size != want {
		err = errors.New("sound: reading a device: wrong size")
	}
	return err
}

// getArray reads a property of any size, as 32-bit words.
func getArray(object uint32, selector, scope uint32, most int) ([]uint32, error) {
	addr := property{selector, scope, 0}
	var size uint32
	err := call("reading a device", frameworks.getDataSize, frame().Uint32(object).Ptr(unsafe.Pointer(&addr)).
		Uint32(0).Int(0).Ptr(unsafe.Pointer(&size)))
	if err != nil || size < 4 {
		return nil, err
	}
	size = min(size, uint32(4*most))
	// Aligned for the pointers in some of them.
	buf := make([]uint64, (size+7)/8)
	err = call("reading a device", frameworks.getData, frame().Uint32(object).Ptr(unsafe.Pointer(&addr)).
		Uint32(0).Int(0).Ptr(unsafe.Pointer(&size)).Ptr(unsafe.Pointer(&buf[0])))
	if err != nil {
		return nil, err
	}
	return unsafe.Slice((*uint32)(unsafe.Pointer(&buf[0])), min(int(size)/4, 2*len(buf))), nil
}

// getString reads a CFString property.
func getString(object uint32, selector uint32) string {
	var s uintptr
	if getProperty(object, selector, scopeGlobal, &s) != nil || s == 0 {
		return ""
	}
	defer frame().Int(s).Call(frameworks.release)
	return objc.ID(s).GoString() // a CFString is an NSString
}

// defaultOutput returns the default output device, 0 if there is none.
func defaultOutput() uint32 {
	var id uint32
	if getProperty(aqDefaultDevice, propDefaultOutput, scopeGlobal, &id) != nil {
		return 0
	}
	return id
}

// outputChannels returns how many channels a device plays, 0 for one
// that only records. The property is an AudioBufferList: a count, and
// for each stream the channels, a size and a pointer.
func outputChannels(id uint32) int {
	w, err := getArray(id, propStreams, scopeOutput, 4*1024)
	if err != nil || len(w) < 1 {
		return 0
	}
	n := 0
	for i := range min(int(w[0]), 1024) {
		if at := 2 + 4*i; at < len(w) {
			n += int(min(w[at], 1024))
		}
	}
	return n
}

func readDevices() ([]Device, error) {
	if err := loadFrameworks(); err != nil {
		return nil, err
	}
	if err := objc.Load(); err != nil {
		return nil, fmt.Errorf("sound: listing devices: %w", err)
	}
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	ids, err := getArray(aqDefaultDevice, propDevices, scopeGlobal, maxDevices)
	if err != nil {
		return nil, err
	}
	def := defaultOutput()
	out := []Device{}
	for _, id := range ids {
		n := outputChannels(id)
		if n == 0 {
			continue
		}
		var hidden uint32
		if getProperty(id, propHidden, scopeGlobal, &hidden) == nil && hidden != 0 {
			continue
		}
		d := Device{ID: getString(id, propUID), Name: getString(id, propName), Default: id == def, Channels: n}
		if d.ID == "" {
			continue // unplugged just now
		}
		if d.Name == "" {
			d.Name = d.ID
		}
		var rate float64
		if getProperty(id, propRate, scopeGlobal, &rate) == nil && rate >= 1 && rate <= math.MaxInt32 {
			d.SampleRate = int(rate)
		}
		out = append(out, d)
	}
	return out, nil
}

// findDevice returns the object of a device, 0 if it is not there.
func findDevice(uid string) uint32 {
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	ids, _ := getArray(aqDefaultDevice, propDevices, scopeGlobal, maxDevices)
	for _, id := range ids {
		if getString(id, propUID) == uid && outputChannels(id) > 0 {
			return id
		}
	}
	return 0
}

func listDevices(ctx context.Context) ([]Device, error) {
	return within(ctx, "listing devices", readDevices, func([]Device) {})
}

// within runs f, which may hang with the audio service, at most until
// ctx ends. If f gives a value after that, drop gets it.
func within[T any](ctx context.Context, what string, f func() (T, error), drop func(T)) (T, error) {
	type result struct {
		v   T
		err error
	}
	done := make(chan result, 1)
	go func() {
		v, err := f()
		done <- result{v, err}
	}()
	select {
	case r := <-done:
		return r.v, r.err
	case <-ctx.Done():
		go func() {
			if r := <-done; r.err == nil {
				drop(r.v)
			}
		}()
		var zero T
		return zero, fmt.Errorf("sound: %s: %w", what, ctx.Err())
	}
}

// watchDevices looks once a second, which costs a few microseconds: the
// notifications of CoreAudio need a run loop, whose place is a setting
// of the whole process.
func watchDevices(ctx context.Context, onChange func([]Device)) error {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		d, err := listDevices(ctx)
		if err != nil {
			return err
		}
		onChange(d) // WatchDevices leaves out what is not new
		select {
		case <-tick.C:
		case <-ctx.Done():
			return fmt.Errorf("sound: watching devices: %w", ctx.Err())
		}
	}
}

// streamDescription is AudioStreamBasicDescription.
type streamDescription struct {
	rate                                 float64
	format, flags                        uint32
	bytesPerPacket, framesPerPacket      uint32
	bytesPerFrame, channels, bits, spare uint32
}

// queueBuffer is the start of AudioQueueBuffer, which the queue owns.
type queueBuffer struct {
	capacity uint32
	data     unsafe.Pointer
	size     uint32
}

// pieces is how many buffers the latency is cut into.
const pieces = 8

// piece is one buffer.
type piece struct {
	addr   uintptr
	frames int
	busy   bool // it is in order, or the queue still has it after a flush
	handed bool // the queue has it
	epoch  int  // the flush count when it was given
}

type queueStream struct {
	cfg    config
	ev     *events
	device uint32 // 0 for the default
	delay  time.Duration

	queue uintptr
	cb    *ffi.Callback
	// The callback only puts the buffer here. It never waits and takes
	// no lock: it runs while the queue waits for it, also inside calls
	// made with mu held.
	returned chan uintptr
	stop     chan struct{}
	stopped  chan struct{}

	mu     sync.Mutex
	all    []*piece // the last one holds silence
	fill   *piece   // being filled, or nil
	cap    int      // frames in a piece
	flying int      // frames the queue has
	order  []*piece // the pieces the queue has, oldest first
	epoch  int
	// started says that the queue was started since it was made or
	// stopped. Before that the pieces wait in order only: what a stop
	// does with the buffers of a queue that never ran is not written
	// down.
	started bool
	// starting says that start runs. The first start of a device can
	// block for half a second, and longer for a wireless one, and so can
	// other calls for the queue until it is done. So start makes that
	// call without mu, nothing else is asked of the queue meanwhile, and
	// start does afterwards what the rest of the state says.
	starting bool
	stale    bool // flushed while starting: the queue is to be stopped
	starts   sync.WaitGroup
	taken    bool // a piece came back since the start
	playing  bool
	since    time.Time     // the start of the piece now playing, or of the playing
	played   time.Duration // of that piece before a pause
	empty    chan struct{} // closed when flying gets 0
	hasAudio bool
	closed   bool
	late     int // checks in a row that found a piece overdue
}

// systemMinLatency: the device itself takes 10 ms or so at a time, and an
// AudioQueue wants more than one buffer beyond that.
const systemMinLatency = 40 * time.Millisecond

func openBackend(ctx context.Context, c config, ev *events) (backend, error) {
	return within(ctx, "opening the output", func() (backend, error) { return openQueue(c, ev) }, backend.close)
}

func openQueue(c config, ev *events) (backend, error) {
	if err := loadFrameworks(); err != nil {
		return nil, err
	}
	if err := objc.Load(); err != nil {
		return nil, fmt.Errorf("sound: opening the output: %w", err)
	}
	b := &queueStream{cfg: c, ev: ev, returned: make(chan uintptr, 4*pieces),
		stop: make(chan struct{}), stopped: make(chan struct{}), empty: make(chan struct{})}
	dev := uint32(0)
	if c.device != "" {
		if dev = findDevice(c.device); dev == 0 {
			return nil, fmt.Errorf("%w: device %q", ErrNoDevice, c.device)
		}
		b.device = dev
	} else if dev = defaultOutput(); dev == 0 {
		return nil, ErrNoDevice
	}
	b.delay = deviceDelay(dev)
	cb, err := ffi.NewCallback(func(a *ffi.CallbackArgs) {
		select {
		case b.returned <- a.Int(2):
		default: // more than there are: not ours
		}
	})
	if err != nil {
		return nil, fmt.Errorf("sound: opening the output: %w", err)
	}
	b.cb = cb
	if err := b.open(); err != nil {
		close(b.stopped)
		b.close()
		return nil, err
	}
	go b.loop()
	return b, nil
}

// deviceDelay is the time from the queue's last sample to the ear, as far
// as the device tells.
func deviceDelay(dev uint32) time.Duration {
	rate := 48000.0
	getProperty(dev, propRate, scopeGlobal, &rate)
	var sum float64
	for _, p := range []struct {
		selector, scope uint32
		times           float64
	}{{propLatency, scopeOutput, 1}, {propSafety, scopeOutput, 1}, {propBufferSize, scopeGlobal, 2}} {
		var n uint32
		if getProperty(dev, p.selector, p.scope, &n) == nil {
			sum += float64(n) * p.times
		}
	}
	if !(rate >= 1) {
		rate = 48000
	}
	return time.Duration(min(sum/rate, 1) * float64(time.Second))
}

func (b *queueStream) open() error {
	c := b.cfg
	size := uint32(4 * c.chans)
	desc := streamDescription{rate: float64(c.rate), format: formatLinearPCM, flags: flagsFloat,
		bytesPerPacket: size, framesPerPacket: 1, bytesPerFrame: size, channels: uint32(c.chans), bits: 32}
	// No run loop: the callback comes on a thread of the queue.
	err := call("opening the output", frameworks.queueNew, frame().Ptr(unsafe.Pointer(&desc)).Int(b.cb.Addr()).
		Int(0).Int(0).Int(0).Uint32(0).Ptr(unsafe.Pointer(&b.queue)))
	if s := osStatus(0); errors.As(err, &s) && (s == errFormat || s == errParam) {
		return fmt.Errorf("sound: %d Hz with %d channels: %w: %w", c.rate, c.chans, errors.ErrUnsupported, s)
	}
	if err != nil {
		return err
	}
	if c.chans > 2 && c.layout != 0 && c.layout < audio.TopBackRight<<1 {
		// The bits are those of WAVE. Without a layout the channels go
		// to the device's in order.
		l := [8]uint32{layoutBitmap, uint32(c.layout)}
		call("setting the channel layout", frameworks.queueSetProperty, frame().Int(b.queue).Uint32(queueLayout).
			Ptr(unsafe.Pointer(&l)).Uint32(uint32(unsafe.Sizeof(l))))
	}
	if c.device != "" {
		name := ffi.CString(c.device)
		f := frame().Int(0).Ptr(unsafe.Pointer(&name[0])).Uint32(encodingUTF8)
		if err := f.Call(frameworks.stringCreate); err != nil || f.R0 == 0 {
			return errors.New("sound: device ID is not UTF-8")
		}
		s := f.R0
		defer frame().Int(s).Call(frameworks.release)
		err := call("choosing the device", frameworks.queueSetProperty, frame().Int(b.queue).Uint32(queueDevice).
			Ptr(unsafe.Pointer(&s)).Uint32(uint32(unsafe.Sizeof(s))))
		if err != nil {
			return err
		}
	}
	b.cap = (c.latency + pieces - 1) / pieces
	for i := range pieces + 1 {
		n := b.cap
		if i == pieces {
			n = max(1, c.rate/10)
		}
		p := &piece{}
		err := call("making a buffer", frameworks.queueAlloc, frame().Int(b.queue).Uint32(uint32(n)*size).Ptr(unsafe.Pointer(&p.addr)))
		if err != nil {
			return err
		}
		if i == pieces {
			clear(b.samples(p, n))
			p.buffer().size = uint32(n) * size
		}
		b.all = append(b.all, p)
	}
	return nil
}

func (p *piece) buffer() *queueBuffer { return *(**queueBuffer)(unsafe.Pointer(&p.addr)) }

// samples returns the memory of the first n frames of p.
func (b *queueStream) samples(p *piece, n int) []float32 {
	return unsafe.Slice((*float32)(p.buffer().data), n*b.cfg.chans)
}

// loop takes the pieces back.
func (b *queueStream) loop() {
	defer close(b.stopped)
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case addr := <-b.returned:
			b.back(addr)
		case <-tick.C:
			if err := b.check(); err != nil {
				b.ev.lost(err)
			}
		case <-b.stop:
			return
		}
	}
}

// overdue is how late a piece may come back before the queue counts as
// stuck, and firstOverdue the same for the first piece after a start:
// wireless devices take their time to wake up.
const (
	overdue      = 2 * time.Second
	firstOverdue = 10 * time.Second
)

// check looks whether the device still plays.
func (b *queueStream) check() error {
	if b.device != 0 {
		var alive uint32
		if getProperty(b.device, propAlive, scopeGlobal, &alive) != nil || alive == 0 {
			return errors.New("the device is gone")
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	late := firstOverdue
	if b.taken && !b.starting { // a slow start can take pieces before it is done
		late = overdue
	}
	if !b.playing || len(b.order) == 0 ||
		b.played+time.Since(b.since) <= duration(b.order[0].frames, b.cfg.rate)+b.delay+late {
		b.late = 0
	} else if b.late++; b.late == 2 { // once can be a process that was halted
		return errStuck
	}
	return nil
}

func (b *queueStream) back(addr uintptr) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, p := range b.all {
		if p.addr != addr || !p.busy {
			continue
		}
		p.busy, p.handed = false, false
		if p.epoch != b.epoch {
			break
		}
		for i, o := range b.order {
			if o == p {
				b.order = append(b.order[:i], b.order[i+1:]...)
				break
			}
		}
		b.flying -= p.frames
		b.taken = true
		b.since, b.played = time.Now(), 0
		if b.playing && len(b.order) <= 1 && b.fill != nil && b.fill.frames > 0 {
			// Little is left: what is there of the next piece goes in.
			if err := b.give(); err != nil {
				b.ev.lost(err)
			}
		}
		if b.flying == 0 {
			close(b.empty)
			b.empty = make(chan struct{})
			if b.playing && b.hasAudio {
				b.ev.underrun()
			}
			b.hasAudio = false
		}
		break
	}
	b.ev.wake()
}

// give hands the piece that is being filled to the queue. mu is held.
func (b *queueStream) give() error {
	p := b.fill
	b.fill = nil
	p.buffer().size = uint32(p.frames * b.cfg.chans * 4)
	return b.enqueue(p)
}

func (b *queueStream) enqueue(p *piece) error {
	if b.flying == 0 {
		b.since, b.played = time.Now(), 0
	}
	p.busy, p.epoch = true, b.epoch
	if b.started && !b.starting {
		if err := b.hand(p); err != nil {
			p.busy = false
			return err
		}
	}
	b.order = append(b.order, p)
	b.flying += p.frames
	return nil
}

func (b *queueStream) hand(p *piece) error {
	// Before the call: the piece may be back before it returns.
	p.handed = true
	err := call("writing", frameworks.queueEnqueue, frame().Int(b.queue).Int(p.addr).Uint32(0).Int(0))
	if err != nil {
		p.handed = false
	}
	return err
}

// handAll gives the queue the pieces that it does not have yet. mu is held.
func (b *queueStream) handAll() error {
	for _, p := range b.order {
		if !p.handed {
			if err := b.hand(p); err != nil {
				return err
			}
		}
	}
	return nil
}

// free returns a piece that the queue does not have. mu is held.
func (b *queueStream) free() *piece {
	for _, p := range b.all[:pieces] {
		if !p.busy && p != b.fill {
			return p
		}
	}
	return nil
}

func (b *queueStream) room() (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := 0
	for _, p := range b.all[:pieces] {
		if p == b.fill {
			n += b.cap - p.frames
		} else if !p.busy {
			n += b.cap
		}
	}
	return n, nil
}

func (b *queueStream) write(s []float32) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	for len(s) > 0 {
		if b.fill == nil {
			if b.fill = b.free(); b.fill == nil {
				return errors.New("sound: writing: no free buffer")
			}
			b.fill.frames = 0
		}
		p := b.fill
		k := min(len(s)/b.cfg.chans, b.cap-p.frames)
		copy(b.samples(p, b.cap)[p.frames*b.cfg.chans:], s[:k*b.cfg.chans])
		p.frames += k
		s = s[k*b.cfg.chans:]
		b.hasAudio = true
		if p.frames == b.cap || b.playing && len(b.order) <= 1 {
			if err := b.give(); err != nil {
				return err
			}
		}
	}
	return nil
}

func (b *queueStream) queued() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := b.flying
	if len(b.order) > 0 {
		t := b.played
		if b.playing && !b.starting {
			t += time.Since(b.since)
		}
		n -= min(frames(t, b.cfg.rate), b.order[0].frames)
	}
	if b.fill != nil {
		n += b.fill.frames
	}
	return n + frames(b.delay, b.cfg.rate)
}

func (b *queueStream) run(on bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now()
	if !on {
		if !b.playing {
			return nil // stopped by a drain or a flush
		}
		if b.flying == 0 {
			// Run dry. The queue's clock went on, and what comes next
			// must not count as late.
			return b.reset()
		}
		b.playing = false
		if b.starting {
			return nil
		}
		b.played += now.Sub(b.since)
		return call("pausing", frameworks.queuePause, frame().Int(b.queue))
	}
	if b.fill != nil && b.fill.frames > 0 {
		if err := b.give(); err != nil {
			return err
		}
	}
	b.playing, b.taken, b.since = true, false, now
	if !b.starting {
		b.starting = true
		b.starts.Add(1)
		go b.start()
	}
	return nil
}

// start starts the queue, and stops or pauses it again if that was asked
// for while it did. Until then a device that is quick to play can be heard.
func (b *queueStream) start() {
	defer b.starts.Done()
	b.mu.Lock()
	defer b.mu.Unlock()
	defer func() { b.starting = false }()
	for !b.closed {
		if b.stale {
			b.stale = false
			if err := b.halt(); err != nil {
				b.ev.lost(err)
				return
			}
		}
		if !b.playing {
			if b.started {
				err := call("pausing", frameworks.queuePause, frame().Int(b.queue))
				if err == nil {
					// What was written meanwhile goes in now: from here on
					// new pieces go straight to the queue, behind it.
					err = b.handAll()
				}
				if err != nil {
					b.ev.lost(err)
				}
			}
			return
		}
		err := b.handAll()
		if err == nil {
			b.started = true
			b.mu.Unlock()
			err = call("starting", frameworks.queueStart, frame().Int(b.queue).Int(0))
			b.mu.Lock()
		}
		if err == nil && b.playing && !b.stale && !b.closed {
			// Pieces that were taken before do not show that it plays.
			b.since, b.taken = time.Now(), false
			err = b.handAll() // what was written meanwhile
			if err == nil {
				return
			}
		}
		if err != nil {
			b.ev.lost(err)
			return
		}
	}
}

// halt stops the queue at once; it gives all pieces back. mu is held.
func (b *queueStream) halt() error {
	return call("dropping the queue", frameworks.queueStop, frame().Int(b.queue).Uint32(1))
}

func (b *queueStream) flush() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.reset()
}

// reset stops the queue at once and drops what it has. mu is held.
func (b *queueStream) reset() error {
	b.epoch++
	for _, p := range b.order {
		if !p.handed {
			p.busy = false // only we had it
		}
	}
	started := b.started
	b.started = false
	b.flying, b.order, b.fill, b.played, b.hasAudio, b.playing = 0, nil, nil, 0, false, false
	if !started {
		return nil
	}
	if b.starting {
		b.stale = true
		return nil
	}
	return b.halt()
}

func (b *queueStream) drain(stop <-chan struct{}) error {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil
	}
	epoch := b.epoch
	var err error
	if b.fill != nil && b.fill.frames > 0 {
		err = b.give()
	}
	// Silence behind it, so that the last samples are not the last thing
	// the device gets.
	if last := b.all[pieces]; err == nil && !last.busy {
		err = b.enqueue(last)
	}
	empty, done := b.empty, b.flying == 0
	b.mu.Unlock()
	if err != nil {
		return err
	}
	if !done {
		select {
		case <-empty:
		case <-stop:
			return errStopped
		}
	}
	select {
	case <-time.After(b.delay + 10*time.Millisecond):
	case <-stop:
		return errStopped
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.epoch != epoch || b.closed {
		return nil
	}
	return b.reset() // drops the rest of the silence
}

func (b *queueStream) close() {
	b.mu.Lock()
	b.closed = true
	b.epoch++
	b.playing = false
	b.mu.Unlock()
	close(b.stop)
	// Not waited for: closing a device that is gone can take a while.
	go func() {
		<-b.stopped
		b.starts.Wait()
		if b.queue != 0 {
			frame().Int(b.queue).Uint32(1).Call(frameworks.queueStop)
			frame().Int(b.queue).Uint32(1).Call(frameworks.queueDispose)
		}
		b.cb.Free()
	}()
}
