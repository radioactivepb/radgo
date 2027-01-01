package decode

// The decoder of Windows: a Media Foundation transform (MFT), with Direct3D 11
// where the graphics card decodes. All of it runs on one OS thread of the
// decoder's own, so that COM is set up once and stays so, and so that frames
// that are released after Close still have a thread to give their memory
// back on.

import (
	"context"
	"errors"
	"fmt"
	"math"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/internal/vidframe"
	"git.radon.win/radon/radgo/radlib/internal/wincom"
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/sys/win32"
	"git.radon.win/radon/radgo/radlib/video"
)

const (
	mfMostActivates  = 16
	mfMostTypes      = 64
	mfMostOutputs    = 1024 // for one packet or a drain
	mfMostChanges    = 8    // of the output type in a row
	mfMostSample     = 1 << 28
	mfSpareSamples   = 8
	mfMostLoans      = 16 // frames with memory of the system; more are copies
	mfAsyncPatience  = 5 * time.Second
	mfMostFrameBytes = 1 << 30
)

// mfBackend is the Decoder's side.
type mfBackend struct {
	s *mfSession
	i Info
}

// mfSession is what lives on the thread.
type mfSession struct {
	thread *wincom.Thread
	hung   atomic.Bool // a call didn't come back; the thread is lost
	track  media.Track
	opts   Options
	stream mfStream
	scans  *scanner

	started  bool // MFStartup was called
	card     *mfCard
	decodes  bool // the card says it decodes this
	mft      uintptr
	activate uintptr
	events   uintptr // IMFMediaEventGenerator of an asynchronous MFT
	in, out  uint32  // stream IDs
	info     Info

	layout  mfLayout
	typed   bool // the output type is set
	outInfo mftOutputStreamInfo
	changes int // of the output type since the last picture

	times     mfTimes
	ring      mfRing
	spare     []*mfMemory // samples of ours for the next pictures
	data      []byte      // the Annex B of a packet
	needInput int         // an asynchronous MFT asks for this many samples
	drained   bool        // and has said that it is drained
	fed       bool        // samples went in since the last drain
	restart   bool        // the next sample follows a jump
	damaged   bool        // an output failed: start again at a key frame
	lost      error
	pool      *mfPool

	// For Options.KeepOnCard.
	kept    []*mfOnCard // free
	loader  mfRing      // for frames whose samples are asked for
	plain   int         // so many of the next pictures go to ordinary memory
	refused error       // why the card can't share textures

	// What calls point to, in one place in memory.
	arg struct {
		buffer mftOutputBuffer
		status uint32
	}

	mu       sync.Mutex
	back     []*mfMemory // given back by frames
	loans    int         // frames that have memory of the system or of the card
	keptBack []*mfOnCard
	closed   bool

	closing, ending sync.Once
}

// mfMemory is a sample and its buffer: one of ours that waits for a picture,
// or one that a frame holds locked.
type mfMemory struct {
	s              *mfSession
	sample, buffer uintptr
	lock2D         uintptr // the IMF2DBuffer that was locked, or 0 for the buffer
	size           uint32  // of one of ours, else 0
	given          atomic.Bool
}

// give gives a frame's memory back, once.
func (m *mfMemory) give() {
	if !m.given.Swap(true) {
		m.s.returned(func() { m.s.back = append(m.s.back, m) })
	}
}

// returned ends the loan of a frame. note is called with s.mu held.
func (s *mfSession) returned(note func()) {
	s.mu.Lock()
	note()
	s.loans--
	closed, idle := s.closed, s.loans == 0
	s.mu.Unlock()
	if closed { // nothing else will come to take it
		s.run(func() error { return nil })
		if idle {
			s.end()
		}
	}
}

// mfPool has the memory of frames that were copied.
type mfPool struct {
	mu   sync.Mutex
	free [][]byte
}

func (p *mfPool) get(n int) []byte {
	p.mu.Lock()
	defer p.mu.Unlock()
	for len(p.free) > 0 {
		b := p.free[len(p.free)-1]
		p.free = p.free[:len(p.free)-1]
		if cap(b) >= n && cap(b)/2 <= n { // else the size has changed
			return b[:n]
		}
	}
	return make([]byte, n)
}

func (p *mfPool) put(b []byte) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.free) < mfSpareSamples {
		p.free = append(p.free, b)
	}
}

// mfNames are what a codec is called and where Windows gets its decoder.
var mfNames = map[string][2]string{
	media.CodecH264: {"H.264", "a Windows N edition needs the Media Feature Pack"},
	media.CodecH265: {"H.265", "it comes with HEVC Video Extensions from the Microsoft Store"},
	media.CodecVP9:  {"VP9", "it comes with VP9 Video Extensions from the Microsoft Store"},
	media.CodecAV1:  {"AV1", "it comes with AV1 Video Extension from the Microsoft Store"},
}

