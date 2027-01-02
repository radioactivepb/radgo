package decode

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"math"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"
	"weak"

	"git.radon.win/radon/radgo/internal/vidframe"
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radlib/sys/objc"
	"git.radon.win/radon/radgo/radlib/video"
	"git.radon.win/radon/radgo/radlib/video/decode/internal/stream"
	"git.radon.win/radon/radgo/radlib/video/internal/h264"
)

// The macOS decoder is a VTDecompressionSession. It gets a packet at a time
// with a description of the stream, made of the parameter sets, and calls
// back with a CVPixelBuffer for each, in decoding order, on threads of its
// own. The frames' planes are the memory of those buffers.

// maxInFlight is how many pictures are with the decoder at once: enough for
// it to work on several, few enough to bound their memory.
const maxInFlight = 6

// videoToolbox is a backend.
type videoToolbox struct {
	track     media.Track
	opts      Options
	codecType uint32
	core      *core
	cleanup   runtime.Cleanup

	// What the stream is, from CodecPrivate and then the packets.
	nal *stream.NAL // H.264 and H.265
	vp9 stream.VP9
	av1 stream.AV1
	// vpcC is what a VP9 track's CodecPrivate adds to the key frames'
	// headers.
	level, primaries, transfer, matrix int

	// What the session is for.
	pixel  uint32
	color  media.ColorInfo // of the stream, where buffers don't say
	chroma video.ChromaSite

	scans    *scanner
	pending  []meta // of the pictures that are with the decoder
	order    reorder
	err      error // the first since the last call returned
	hardware bool
	worked   bool // a picture has come out
	dead     bool // the session failed; the next key frame begins another
	revived  bool // that was done, and no picture has come out since
	lost     bool
}

// meta is what a frame gets from its packet.
type meta struct {
	time, duration time.Duration
	key            bool
	scan           h264.Scan
}

// core is what has to be given back when a decoder is closed, or is left to
// the garbage collector.
type core struct {
	id      uintptr
	box     *inbox
	session uintptr
	format  uintptr // CMVideoFormatDescription of the session
	hung    bool    // a session didn't come to an end and was left behind
}

// inbox is where the callback puts pictures, by the number of their packet.
type inbox struct {
	mu      sync.Mutex
	next    uint64 // the number of the oldest picture that is still out
	got     map[uint64]result
	arrived chan struct{}
}

type result struct {
	buffer uintptr // a retained CVPixelBuffer, or 0
	status int32
}

var (
	inboxes      sync.Map // uintptr -> *inbox
	inboxNumbers atomic.Uintptr
	// Counted for tests.
	liveSessions, livePictures atomic.Int64
)

// decoded is the VTDecompressionOutputCallback of every session. The buffer
// is only lent for the call, so it is retained here.
func decoded(a *ffi.CallbackArgs) {
	v, ok := inboxes.Load(a.Int(0))
	if !ok {
		return
	}
	status, buffer := int32(a.Int(2)), a.Int(4)
	if status != 0 {
		buffer = 0
	}
	v.(*inbox).put(uint64(a.Int(1)), result{buffer, status})
}

// put stores what came for picture n, once.
func (b *inbox) put(n uint64, r result) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.got[n]; ok || n < b.next {
		return
	}
	if r.buffer != 0 {
		ffi.Call(vt.retain, r.buffer)
	}
	b.got[n] = r
	select {
	case b.arrived <- struct{}{}:
	default:
	}
}

// take returns the next picture's result, if it has come.
func (b *inbox) take() (result, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	r, ok := b.got[b.next]
	if ok {
		delete(b.got, b.next)
		b.next++
	}
	return r, ok
}

func (b *inbox) has() (next uint64, ok bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	_, ok = b.got[b.next]
	return b.next, ok
}

// close ends the session and releases what nobody took.
func (c *core) close() {
	c.end()
	release(c.format)
	c.format = 0
	inboxes.Delete(c.id)
	c.box.mu.Lock()
	defer c.box.mu.Unlock()
	for _, r := range c.box.got {
		release(r.buffer)
	}
	c.box.got = map[uint64]result{}
}