// openSystem opens the system's decoder.
func openSystem(t media.Track, o Options) (backend, error) {
	name, ok := mfNames[t.Codec]
	if !ok {
		return nil, fmt.Errorf("%w: codec %q", ErrUnsupported, t.Codec)
	}
	stream, err := mfParse(t)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnsupported, err)
	}
	if t.Width < 0 || t.Height < 0 || t.Width > mfMaxSize || t.Height > mfMaxSize {
		return nil, fmt.Errorf("%w: %s of %d x %d", ErrUnsupported, name[0], t.Width, t.Height)
	}
	for _, p := range []*win32.Proc{procMFStartup, procMFTEnumEx, procMFCreateMediaType, procMFCreateSample} {
		if err := p.Find(); err != nil {
			return nil, fmt.Errorf("%w: Media Foundation is not there (%s): %w", ErrUnsupported, mfNames[media.CodecH264][1], err)
		}
	}
	thread, err := wincom.StartThread(false)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnsupported, err)
	}
	s := &mfSession{thread: thread, track: t, opts: o, stream: stream, scans: newScanner(t), restart: true, pool: &mfPool{}}
	s.track.CodecPrivate = nil // what is needed of it is in stream
	if err := s.run(s.open); err != nil {
		s.close()
		return nil, fmt.Errorf("%w: %w", ErrUnsupported, err)
	}
	b := &mfBackend{s: s, i: s.info}
	// For a Decoder that is dropped without Close.
	runtime.AddCleanup(b, func(s *mfSession) { go s.close() }, s)
	return b, nil
}

// hangTimeout is far more than any one call takes. A card's video unit that
// gets damaged data can keep a call of Media Foundation from ever returning.
const hangTimeout = 10 * time.Second

var errHung = fmt.Errorf("%w: Media Foundation hangs", ErrLost)

// run calls f on the thread, after taking back what frames have given. A
// thread that doesn't come back is left behind with all that the session
// has: nothing of it is safe to touch or to free while the call runs.
func (s *mfSession) run(f func() error) error {
	if s.hung.Load() {
		return errHung
	}
	ctx, cancel := context.WithTimeout(context.Background(), hangTimeout)
	defer cancel()
	err := s.thread.Run(ctx, func() error {
		s.reclaim()
		return f()
	})
	// Only the context returns this, and f has not.
	if err == context.DeadlineExceeded {
		s.hung.Store(true)
		return errHung
	}
	return err
}

func (s *mfSession) open() error {
	r, _, _ := procMFStartup.Call(mfVersion, mfStartupNoSocket)
	if err := mfResult("MFStartup", r); err != nil {
		return err
	}
	s.started = true // MF counts these
	if !s.opts.OnlySoftware {
		s.openCard()
	}
	subtypes := []*wincom.GUID{&subH264}
	switch s.track.Codec {
	case media.CodecH265:
		subtypes = []*wincom.GUID{&subHEVC, &subHEVCES}
	case media.CodecVP9:
		subtypes = []*wincom.GUID{&subVP9}
	case media.CodecAV1:
		subtypes = []*wincom.GUID{&subAV1}
	}
	// The synchronous MFTs first. Cards that have only an asynchronous one of
	// their maker come after them.
	lists := []uint32{mftEnumSync | mftEnumSort}
	if s.opts.OnlySoftware {
		lists = append(lists, mftEnumAsync|mftEnumSort)
	} else {
		lists = append(lists, mftEnumAsync|mftEnumHardware|mftEnumSort)
	}
	var failed error
	found := false
	for {
		for _, flags := range lists {
			for _, subtype := range subtypes {
				activates, err := mfEnum(flags, subtype)
				if err != nil {
					return err
				}
				for _, a := range activates {
					if s.mft != 0 {
						wincom.Release(a)
						continue
					}
					found = true
					if err := s.use(a, subtype, flags&mftEnumHardware != 0); err != nil {
						failed = err
					}
				}
				if s.mft != 0 {
					if !s.info.Hardware {
						s.card.close()
						s.card = nil
					}
					return nil
				}
			}
		}
		if !found || s.card == nil || s.opts.OnlyHardware {
			break
		}
		// None could be set up with the card: again without it.
		s.card.close()
		s.card = nil
	}
	name := mfNames[s.track.Codec]
	switch {
	case !found:
		return fmt.Errorf("Media Foundation has no decoder for %s (%s)", name[0], name[1])
	case failed == nil:
		return fmt.Errorf("no Media Foundation decoder takes this %s", name[0])
	}
	return fmt.Errorf("no Media Foundation decoder takes this %s: %w", name[0], failed)
}

// openCard opens the graphics card: the one that draws the app's windows if
// frames are to stay there and it decodes this.
func (s *mfSession) openCard() {
	on := vidframe.DrawsWith.Load()
	if !s.opts.KeepOnCard {
		on = nil
	}
	for {
		if card, err := mfOpenCard(on); err == nil {
			s.card = card
			s.decodes = card.decodes(s.track.Codec, s.stream.bits, s.track.Width, s.track.Height)
		}
		if on == nil || s.decodes {
			return
		}
		s.card.close()
		s.card, on = nil, nil
	}
}

var errSoftwareOnly = errors.New("the graphics card does not decode this video")

// use makes the MFT of an IMFActivate and sets it up. It takes the activate.
// hardware is for one that the card's maker brought.
func (s *mfSession) use(activate uintptr, subtype *wincom.GUID, hardware bool) (err error) {
	s.activate = activate
	defer func() {
		if err != nil {
			s.dropTransform()
		}
	}()
	name := getString(activate, &mftFriendlyName)
	out := new(uintptr)
	if err := mfCheck("ActivateObject", wincom.Call(activate, activateObject, guidArg(&iidTransform), uintptr(unsafe.Pointer(out)))); err != nil {
		return err
	}
	s.mft = *out
	attributes := new(uintptr)
	if wincom.Call(s.mft, mftGetAttributes, uintptr(unsafe.Pointer(attributes))) < 0 {
		*attributes = 0
	}
	a := *attributes
	defer wincom.Release(a)
	aware := false
	if a != 0 {
		if v, _ := getUint32(a, &transformAsync); v != 0 {
			if err := setUint32(a, &transformUnlock, 1); err != nil {
				return err
			}
			if s.events, err = wincom.QueryInterface(s.mft, &iidEventGenerator); err != nil {
				return err
			}
		}
		v, _ := getUint32(a, &saD3D11Aware)
		aware = v != 0
	}
	ids := new([2]uint32)
	if wincom.Call(s.mft, mftGetStreamIDs, 1, uintptr(unsafe.Pointer(&ids[0])), 1, uintptr(unsafe.Pointer(&ids[1]))) < 0 {
		*ids = [2]uint32{}
	}
	s.in, s.out = ids[0], ids[1]
	useCard := s.card != nil && (s.decodes || hardware) && aware &&
		wincom.Call(s.mft, mftProcessMessage, mftSetD3DManager, s.card.manager) >= 0
	s.info = Info{Name: "Media Foundation", Hardware: useCard || hardware}
	if name != "" {
		s.info.Name += ": " + name
	}
	if s.opts.OnlyHardware && !s.info.Hardware {
		return errSoftwareOnly
	}
	if err := s.setInput(subtype); err != nil {
		return err
	}
	// Some say what they give out only once they have seen samples.
	if err := s.setOutput(); err != nil && !isHR(err, mfeTypeNotSet) {
		return err
	}
	s.message(mftNotifyBeginStreaming)
	s.message(mftNotifyStartOfStream)
	return nil
}

func isHR(err error, hr uint32) bool {
	var e *mfError
	return errors.As(err, &e) && e.hr == hr
}

func (s *mfSession) message(m uintptr) error {
	return mfCheck("ProcessMessage", wincom.Call(s.mft, mftProcessMessage, m, 0))
}

func (s *mfSession) setInput(subtype *wincom.GUID) error {
	mt, err := newMediaType()
	if err != nil {
		return err
	}
	defer wincom.Release(mt)
	if err := setGUID(mt, &mtMajorType, &mediaTypeVideo); err != nil {
		return err
	}
	if err := setGUID(mt, &mtSubtype, subtype); err != nil {
		return err
	}
	if w, h := s.track.Width, s.track.Height; w > 0 && h > 0 {
		if err := setUint64(mt, &mtFrameSize, uint64(w)<<32|uint64(h)); err != nil {
			return err
		}
	}
	// Films can switch between frames and fields.
	if err := setUint32(mt, &mtInterlace, mfInterlaceMixed); err != nil {
		return err
	}
	return mfCheck("SetInputType", wincom.Call(s.mft, mftSetInputType, uintptr(s.in), mt, 0))
}

// setOutput picks NV12 or P010 among what the MFT offers and reads how it
// will lay the pictures out.
func (s *mfSession) setOutput() error {
	want := &subNV12
	if s.stream.bits == 10 {
		want = &subP010
	}
	var best uintptr
	var format video.Format
	for i := range mfMostTypes {
		out := new(uintptr)
		hr := wincom.Call(s.mft, mftGetOutputAvailableType, uintptr(s.out), uintptr(i), uintptr(unsafe.Pointer(out)))
		if uint32(hr) == mfeNoMoreTypes {
			break
		}
		if err := mfCheck("GetOutputAvailableType", hr); err != nil {
			wincom.Release(best)
			return err
		}
		sub, _ := getGUID(*out, &mtSubtype)
		var f video.Format
		switch sub {
		case subNV12:
			f = video.NV12
		case subP010:
			f = video.P010
		}
		if f == 0 || best != 0 && sub != *want {
			wincom.Release(*out)
			continue
		}
		wincom.Release(best)
		best, format = *out, f
		if sub == *want {
			break
		}
	}
	if best == 0 {
		return fmt.Errorf("%w: the decoder gives out neither NV12 nor P010", ErrUnsupported)
	}
	defer wincom.Release(best)
	if err := mfCheck("SetOutputType", wincom.Call(s.mft, mftSetOutputType, uintptr(s.out), best, 0)); err != nil {
		return err
	}
	current := new(uintptr)
	if err := mfCheck("GetOutputCurrentType", wincom.Call(s.mft, mftGetOutputCurrentType, uintptr(s.out), uintptr(unsafe.Pointer(current)))); err != nil {
		return err
	}
	defer wincom.Release(*current)
	l, err := s.readLayout(*current, format)
	if err != nil {
		return err
	}
	info := new(mftOutputStreamInfo)
	if err := mfCheck("GetOutputStreamInfo", wincom.Call(s.mft, mftGetOutputStreamInfo, uintptr(s.out), uintptr(unsafe.Pointer(info)))); err != nil {
		return err
	}
	s.layout, s.outInfo, s.typed = l, *info, true
	return nil
}