// end waits for the session's pictures and destroys it.
func (c *core) end() {
	if c.session == 0 {
		return
	}
	if c.within(func(session uintptr) {
		ffi.Call(vt.sessionWait, session)
		ffi.Call(vt.sessionInvalidate, session)
		release(session)
		liveSessions.Add(-1)
	}) {
		c.session = 0
	}
}

// hangTimeout is far more than the pictures that are out at once take.
const hangTimeout = 10 * time.Second

// within calls f, which waits for the session, and gives up on the session if
// that takes too long: VideoToolbox has no limit of its own. What comes from
// the session later is thrown away.
func (c *core) within(f func(session uintptr)) bool {
	done, session := make(chan struct{}), c.session
	go func() {
		defer close(done)
		defer objc.PoolPop(objc.PoolPush())
		f(session)
	}()
	late := time.NewTimer(hangTimeout)
	defer late.Stop()
	select {
	case <-done:
		return true
	case <-late.C:
		c.session, c.hung = 0, true
		return false
	}
}

// openSystem opens the system's decoder.
func openSystem(t media.Track, o Options) (backend, error) {
	d := &videoToolbox{track: t, opts: o, scans: newScanner(t)}
	switch t.Codec {
	case media.CodecH264:
		d.codecType = codecH264Type
	case media.CodecH265:
		d.codecType = codecHEVCType
	case media.CodecVP9:
		d.codecType = codecVP9Type
	case media.CodecAV1:
		d.codecType = codecAV1Type
	default:
		return nil, ErrUnsupported
	}
	if err := loadToolbox(); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnsupported, err)
	}
	defer objc.PoolPop(objc.PoolPush())

	ready := true // the stream is known well enough for a session
	switch t.Codec {
	case media.CodecH264, media.CodecH265:
		n, err := stream.NewNAL(t.Codec == media.CodecH265, t.CodecPrivate)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrUnsupported, err)
		}
		d.nal = n
		d.order.depth = reorderDepth(t)
		ready = n.Sets() != nil // hev1 may have them in the packets only
	case media.CodecVP9:
		d.vp9 = d.vp9Setup()
	case media.CodecAV1:
		// macOS has no AV1 decoder of its own that runs on the
		// processor; package av1 is asked when there is no hardware.
		if ffi.Call(vt.hardwareSupported, codecAV1Type)&0xff == 0 {
			return nil, fmt.Errorf("%w: this Mac has no AV1 decoder", ErrUnsupported)
		}
		s, found, err := stream.AV1Config(t.CodecPrivate)
		if err == nil && found && (s.Profile != 0 || s.BitDepth > 10) {
			return nil, fmt.Errorf("%w: AV1 of profile %d with %d bits", ErrUnsupported, s.Profile, s.BitDepth)
		}
		d.av1, ready = s, err == nil && found
	}

	d.core = &core{id: inboxNumbers.Add(1), box: &inbox{got: map[uint64]result{}, arrived: make(chan struct{}, 1)}}
	inboxes.Store(d.core.id, d.core.box)
	if ready {
		if err := d.configure(); err != nil {
			d.core.close()
			return nil, fmt.Errorf("%w: %w", ErrUnsupported, err)
		}
	} else {
		d.hardware = !o.OnlySoftware && ffi.Call(vt.hardwareSupported, uintptr(d.codecType))&0xff != 0
		if o.OnlyHardware && !d.hardware {
			d.core.close()
			return nil, fmt.Errorf("%w: no hardware decoder", ErrUnsupported)
		}
	}
	d.cleanup = runtime.AddCleanup(d, (*core).close, d.core)
	return d, nil
}

// vp9Setup guesses what a VP9 track's key frames will say, so that Open can
// tell whether the machine decodes it. Matroska mostly has no CodecPrivate.
func (d *videoToolbox) vp9Setup() stream.VP9 {
	t := d.track
	h := stream.VP9{BitDepth: 8, Width: t.Width, Height: t.Height, SubX: 1, SubY: 1, FullRange: t.Color.FullRange}
	if h.Width <= 0 || h.Height <= 0 || h.Width > 1<<14 || h.Height > 1<<14 {
		h.Width, h.Height = 1280, 720
	}
	if t.Color.BitDepth > 8 {
		h.Profile, h.BitDepth = 2, min(t.Color.BitDepth, 12)
	}
	d.primaries, d.transfer, d.matrix = 2, 2, 2
	switch p := t.CodecPrivate; {
	case len(p) >= 12 && p[0] == 1 && p[1]|p[2]|p[3] == 0: // vpcC, of MP4
		h.Profile, d.level, h.BitDepth = int(p[4]&3), int(p[5]), int(p[6]>>4)
		h.FullRange = p[6]&1 != 0
		d.primaries, d.transfer, d.matrix = int(p[7]), int(p[8]), int(p[9])
	default: // Matroska's: features as id, length, value
		for len(p) >= 3 && p[1] == 1 {
			switch p[0] {
			case 1:
				h.Profile = int(p[2] & 3)
			case 2:
				d.level = int(p[2])
			case 3:
				h.BitDepth = int(p[2])
			}
			p = p[3:]
		}
	}
	if h.BitDepth != 10 && h.BitDepth != 12 {
		h.BitDepth = 8
	}
	if c := t.Color; c.Primaries != 0 {
		d.primaries = c.Primaries
	}
	if c := t.Color; c.Transfer != 0 {
		d.transfer = c.Transfer
	}
	return h
}

func (d *videoToolbox) info() Info { return Info{Name: "VideoToolbox", Hardware: d.hardware} }

// format is a CMVideoFormatDescription and what goes with it.
type format struct {
	desc   uintptr
	pixel  uint32
	color  media.ColorInfo
	chroma video.ChromaSite
}

// describe makes the format of the stream as it is now.
func (d *videoToolbox) describe() (f format, err error) {
	var status int32
	var info stream.Info
	switch d.track.Codec {
	case media.CodecH264, media.CodecH265:
		info = d.nal.Info()
	case media.CodecVP9:
		info = stream.Info{Width: d.vp9.Width, Height: d.vp9.Height}
	case media.CodecAV1:
		info = d.av1.Info
	}
	if err := d.opts.fits(info.Width, info.Height); err != nil {
		return f, err
	}
	switch d.track.Codec {
	case media.CodecH264, media.CodecH265:
		sets := d.nal.Sets()
		if sets == nil {
			return f, fmt.Errorf("%w: no parameter sets yet", ErrData)
		}
		ptrs, sizes := make([]uintptr, len(sets)), make([]uintptr, len(sets))
		for i, s := range sets {
			ptrs[i], sizes[i] = uintptr(unsafe.Pointer(unsafe.SliceData(s))), uintptr(len(s))
		}
		if d.track.Codec == media.CodecH264 {
			status = int32(ffi.Call(vt.formatH264, 0, uintptr(len(sets)), uintptr(unsafe.Pointer(&ptrs[0])),
				uintptr(unsafe.Pointer(&sizes[0])), uintptr(d.nal.HeaderLen()), uintptr(unsafe.Pointer(&f.desc))))
		} else {
			status = int32(ffi.Call(vt.formatHEVC, 0, uintptr(len(sets)), uintptr(unsafe.Pointer(&ptrs[0])),
				uintptr(unsafe.Pointer(&sizes[0])), uintptr(d.nal.HeaderLen()), 0, uintptr(unsafe.Pointer(&f.desc))))
		}
		runtime.KeepAlive(sets) // the pointers to them are numbers
	case media.CodecVP9:
		h := d.vp9
		matrix := h.Matrix
		if matrix == 0 {
			matrix = d.matrix
		}
		info = stream.Info{Width: h.Width, Height: h.Height, BitDepth: h.BitDepth, FullRange: h.FullRange,
			Primaries: d.primaries, Transfer: d.transfer, Matrix: matrix}
		status = d.withAtom("vpcC", stream.VPCC(h, d.level, d.primaries, d.transfer, matrix), info, &f.desc)
	case media.CodecAV1:
		status = d.withAtom("av1C", stream.AV1C(d.av1), info, &f.desc)
	}
	if status != 0 || f.desc == 0 {
		release(f.desc)
		return format{}, fmt.Errorf("%w: the stream's description: %w", ErrData, osStatus(status))
	}
	// The pixels are asked for as they are coded: VideoToolbox would turn
	// one range into the other. It reads H.265's from the parameter sets.
	full := info.FullRange
	if v := ffi.Call(vt.formatExtension, f.desc, vt.fullRangeKey); v != 0 {
		full = ffi.Call(vt.booleanValue, v)&0xff != 0
	}
	switch {
	case info.BitDepth > 8 && full:
		f.pixel = pixelxf20
	case info.BitDepth > 8:
		f.pixel = pixelx420
	case full:
		f.pixel = pixel420f
	default:
		f.pixel = pixel420v
	}
	known := func(v int) int {
		if v == 2 {
			return 0
		}
		return v
	}
	f.color = media.ColorInfo{Primaries: known(info.Primaries), Transfer: known(info.Transfer), Matrix: known(info.Matrix), FullRange: full}
	switch info.ChromaSite {
	case 1:
		f.chroma = video.ChromaLeft
	case 3:
		f.chroma = video.ChromaTopLeft
	}
	return f, nil
}