func (s *mfSession) readLayout(mt uintptr, format video.Format) (l mfLayout, err error) {
	size, ok := getUint64(mt, &mtFrameSize)
	w, h := size>>32, size&math.MaxUint32
	if !ok || w == 0 || h == 0 || w > mfMaxSize || h > mfMaxSize {
		return l, fmt.Errorf("%w: the decoder gives out %d x %d", ErrData, w, h)
	}
	l = mfLayout{format: format, codedW: int(w), codedH: int(h)}
	a, ok := getArea(mt, &mtAperture)
	if !ok || a.w <= 0 || a.h <= 0 {
		a, ok = getArea(mt, &mtGeometric)
	}
	if !ok {
		a = mfVideoArea{w: int32(w), h: int32(h)}
	}
	l.crop(int(a.x), int(a.y), int(a.w), int(a.h))
	if v, ok := getUint64(mt, &mtPixelAspect); ok {
		l.parN, l.parD = int(min(v>>32, 1<<20)), int(min(v&math.MaxUint32, 1<<20))
	}
	l.stride = int(w) * format.SampleBytes()
	if v, ok := getUint32(mt, &mtStride); ok && v != 0 {
		l.stride = int(int32(v))
	}
	primaries, _ := getUint32(mt, &mtPrimaries)
	transfer, _ := getUint32(mt, &mtTransfer)
	matrix, _ := getUint32(mt, &mtMatrix)
	nominal, _ := getUint32(mt, &mtNominal)
	l.color = mfSystemColor(primaries, transfer, matrix, nominal)
	siting, _ := getUint32(mt, &mtSiting)
	l.chroma = mfSiting(siting)
	return l, nil
}

func (b *mfBackend) info() Info { return b.i }

func (b *mfBackend) decode(p media.Packet) (frames []*video.Frame, err error) {
	// A call that hangs may still write to out later.
	out := new([]*video.Frame)
	if err = b.s.run(func() error { return b.s.decode(p, out) }); err != errHung {
		frames = *out
	}
	runtime.KeepAlive(b)
	return frames, err
}

func (b *mfBackend) drain() (frames []*video.Frame, err error) {
	out := new([]*video.Frame)
	if err = b.s.run(func() error { return b.s.drain(out) }); err != errHung {
		frames = *out
	}
	runtime.KeepAlive(b)
	return frames, err
}

func (b *mfBackend) reset() error {
	err := b.s.run(b.s.reset)
	runtime.KeepAlive(b)
	return err
}

func (b *mfBackend) close() { b.s.close() }

// failed turns the result of a call that failed into what the caller of the
// Decoder is told.
func (s *mfSession) failed(what string, hr uint32) error {
	err := error(&mfError{what, hr})
	gone := s.card.removed()
	switch {
	case gone != nil:
		err = fmt.Errorf("%w (%w)", err, gone)
	case hr == dxgiDeviceRemoved || hr == dxgiDeviceHung || hr == dxgiDeviceReset || hr == dxgiDriverInternal || hr == mfeShutdown:
	default:
		s.damaged = true
		return fmt.Errorf("%w: %w", ErrData, err)
	}
	s.lost = fmt.Errorf("%w: %w", ErrLost, err)
	return s.lost
}

func (s *mfSession) decode(p media.Packet, frames *[]*video.Frame) error {
	if s.lost != nil {
		return s.lost
	}
	if len(p.Data) > mfMostSample {
		return fmt.Errorf("%w: a packet of %d bytes", ErrData, len(p.Data))
	}
	// A decoder that failed starts again at a key frame, so that it isn't
	// stuck for the rest of the film.
	if s.damaged && p.Key {
		if err := s.drain(frames); s.lost != nil {
			return err
		}
		s.damaged = false
	}
	if s.track.Codec == media.CodecVP9 && p.Key {
		if depth, color, ok := mfVP9Header(p.Data); ok {
			if depth > 10 {
				return fmt.Errorf("%w: VP9 of %d bits", ErrData, depth)
			}
			s.stream.bits, s.stream.color = depth, color
		}
	}
	var params []byte
	if p.Key || s.restart {
		params = s.stream.params
	}
	data, err := mfAnnexB(s.data[:0], p.Data, s.stream.nal, params, s.stream.hevc)
	s.data = data
	if err != nil {
		return err
	}
	if s.stream.hevc && p.Key {
		s.stream.sequence(data)
	}
	packet := mfPacket{
		time: timeOf(p.PTS, s.track.Timescale), duration: timeOf(p.Duration, s.track.Timescale),
		key: p.Key, discard: p.Discard, scan: s.scans.scan(p),
	}
	sample, err := s.input(data, s.times.add(packet), packet)
	if err != nil {
		return err
	}
	defer wincom.Release(sample)
	s.changes = 0
	for try := 0; ; try++ {
		if s.events != 0 {
			if err := s.pump(frames, func() bool { return s.needInput > 0 }); err != nil {
				return err
			}
		}
		hr := uint32(wincom.Call(s.mft, mftProcessInput, uintptr(s.in), sample, 0))
		if hr == mfeNotAccepting && try < 4 {
			// It wants its pictures taken first.
			if err := s.pull(frames); err != nil {
				return err
			}
			continue
		}
		if int32(hr) < 0 {
			return s.failed("ProcessInput", hr)
		}
		break
	}
	s.fed, s.restart = true, false
	if s.events != 0 {
		s.needInput--
		err = s.pump(frames, nil)
	} else {
		err = s.pull(frames)
	}
	if err != nil {
		return err
	}
	return s.collect(frames, false)
}

// input makes the sample of a packet.
func (s *mfSession) input(data []byte, at int64, p mfPacket) (uintptr, error) {
	sample, buffer, err := newSample(uint32(max(len(data), 1)), 0)
	if err != nil {
		return 0, err
	}
	defer wincom.Release(buffer) // the sample holds it
	ptr := new(uintptr)
	err = mfCheck("Lock", wincom.Call(buffer, bufferLock, uintptr(unsafe.Pointer(ptr)), 0, 0))
	if err == nil {
		copy(unsafe.Slice(win32.FromLParam[byte](*ptr), len(data)), data)
		err = mfCheck("Unlock", wincom.Call(buffer, bufferUnlock))
	}
	if err == nil {
		err = mfCheck("SetCurrentLength", wincom.Call(buffer, bufferSetCurrentLength, uintptr(len(data))))
	}
	if err == nil {
		err = mfCheck("SetSampleTime", wincom.Call(sample, sampleSetTime, mfWords(uint64(at))...))
	}
	if err == nil && p.duration > 0 {
		err = mfCheck("SetSampleDuration", wincom.Call(sample, sampleSetDuration, mfWords(uint64(p.duration/100))...))
	}
	if err == nil && p.key {
		err = setUint32(sample, &sampleCleanPoint, 1)
	}
	if err == nil && s.restart {
		err = setUint32(sample, &sampleDiscontinued, 1)
	}
	if err != nil {
		wincom.Release(sample)
		return 0, err
	}
	return sample, nil
}

// pull takes the pictures that a synchronous MFT has ready.
func (s *mfSession) pull(frames *[]*video.Frame) error {
	for range mfMostOutputs {
		more, err := s.output(frames)
		if err != nil || !more {
			return err
		}
	}
	s.damaged = true
	return fmt.Errorf("%w: the decoder does not stop giving out pictures", ErrData)
}

// pump handles the events of an asynchronous MFT: all that are there, or,
// with until, those up to when it says true.
func (s *mfSession) pump(frames *[]*video.Frame, until func() bool) error {
	last := time.Now()
	for range 1 << 20 {
		if until != nil && until() {
			return nil
		}
		event := new(uintptr)
		hr := uint32(wincom.Call(s.events, eventGeneratorGetEvent, eventNoWait, uintptr(unsafe.Pointer(event))))
		if hr == mfeNoEvents {
			if until == nil {
				return nil
			}
			if time.Since(last) > mfAsyncPatience {
				break
			}
			time.Sleep(time.Millisecond)
			continue
		}
		if int32(hr) < 0 {
			return s.failed("GetEvent", hr)
		}
		kind := new(uint32)
		wincom.Call(*event, eventGetType, uintptr(unsafe.Pointer(kind)))
		wincom.Release(*event)
		last = time.Now()
		switch *kind {
		case meTransformNeedInput:
			s.needInput++
		case meTransformHaveOutput:
			if _, err := s.output(frames); err != nil {
				return err
			}
		case meTransformDrainDone:
			s.drained = true
		}
	}
	s.lost = fmt.Errorf("%w: the decoder stopped answering", ErrLost)
	return s.lost
}

// output takes one picture from the MFT. more says to ask again.
func (s *mfSession) output(frames *[]*video.Frame) (more bool, err error) {
	var own *mfMemory
	s.arg.buffer = mftOutputBuffer{stream: s.out}
	if s.typed && s.outInfo.flags&mftOutputProvidesSamples == 0 {
		if own, err = s.sample(); err != nil {
			return false, err
		}
		s.arg.buffer.sample = own.sample
	}
	hr := uint32(wincom.Call(s.mft, mftProcessOutput, 0, 1,
		uintptr(unsafe.Pointer(&s.arg.buffer)), uintptr(unsafe.Pointer(&s.arg.status))))
	wincom.Release(s.arg.buffer.events)
	sample, status := s.arg.buffer.sample, s.arg.buffer.status
	if own != nil && sample != own.sample {
		s.recycle(own)
		own = nil
	}
	drop := func() {
		if own != nil {
			s.recycle(own)
		} else {
			wincom.Release(sample)
		}
	}
	switch {
	case hr == mfeNeedMoreInput:
		drop()
		return false, nil
	case hr == mfeStreamChange || hr == mfeTypeNotSet:
		drop()
		if s.changes++; s.changes > mfMostChanges {
			return false, s.failed("ProcessOutput", hr)
		}
		if err := s.setOutput(); err != nil {
			s.lost = fmt.Errorf("%w: the video changed to what the decoder can't give out: %w", ErrLost, err)
			return false, s.lost
		}
		if err := s.tooLarge(); err != nil {
			return false, err
		}
		return true, nil
	case int32(hr) < 0:
		drop()
		return false, s.failed("ProcessOutput", hr)
	case status&mftOutputNoSample == mftOutputNoSample || sample == 0:
		drop()
		return true, nil
	}
	// If the file didn't tell the size, the MFT began with one of its own, and
	// that may be the right one.
	if err := s.tooLarge(); err != nil {
		drop()
		return false, err
	}
	s.changes = 0
	return true, s.picture(sample, own, frames)
}