// withAtom makes a format description with a box of the stream's setup, as
// MP4 has it.
func (d *videoToolbox) withAtom(name string, box []byte, info stream.Info, desc *uintptr) int32 {
	data := cfData(box)
	defer release(data)
	atoms := dictionary(uintptr(objc.String(name)), data)
	defer release(atoms)
	ext := dictionary(vt.atomsKey, atoms, vt.fullRangeKey, boolean(info.FullRange))
	defer release(ext)
	var out uintptr
	status := int32(ffi.Call(vt.formatCreate, 0, uintptr(d.codecType), uintptr(info.Width), uintptr(info.Height),
		ext, uintptr(unsafe.Pointer(&out))))
	*desc = out
	return status
}

// configure makes the session fit the stream: the one there is takes the new
// description if it can, or else another one is made.
func (d *videoToolbox) configure() error {
	f, err := d.describe()
	if err != nil {
		return err
	}
	c := d.core
	if c.session != 0 {
		if f.pixel == d.pixel && ffi.Call(vt.sessionAccepts, c.session, f.desc)&0xff != 0 {
			release(c.format)
			c.format, d.color, d.chroma = f.desc, f.color, f.chroma
			return nil
		}
		d.finish() // the old one's pictures first
		c.end()
		if d.lost = d.lost || c.hung; d.lost {
			release(f.desc)
			return fmt.Errorf("%w: VideoToolbox hangs", ErrLost)
		}
	}
	release(c.format)
	c.format, d.pixel, d.color, d.chroma = f.desc, f.pixel, f.color, f.chroma

	var spec uintptr
	switch {
	case d.opts.OnlyHardware:
		spec = dictionary(vt.requireHardwareKey, vt.trueValue)
	case d.opts.OnlySoftware:
		spec = dictionary(vt.enableHardwareKey, vt.falseValue)
	default:
		spec = dictionary(vt.enableHardwareKey, vt.trueValue)
	}
	defer release(spec)
	surface := dictionary()
	defer release(surface)
	pixel := number(int32(f.pixel))
	defer release(pixel)
	attributes := dictionary(vt.pixelTypeKey, pixel, vt.ioSurfaceKey, surface, vt.metalKey, vt.trueValue)
	defer release(attributes)
	record := callbackRecord{vt.output.Addr(), c.id}
	var session uintptr
	status := int32(ffi.Call(vt.sessionCreate, 0, c.format, spec, attributes,
		uintptr(unsafe.Pointer(&record)), uintptr(unsafe.Pointer(&session))))
	if status != 0 || session == 0 {
		return fmt.Errorf("decode: no decompression session: %w", osStatus(status))
	}
	c.session = session
	liveSessions.Add(1)

	var v uintptr
	d.hardware = false
	if int32(ffi.Call(vt.sessionCopy, session, vt.usingHardwareKey, 0, uintptr(unsafe.Pointer(&v)))) == 0 && v != 0 {
		d.hardware = ffi.Call(vt.booleanValue, v)&0xff != 0
		release(v)
	}
	if d.opts.OnlyHardware && !d.hardware || d.opts.OnlySoftware && d.hardware {
		c.end()
		return fmt.Errorf("decode: the session is not what was asked for (hardware: %v)", d.hardware)
	}
	return nil
}