// tooLarge ends the session if its pictures are over Options.MaxPixels.
func (s *mfSession) tooLarge() error {
	if err := s.opts.fits(s.layout.codedW, s.layout.codedH); err != nil {
		s.lost = fmt.Errorf("%w: %w", ErrLost, err)
		return s.lost
	}
	return nil
}

// sample returns a sample of ours for the next picture.
func (s *mfSession) sample() (*mfMemory, error) {
	l := &s.layout
	size := int64(s.outInfo.size)
	if size == 0 {
		size = int64(l.codedW) * int64(l.codedH+(l.codedH+1)/2) * int64(l.format.SampleBytes())
	}
	if size <= 0 || size > mfMostFrameBytes {
		return nil, fmt.Errorf("%w: pictures of %d bytes", ErrData, size)
	}
	for len(s.spare) > 0 {
		m := s.spare[len(s.spare)-1]
		s.spare = s.spare[:len(s.spare)-1]
		if m.size == uint32(size) {
			return m, nil
		}
		m.release()
	}
	sample, buffer, err := newSample(uint32(size), s.outInfo.alignment)
	if err != nil {
		return nil, err
	}
	return &mfMemory{s: s, sample: sample, buffer: buffer, size: uint32(size)}, nil
}

func (m *mfMemory) release() {
	wincom.Release(m.lock2D)
	wincom.Release(m.buffer)
	wincom.Release(m.sample)
	m.lock2D, m.buffer, m.sample = 0, 0, 0
}

// recycle keeps a sample of ours, which is not locked, for another picture.
func (s *mfSession) recycle(m *mfMemory) {
	if m.size == 0 || len(s.spare) >= mfSpareSamples || s.mft == 0 {
		m.release()
		return
	}
	wincom.Call(m.buffer, bufferSetCurrentLength, 0)
	// A new one, so that give works once for each frame that has it.
	s.spare = append(s.spare, &mfMemory{s: s, sample: m.sample, buffer: m.buffer, size: m.size})
}

// unlock undoes the lock of lock.
func (m *mfMemory) unlock() {
	if m.lock2D != 0 {
		wincom.Call(m.lock2D, buffer2DUnlock)
		wincom.Release(m.lock2D)
		m.lock2D = 0
	} else {
		wincom.Call(m.buffer, bufferUnlock)
	}
}

// reclaim takes back the memory that frames have given.
func (s *mfSession) reclaim() {
	s.mu.Lock()
	back, kept := s.back, s.keptBack
	s.back, s.keptBack = nil, nil
	s.mu.Unlock()
	s.keepFree(kept)
	for _, m := range back {
		m.unlock()
		s.recycle(m)
	}
}

// picture makes a frame of what the MFT has put out. own is the sample if it
// is one of ours. It takes the sample.
func (s *mfSession) picture(sample uintptr, own *mfMemory, frames *[]*video.Frame) error {
	m := own
	if m == nil {
		m = &mfMemory{s: s, sample: sample}
	}
	kept := false // by a frame
	defer func() {
		switch {
		case kept:
		case own != nil:
			s.recycle(m)
		default:
			m.release()
		}
	}()
	at := new(int64)
	if wincom.Call(sample, sampleGetTime, uintptr(unsafe.Pointer(at))) < 0 {
		*at = mfTicks(0)
	}
	packet := s.times.get(*at)
	if packet.discard {
		return nil
	}
	if m.buffer == 0 {
		count := new(uint32)
		wincom.Call(sample, sampleGetBufferCount, uintptr(unsafe.Pointer(count)))
		out := new(uintptr)
		var hr win32.HRESULT
		if *count == 1 {
			hr = wincom.Call(sample, sampleGetBufferByIndex, 0, uintptr(unsafe.Pointer(out)))
		} else {
			hr = wincom.Call(sample, sampleToContiguous, uintptr(unsafe.Pointer(out)))
		}
		if err := mfCheck("GetBuffer", hr); err != nil {
			s.damaged = true
			return fmt.Errorf("%w: %w", ErrData, err)
		}
		m.buffer = *out
	}
	if own == nil {
		if dxgi, err := wincom.QueryInterface(m.buffer, &iidDXGIBuffer); err == nil {
			defer wincom.Release(dxgi)
			return s.texture(dxgi, packet, frames)
		}
	}
	// Pictures that are on their way from the card come first.
	if err := s.collect(frames, true); err != nil {
		return err
	}
	planes, err := s.lock(m)
	if err != nil {
		s.damaged = true
		return err
	}
	f := s.frame(&s.layout, packet)
	// The frame takes the memory itself if it is ours. What an MFT lends is
	// copied, since it may have only a few. So are frames of a caller who
	// holds many: the garbage collector doesn't see the system's memory, and
	// would be late to take what isn't released.
	if own != nil && s.lent() < mfMostLoans && planes.direct(f) {
		kept = true
		s.mu.Lock()
		s.loans++
		s.mu.Unlock()
		f.OnRelease = func(*video.Frame) { m.give() }
		runtime.AddCleanup(f, (*mfMemory).give, m)
	} else {
		s.copied(f, &planes)
		m.unlock()
	}
	*frames = append(*frames, f)
	return nil
}