// prepare reads what a packet says about the stream. It returns the bytes for
// the decoder, nil if there is no picture in it, and whether the description
// of the stream has changed.
func (d *videoToolbox) prepare(p media.Packet) (sample []byte, changed bool, err error) {
	switch d.track.Codec {
	case media.CodecH264, media.CodecH265:
		sample, changed, err = d.nal.Unit(p.Data)
		if changed {
			d.order.depth = d.nal.Info().Reorder
		}
		return sample, changed, err
	case media.CodecVP9:
		h, key, err := stream.VP9KeyFrame(p.Data)
		if err != nil {
			return nil, false, err
		}
		if key {
			old := d.vp9
			old.Matrix = h.Matrix
			changed = h != old || h.Matrix != 0 && h.Matrix != d.vp9.Matrix
			d.vp9 = h
		}
	case media.CodecAV1:
		if !p.Key {
			break
		}
		s, found, err := stream.AV1Sequence(p.Data)
		if err != nil {
			return nil, false, err
		}
		if found && !bytes.Equal(s.OBU, d.av1.OBU) {
			d.av1, changed = s, true
		}
	}
	return p.Data, changed, nil
}

// fail keeps the first error for the caller.
func (d *videoToolbox) fail(err error) {
	if d.err == nil {
		d.err = err
	}
}

// failStatus is fail for what the session says.
func (d *videoToolbox) failStatus(status int32) {
	// IOKit's errors are the video unit's, not the stream's.
	if status == errInvalidSession || status == errMalfunction || status == errStalled || uint32(status)>>24 == 0xe0 {
		d.dead = true
	}
	d.fail(fmt.Errorf("%w: %w", ErrData, osStatus(status)))
}

func (d *videoToolbox) takeErr() error {
	err := d.err
	d.err = nil
	return err
}

func (d *videoToolbox) decode(p media.Packet) ([]*video.Frame, error) {
	if d.lost {
		return nil, ErrLost
	}
	defer objc.PoolPop(objc.PoolPush())
	if d.dead {
		if !p.Key {
			return nil, nil
		}
		if d.revived {
			d.lost = true
			return d.order.drain(nil), fmt.Errorf("%w: VideoToolbox failed again", ErrLost)
		}
		d.dead, d.revived = false, true
	}
	d.send(p)
	d.collect()
	if d.dead {
		d.finish()
		d.core.end()
	}
	return d.order.ready(nil), d.takeErr()
}

// send gives a packet to the decoder.
func (d *videoToolbox) send(p media.Packet) {
	scan := d.scans.scan(p)
	sample, changed, err := d.prepare(p)
	if err != nil {
		d.fail(fmt.Errorf("%w: %w", ErrData, err))
		return
	}
	c := d.core
	if changed || c.session == 0 {
		if err := d.configure(); err != nil {
			// A stream that never gave a picture is one that this
			// machine can't decode; later it is damage, and the next
			// key frame may set it right.
			switch {
			case errors.Is(err, ErrTooLarge), errors.Is(err, ErrLost):
			case !d.worked && !errors.Is(err, ErrData):
				err = fmt.Errorf("%w: %w", ErrUnsupported, err)
			case !errors.Is(err, ErrData):
				err = fmt.Errorf("%w: %w", ErrData, err)
			}
			d.finish()
			c.end()
			d.fail(err)
			return
		}
	}
	if len(sample) == 0 {
		return
	}

	var block, buffer uintptr
	n := uintptr(len(sample))
	status := int32(ffi.Call(vt.blockCreate, 0, 0, n, 0, 0, 0, n, blockAssureMemory, uintptr(unsafe.Pointer(&block))))
	if status == 0 {
		defer release(block)
		status = int32(ffi.Call(vt.blockReplace, uintptr(unsafe.Pointer(&sample[0])), block, 0, n))
	}
	if status == 0 {
		at := func(ticks int64) cmTime {
			return cmTime{value: int64(timeOf(ticks, d.track.Timescale)), timescale: 1e9, flags: timeValid}
		}
		timing := timingInfo{duration: at(p.Duration), presentation: at(p.PTS)}
		size := n
		status = int32(ffi.Call(vt.sampleCreate, 0, block, c.format, 1, 1, uintptr(unsafe.Pointer(&timing)),
			1, uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&buffer))))
	}
	if status != 0 {
		d.failStatus(status)
		return
	}
	defer release(buffer)

	flags := uintptr(decodeAsync)
	if p.Discard {
		flags |= decodeNoOutput
	}
	c.box.mu.Lock()
	number := c.box.next + uint64(len(d.pending))
	c.box.mu.Unlock()
	d.pending = append(d.pending, meta{timeOf(p.PTS, d.track.Timescale), timeOf(p.Duration, d.track.Timescale), p.Key, scan})
	var info uint32
	status = int32(ffi.Call(vt.sessionDecode, c.session, buffer, flags, uintptr(number), uintptr(unsafe.Pointer(&info))))
	if status != 0 {
		// The callback may have been called for it or not.
		if !c.within(func(session uintptr) { ffi.Call(vt.sessionWait, session) }) {
			d.lost = true
		}
		c.box.put(number, result{status: status})
		return
	}
	for len(d.pending) > maxInFlight && !d.dead {
		d.waitOne()
		d.collect()
	}
}

// waitOne waits for the oldest picture that is out.
func (d *videoToolbox) waitOne() {
	b := d.core.box
	late := time.NewTimer(5 * time.Second)
	defer late.Stop()
	for {
		if _, ok := b.has(); ok {
			return
		}
		select {
		case <-b.arrived:
		case <-late.C:
			d.finish()
			return
		}
	}
}

// finish waits for all pictures that are with the decoder and collects them.
func (d *videoToolbox) finish() {
	c := d.core
	if c.session != 0 && !c.within(func(session uintptr) {
		ffi.Call(vt.sessionFinish, session)
		ffi.Call(vt.sessionWait, session)
	}) {
		d.lost = true
		d.fail(fmt.Errorf("%w: VideoToolbox hangs", ErrLost))
	}
	d.collect()
	// What has not come by now never will.
	for len(d.pending) > 0 {
		n, ok := c.box.has()
		if !ok {
			c.box.put(n, result{})
		}
		d.collect()
	}
}

// collect makes frames of the pictures that have come, in the order of their
// packets.
func (d *videoToolbox) collect() {
	for len(d.pending) > 0 {
		r, ok := d.core.box.take()
		if !ok {
			return
		}
		m := d.pending[0]
		d.pending = d.pending[1:]
		if r.status != 0 {
			d.failStatus(r.status)
			continue
		}
		d.worked = true
		if r.buffer == 0 {
			continue // not to be shown, or dropped
		}
		f, err := d.frame(r.buffer, m)
		if err != nil {
			d.fail(err)
			continue
		}
		d.revived = false
		d.order.add(f)
	}
}

// picture is a locked CVPixelBuffer that a frame shows.
type picture struct {
	buffer uintptr
	shared vidframe.Shared
	frame  weak.Pointer[video.Frame]
	freed  atomic.Bool
}

// pictures has the buffers of the frames that are in use.
var pictures sync.Map // weak.Pointer[video.Frame] -> *picture

func init() {
	vidframe.SharedOf = func(f any) (vidframe.Shared, bool) {
		p, ok := pictures.Load(weak.Make(f.(*video.Frame)))
		if !ok {
			return vidframe.Shared{}, false
		}
		s := p.(*picture).shared
		return s, s.Handle != 0
	}
}

// pixelBuffer returns the CVPixelBuffer whose memory a frame's planes are, or
// 0. It has an IOSurface, which a renderer can show without a copy. It is the
// frame's: retain it to keep it past the frame's Release.
func pixelBuffer(f *video.Frame) uintptr {
	if p, ok := pictures.Load(weak.Make(f)); ok {
		return p.(*picture).buffer
	}
	return 0
}