// lent returns how many frames have memory of the system.
func (s *mfSession) lent() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loans
}

// lock locks the buffer of a picture that is in memory and finds its planes.
// On an error the buffer is not left locked.
func (s *mfSession) lock(m *mfMemory) (planes mfPlanes, err error) {
	l := &s.layout
	start := new(uintptr)
	var pitch int
	var mem []byte
	// rows is the bytes that the planes take with rows step bytes apart.
	rows := func(step int) int64 { return int64(step) * int64(l.codedH+(l.codedH+1)/2) }
	if m.size == 0 { // the MFT's own: it may have two dimensions
		if two, scan0, step2, end := mfLock2D(m.buffer); two != 0 {
			m.lock2D, pitch = two, step2
			step := max(pitch, -pitch)
			n := rows(step)
			if scan0 != 0 && step <= 16*mfMaxSize && n == int64(int(n)) {
				low := scan0
				if pitch < 0 { // the lowest row of the luma comes first
					low -= uintptr(step) * uintptr(l.codedH-1)
				}
				if end != 0 && end > low { // where the buffer says it ends
					n = min(n, int64(end-low))
				}
				mem = unsafe.Slice(win32.FromLParam[byte](low), int(n))
			}
		}
	}
	if m.lock2D == 0 {
		n := new(uint32)
		if err := mfCheck("Lock", wincom.Call(m.buffer, bufferLock, uintptr(unsafe.Pointer(start)), 0, uintptr(unsafe.Pointer(n)))); err != nil {
			return planes, fmt.Errorf("%w: %w", ErrData, err)
		}
		pitch = l.stride
		if *start != 0 && *n > 0 && *n <= mfMostFrameBytes {
			mem = unsafe.Slice(win32.FromLParam[byte](*start), int(*n))
		}
	}
	planes, err = l.planes(mem, pitch, l.codedH)
	if err != nil {
		m.unlock()
	}
	return planes, err
}

// mfLock2D locks a buffer that has two dimensions, for reading. It returns
// the interface to unlock and release, or 0; the first byte of the top row;
// the bytes from one row to the next; and where the buffer ends, or 0.
func mfLock2D(buffer uintptr) (two, scan0 uintptr, pitch int, end uintptr) {
	out := new(struct {
		scan0, start uintptr
		pitch        int32
		length       uint32
	})
	if two, err := wincom.QueryInterface(buffer, &iid2DBuffer2); err == nil {
		if wincom.Call(two, buffer2DLockSize, lock2DRead, uintptr(unsafe.Pointer(&out.scan0)), uintptr(unsafe.Pointer(&out.pitch)),
			uintptr(unsafe.Pointer(&out.start)), uintptr(unsafe.Pointer(&out.length))) >= 0 {
			return two, out.scan0, int(out.pitch), out.start + uintptr(out.length)
		}
		wincom.Release(two)
	}
	if two, err := wincom.QueryInterface(buffer, &iid2DBuffer); err == nil {
		if wincom.Call(two, buffer2DLock, uintptr(unsafe.Pointer(&out.scan0)), uintptr(unsafe.Pointer(&out.pitch))) >= 0 {
			return two, out.scan0, int(out.pitch), 0
		}
		wincom.Release(two)
	}
	return 0, 0, 0, 0
}

// frame returns a frame without its samples.
func (s *mfSession) frame(l *mfLayout, p mfPacket) *video.Frame {
	f := &video.Frame{
		Width: l.w, Height: l.h, Format: l.format, Chroma: s.stream.chroma,
		Color: mfColor(s.track.Color, s.stream.color, l.color),
		Time:  p.time, Duration: p.duration, Key: p.key,
	}
	setScan(f, p.scan)
	if f.Chroma == video.ChromaUnknown {
		f.Chroma = l.chroma
	}
	f.RenderWidth, f.RenderHeight = l.render(s.track)
	return f
}

// copied gives f a copy of the planes, in memory that is used again after
// its Release.
func (s *mfSession) copied(f *video.Frame, planes *mfPlanes) {
	pool, mem := s.pool, s.pool.get(planes.size())
	planes.copyTo(f, mem)
	var once sync.Once
	f.OnRelease = func(*video.Frame) { once.Do(func() { pool.put(mem) }) }
}