// release is the frame's OnRelease.
func (p *picture) release(f *video.Frame) {
	f.Planes, f.Stride = [3][]byte{}, [3]int{}
	p.free()
}

// free unlocks the buffer and gives it back, once: at the last Release, or
// when the garbage collector finds that nobody has the frame.
func (p *picture) free() {
	if p.freed.Swap(true) {
		return
	}
	pictures.Delete(p.frame)
	ffi.Call(vt.unlock, p.buffer, lockReadOnly)
	release(p.buffer)
	livePictures.Add(-1)
}

// memory returns n bytes of C memory at an address.
func memory(at uintptr, n int) []byte {
	return unsafe.Slice(*(**byte)(unsafe.Pointer(&at)), n)
}

// cleanRect returns the part of a buffer of w x h that is the picture.
func cleanRect(buffer uintptr, w, h int) (x, y, cw, ch int) {
	// A CGRect with its origin at the lower left.
	var r [4]float64
	if runtime.GOARCH == "amd64" {
		ffi.Call(vt.cleanRect, uintptr(unsafe.Pointer(&r)), buffer) // returned through a pointer
	} else {
		var f ffi.Frame
		f.Int(buffer)
		if f.Call(vt.cleanRect) == nil {
			r = f.F
		}
	}
	cw, ch = int(math.Round(r[2])), int(math.Round(r[3]))
	x, y = int(math.Round(r[0])), h-int(math.Round(r[1]+r[3]))
	// Chroma has a sample for two pixels each way.
	x, y = x&^1, y&^1
	if x < 0 || y < 0 || cw <= 0 || ch <= 0 || cw > w-x || ch > h-y {
		return 0, 0, w, h
	}
	return x, y, cw, ch
}

// frame makes a frame of a retained pixel buffer, which is the frame's then,
// or released if there is an error.
func (d *videoToolbox) frame(buffer uintptr, m meta) (*video.Frame, error) {
	kind := video.NV12
	full := false
	switch pixel := uint32(ffi.Call(vt.pixelType, buffer)); pixel {
	case pixel420v, pixel420f:
		full = pixel == pixel420f
	case pixelx420, pixelxf20:
		kind, full = video.P010, pixel == pixelxf20
	default:
		release(buffer)
		return nil, fmt.Errorf("%w: pixels of type %#x", ErrData, pixel)
	}
	if status := int32(ffi.Call(vt.lock, buffer, lockReadOnly)); status != 0 {
		release(buffer)
		return nil, fmt.Errorf("%w: locking a picture: %w", ErrData, osStatus(status))
	}
	p := &picture{buffer: buffer}
	livePictures.Add(1)
	fail := func() (*video.Frame, error) {
		p.free()
		return nil, fmt.Errorf("%w: a pixel buffer that doesn't add up", ErrData)
	}
	w, h := int(ffi.Call(vt.planeWidth, buffer, 0)), int(ffi.Call(vt.planeHeight, buffer, 0))
	if ffi.Call(vt.planeCount, buffer) != 2 || w <= 0 || h <= 0 || w > 1<<15 || h > 1<<15 {
		return fail()
	}
	x, y, cw, ch := cleanRect(buffer, w, h)
	if s := ffi.Call(vt.ioSurface, buffer); s != 0 {
		p.shared = vidframe.Shared{Handle: s, ID: uint64(uint32(ffi.Call(vt.surfaceID, s))), At: image.Pt(x, y)}
	}
	f := &video.Frame{Width: cw, Height: ch, Format: kind, Time: m.time, Duration: m.duration, Key: m.key}
	setScan(f, m.scan)
	for i := range 2 {
		base := ffi.Call(vt.baseAddress, buffer, uintptr(i))
		stride := int(ffi.Call(vt.bytesPerRow, buffer, uintptr(i)))
		height := int(ffi.Call(vt.planeHeight, buffer, uintptr(i)))
		row, rows := kind.PlaneSize(i, cw, ch)
		left, top := x*kind.SampleBytes(), y>>i
		if base == 0 || stride < left+row || stride > 1<<20 || rows > height-top {
			return fail()
		}
		f.Planes[i] = memory(base+uintptr(top*stride+left), (rows-1)*stride+row)
		f.Stride[i] = stride
		p.shared.Sizes[i] = image.Pt(int(ffi.Call(vt.planeWidth, buffer, uintptr(i))), height)
	}

	// The container's word on colours counts over the stream's, and that
	// over what VideoToolbox attaches.
	f.Color = media.ColorInfo{
		Primaries: codePoint(buffer, vt.primariesKey, vt.primariesCode),
		Transfer:  codePoint(buffer, vt.transferKey, vt.transferCode),
		Matrix:    codePoint(buffer, vt.matrixKey, vt.matrixCode),
		BitDepth:  kind.Bits(),
	}
	for _, c := range []media.ColorInfo{d.color, d.track.Color} {
		if c.Primaries != 0 && c.Primaries != 2 {
			f.Color.Primaries = c.Primaries
		}
		if c.Transfer != 0 && c.Transfer != 2 {
			f.Color.Transfer = c.Transfer
		}
		if c.Matrix != 0 && c.Matrix != 2 {
			f.Color.Matrix = c.Matrix
		}
	}
	f.Color.FullRange = full || d.track.Color.FullRange

	f.Chroma = d.chroma
	if site := attached(buffer, vt.chromaKey); site != 0 {
		is := func(name uintptr) bool { return ffi.Call(vt.equal, site, name)&0xff != 0 }
		switch {
		case is(vt.chromaLeft):
			f.Chroma = video.ChromaLeft
		case is(vt.chromaCenter):
			f.Chroma = video.ChromaCenter
		case is(vt.chromaTopLeft):
			f.Chroma = video.ChromaTopLeft
		}
	}
	d.shape(f, buffer)

	p.frame = weak.Make(f)
	pictures.Store(p.frame, p)
	f.OnRelease = p.release
	runtime.AddCleanup(f, (*picture).free, p)
	return f, nil
}

// shape sets the size a frame is to be shown at: the container's if it says,
// else by the pixel aspect ratio of the stream.
func (d *videoToolbox) shape(f *video.Frame, buffer uintptr) {
	w, h := f.Width, f.Height
	rw, rh := w, h
	t := d.track
	if t.DisplayWidth > 0 && t.DisplayHeight > 0 && t.Width > 0 && t.Height > 0 {
		rw = int(math.Round(float64(w) * float64(t.DisplayWidth) / float64(t.Width)))
		rh = int(math.Round(float64(h) * float64(t.DisplayHeight) / float64(t.Height)))
	} else if aspect := attached(buffer, vt.aspectKey); aspect != 0 {
		across, down := dictionaryInt(aspect, vt.aspectH), dictionaryInt(aspect, vt.aspectV)
		if across > 0 && down > 0 {
			rw = int(math.Round(float64(w) * float64(across) / float64(down)))
		}
	}
	if (rw != w || rh != h) && rw > 0 && rh > 0 && rw <= 1<<20 && rh <= 1<<20 {
		f.RenderWidth, f.RenderHeight = rw, rh
	}
}

// restart is for drain and reset: the next packet is a key frame, maybe of
// another part of the stream.
func (d *videoToolbox) restart() {
	if d.dead {
		d.core.end()
	}
	if d.nal != nil {
		d.nal.Reset()
	}
	d.scans.reset()
}

func (d *videoToolbox) drain() ([]*video.Frame, error) {
	defer objc.PoolPop(objc.PoolPush())
	d.finish()
	frames := d.order.drain(nil)
	d.restart()
	return frames, d.takeErr()
}

func (d *videoToolbox) reset() error {
	defer objc.PoolPop(objc.PoolPush())
	d.finish()
	d.order.reset()
	d.restart()
	d.err = nil
	if d.lost {
		return ErrLost
	}
	return nil
}

func (d *videoToolbox) close() {
	defer objc.PoolPop(objc.PoolPush())
	d.cleanup.Stop()
	d.core.close()
	d.pending = nil
	d.order.reset()
}