// texture starts to read a picture back from the card.
func (s *mfSession) texture(dxgi uintptr, p mfPacket, frames *[]*video.Frame) error {
	tex := new(uintptr)
	slice := new(uint32)
	err := mfCheck("GetResource", wincom.Call(dxgi, dxgiBufferGetResource, guidArg(&iidTexture2D), uintptr(unsafe.Pointer(tex))))
	if err == nil {
		defer wincom.Release(*tex)
		err = mfCheck("GetSubresourceIndex", wincom.Call(dxgi, dxgiBufferGetSubresource, uintptr(unsafe.Pointer(slice))))
	}
	if err == nil && s.card == nil {
		err = errors.New("a texture without a card")
	}
	if err == nil && s.ring.full() {
		err = s.read(frames, true)
	}
	var desc *textureDesc
	if err == nil {
		desc, err = mfTexture(*tex, &s.layout)
	}
	if err == nil {
		err = s.ring.copy(s.card, *tex, *slice, desc, s.keep(desc), s.layout, p)
	}
	if err == nil || errors.Is(err, ErrData) || errors.Is(err, ErrLost) {
		return err
	}
	var e *mfError
	if errors.As(err, &e) {
		return s.failed(e.what, e.hr)
	}
	return fmt.Errorf("%w: %w", ErrData, err)
}

// read makes a frame of the oldest picture in the ring. Without wait it does
// nothing if the card isn't done with it.
func (s *mfSession) read(frames *[]*video.Frame, wait bool) error {
	_, err := s.ring.read(s.card, wait, func(l mfLayout, p mfPacket, planes *mfPlanes, kept *mfOnCard) {
		f := s.frame(&l, p)
		if kept != nil {
			s.lend(f, kept, l)
		} else {
			s.copied(f, planes)
		}
		*frames = append(*frames, f)
	})
	var e *mfError
	if errors.As(err, &e) {
		return s.failed(e.what, e.hr)
	}
	return err
}

// collect reads what the card is done with, or all with wait. The newest
// pictures otherwise stay: waiting for them would leave the card idle.
func (s *mfSession) collect(frames *[]*video.Frame, wait bool) error {
	var first error
	for range len(s.ring.slots) {
		n := s.ring.n
		if n == 0 {
			break
		}
		if err := s.read(frames, wait); err != nil {
			if first == nil {
				first = err
			}
			if s.lost != nil {
				break
			}
		}
		if s.ring.n == n {
			break
		}
	}
	return first
}

func (s *mfSession) drain(frames *[]*video.Frame) error {
	if s.lost != nil {
		return s.lost
	}
	var err error
	if s.fed {
		s.message(mftNotifyEndOfStream)
		s.drained, s.changes = false, 0
		if err = s.message(mftCommandDrain); err == nil {
			if s.events != 0 {
				err = s.pump(frames, func() bool { return s.drained })
			} else {
				err = s.pull(frames)
			}
		}
	}
	if s.lost != nil {
		return err
	}
	if e := s.collect(frames, true); err == nil {
		err = e
	}
	if e := s.flush(); err == nil {
		err = e
	}
	return err
}

func (s *mfSession) reset() error {
	if s.lost != nil {
		return s.lost
	}
	return s.flush()
}

// flush throws away what is inside. The next sample follows a jump.
func (s *mfSession) flush() error {
	s.keepFree(s.ring.drop())
	s.times.clear()
	s.scans.reset()
	s.fed, s.restart, s.damaged, s.needInput = false, true, false, 0
	err := s.message(mftCommandFlush)
	if s.events != 0 { // what it asked for before no longer counts
		for range mfMostOutputs {
			event := new(uintptr)
			if wincom.Call(s.events, eventGeneratorGetEvent, eventNoWait, uintptr(unsafe.Pointer(event))) < 0 {
				break
			}
			wincom.Release(*event)
		}
	}
	if err == nil {
		err = s.message(mftNotifyStartOfStream)
	}
	if err != nil {
		s.lost = fmt.Errorf("%w: %w", ErrLost, err)
		return s.lost
	}
	return nil
}

func (s *mfSession) dropTransform() {
	wincom.Release(s.events)
	wincom.Release(s.mft)
	if s.activate != 0 {
		wincom.Call(s.activate, activateShutdown)
		wincom.Release(s.activate)
	}
	s.events, s.mft, s.activate, s.typed = 0, 0, 0, false
	for _, m := range s.spare {
		m.release()
	}
	s.spare = nil
}

// close frees the decoder. The thread and Media Foundation stay until the
// last frame that has their memory is released, and so does the card.
func (s *mfSession) close() {
	s.closing.Do(func() {
		s.run(func() error {
			s.dropTransform()
			s.ring.close()
			s.keepNone()
			return nil
		})
		if s.hung.Load() {
			return
		}
		s.mu.Lock()
		s.closed = true
		idle := s.loans == 0
		s.mu.Unlock()
		if idle {
			s.end()
		}
	})
}

func (s *mfSession) end() {
	if s.hung.Load() {
		return
	}
	s.ending.Do(func() {
		s.run(func() error {
			s.loader.close()
			s.keepNone()
			s.card.close()
			s.card = nil
			if s.started {
				procMFShutdown.Call()
				s.started = false
			}
			return nil
		})
		if !s.hung.Load() {
			s.thread.Close() // it would wait for a call that hangs
		}
	})
}
