package sound

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/audio/dsp"
	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radlib/sys/objc"
	"git.radon.win/radon/radgo/radlib/sys/proc"
)

// One program's sound on macOS: a process tap of Core Audio, which is a
// stream of what some processes play. Only a device can be recorded, so a
// private aggregate device is made that has nothing but the tap. Both
// belong to the capturing program, and Core Audio removes them when it
// ends, however that is.
//
// A tap can keep the processes from being heard. This one starts without
// that and turns it on at the first sample that is not silence: without
// the user's permission Core Audio can give silence and no error, and the
// captured program would be heard nowhere.

const captureHeard = false

const (
	propProcesses  = 'p'<<24 | 'r'<<16 | 's'<<8 | '#' // kAudioHardwarePropertyProcessObjectList
	propProcessPID = 'p'<<24 | 'p'<<16 | 'i'<<8 | 'd' // kAudioProcessPropertyPID
	propTapFormat  = 't'<<24 | 'f'<<16 | 'm'<<8 | 't' // kAudioTapPropertyFormat
	propPlaysOn    = 'p'<<24 | 'd'<<16 | 'v'<<8 | '#' // kAudioProcessPropertyDevices
	propTapSetup   = 't'<<24 | 'd'<<16 | 's'<<8 | 'c' // kAudioTapPropertyDescription

	mutedWhenTapped = 2 // CATapMutedWhenTapped

	errPermission osStatus = '!'<<24 | 'h'<<16 | 'o'<<8 | 'g' // kAudioDevicePermissionsError

	errObject osStatus = '!'<<24 | 'o'<<16 | 'b'<<8 | 'j' // kAudioHardwareBadObjectError

	flagNonInterleaved = 1 << 5 // kAudioFormatFlagIsNonInterleaved

	maxProcesses = 4096

	// captureLook is how often the processes that play are looked at. A
	// process is there from its first use of Core Audio, which most
	// programs make well before they play.
	captureLook = 100 * time.Millisecond
	// captureAppear bounds the wait for a new tap to be known.
	captureAppear = 2 * time.Second
	// captureClose bounds the wait for Core Audio to end a Capture.
	captureClose = 5 * time.Second
)

// taps are the C functions that came with macOS 14.2.
var taps struct {
	once sync.Once
	err  error

	createTap, destroyTap             uintptr
	createDevice, destroyDevice       uintptr
	createProc, destroyProc           uintptr
	startDevice, stopDevice, setValue uintptr
}

func loadTaps() error {
	if err := loadFrameworks(); err != nil {
		return err
	}
	if err := objc.Load(); err != nil {
		return fmt.Errorf("sound: capturing a program: %w", err)
	}
	t := &taps
	t.once.Do(func() {
		lib, err := ffi.Open("/System/Library/Frameworks/CoreAudio.framework/CoreAudio", ffi.RTLD_LAZY)
		for s, p := range map[string]*uintptr{
			"AudioHardwareCreateProcessTap": &t.createTap, "AudioHardwareDestroyProcessTap": &t.destroyTap,
			"AudioHardwareCreateAggregateDevice":  &t.createDevice,
			"AudioHardwareDestroyAggregateDevice": &t.destroyDevice,
			"AudioDeviceCreateIOProcID":           &t.createProc, "AudioDeviceDestroyIOProcID": &t.destroyProc,
			"AudioDeviceStart": &t.startDevice, "AudioDeviceStop": &t.stopDevice,
			"AudioObjectSetPropertyData": &t.setValue,
		} {
			if err == nil {
				*p, err = lib.Sym(s)
			}
		}
		if err == nil && objc.Class("CATapDescription") == 0 {
			err = errors.New("no class CATapDescription")
		}
		if err != nil {
			t.err = fmt.Errorf("sound: capturing a program, which needs macOS 14.2: %w: %w", errors.ErrUnsupported, err)
		}
	})
	return t.err
}

// captureTargets decides which of Core Audio's processes are captured.
type captureTargets struct {
	root   int
	parent func(pid int) int
	reused func() bool  // root is the ID of another process by now
	known  map[int]bool // by process ID: whether it is captured
}

// update takes the processes that are there now, and returns the objects
// to capture in rising order. A process stays what it was found to be:
// its parent can end before it does. Objects are not what is remembered:
// their IDs start over when the sound service does.
func (c *captureTargets) update(pids map[uint32]int) []uint32 {
	var out []uint32
	known := make(map[int]bool, len(pids))
	for id, pid := range pids {
		mine, ok := c.known[pid]
		if !ok {
			mine = descends(pid, c.root, c.parent) && !c.reused()
		}
		known[pid] = mine
		if mine {
			out = append(out, id)
		}
	}
	c.known = known
	slices.Sort(out)
	return out
}

// descends reports whether the process pid is root or was started by it,
// directly or through others.
func descends(pid, root int, parent func(int) int) bool {
	for range 1000 {
		if pid == root {
			return true
		}
		if pid <= 1 {
			break
		}
		pid = parent(pid)
	}
	return false
}

// captureParent returns a function for the parent of a process, as far as
// the capture of root goes. macOS itself starts the services of an app, so
// their parent is launchd: WebKit, for one, plays the sound of Safari and
// of every web view in such a service. What tells whose they are is the
// coalition, the group in which macOS counts the energy of an app and its
// services. All that runs in a terminal is in the terminal's coalition,
// so this counts only when root is an app, started as one.
func captureParent(root int) func(pid int) int {
	r, err := proc.Find(root)
	var app uint64
	if err == nil && r.PPID == 1 && strings.Contains(r.Exe, ".app/Contents/MacOS/") {
		app = coalition(root)
	}
	return func(pid int) int {
		p, err := proc.Find(pid)
		if err != nil {
			return 0
		}
		if p.PPID == 1 && app != 0 && !p.Start.Before(r.Start) && coalition(pid) == app {
			return root
		}
		return p.PPID
	}
}

// reusedPID returns a function that reports whether pid is another process
// than the one that runs now. A capture can outlive its program by days,
// and must not take, and silence, the next one that gets the number.
func reusedPID(pid int) func() bool {
	return startedOtherThan(pid, startOf(pid))
}

func startedOtherThan(pid int, start time.Time) func() bool {
	return func() bool {
		now := startOf(pid)
		return !now.IsZero() && !now.Equal(start)
	}
}

// startOf returns when a process was started, or 0 if there is none.
func startOf(pid int) time.Time {
	p, err := proc.Find(pid)
	if err != nil {
		return time.Time{}
	}
	return p.Start
}

// coalition returns the resource coalition of a process, or 0. The number
// and the structure are those of XNU's bsd/sys/proc_info_private.h
// (PROC_PIDCOALITIONINFO, proc_pidcoalitioninfo).
func coalition(pid int) uint64 {
	lib, err := ffi.Open("/usr/lib/libSystem.B.dylib", ffi.RTLD_LAZY)
	if err != nil {
		return 0
	}
	fn, err := lib.Sym("proc_pidinfo")
	if err != nil {
		return 0
	}
	var info [5]uint64
	f := frame().Int(uintptr(pid)).Int(20).Int(0).Ptr(unsafe.Pointer(&info)).Int(unsafe.Sizeof(info))
	if f.Call(fn) != nil || f.Int32Result() != int32(unsafe.Sizeof(info)) {
		return 0
	}
	return info[0]
}

// audioProcesses returns Core Audio's objects for processes, with the
// process IDs. pids has those that are known already.
func audioProcesses(known map[uint32]int) (map[uint32]int, error) {
	ids, err := getArray(aqDefaultDevice, propProcesses, scopeGlobal, maxProcesses)
	if err != nil {
		return nil, err
	}
	out := make(map[uint32]int, len(ids))
	for _, id := range ids {
		pid, ok := known[id]
		if !ok {
			var v int32
			if getProperty(id, propProcessPID, scopeGlobal, &v) != nil {
				continue // gone just now
			}
			pid = int(v)
		}
		out[id] = pid
	}
	return out, nil
}

// tapGain returns what the samples of a tap have to be multiplied with,
// given the channels of the devices the program plays on. The mixdown to
// stereo is a mean over the pairs of channels: a program that plays stereo
// on an interface with eight outputs comes at a quarter of its level
// (measured with 2, 16 and 64 channels on macOS 15 and 26). When it plays
// on several devices, the least is taken, so that nothing gets louder than
// it was. 0 means that it plays nowhere now.
func tapGain(channels []int) float32 {
	gain := float32(0)
	for _, n := range channels {
		if n > 0 && (gain == 0 || float32(n)/2 < gain) {
			gain = float32(n) / 2
		}
	}
	if gain == 0 {
		return 0
	}
	return max(1, gain)
}

// playsOn returns the channels of the devices that the processes play on.
func playsOn(objects []uint32) []int {
	var out []int
	for _, o := range objects {
		devices, err := getArray(o, propPlaysOn, scopeOutput, maxDevices)
		if err != nil {
			continue // gone just now
		}
		for _, d := range devices {
			out = append(out, outputChannels(d))
		}
	}
	return out
}

// tapCapture is the capture of one program.
type tapCapture struct {
	cfg     config
	out     *captureBuffer
	targets captureTargets
	pids    map[uint32]int
	objects []uint32 // what the tap captures
	muted   bool     // it does, as far as the tap was told
	run     *tapRun

	quit, done chan struct{}
}

// openCapture starts taking the sound of the process pid.
func openCapture(ctx context.Context, pid int, c config, out *captureBuffer) (func() error, error) {
	if err := syscall.Kill(pid, 0); err == syscall.ESRCH {
		return nil, fmt.Errorf("sound: capturing process %d: %w", pid, os.ErrNotExist)
	}
	if err := loadTaps(); err != nil {
		return nil, err
	}
	b := &tapCapture{cfg: c, out: out, quit: make(chan struct{}), done: make(chan struct{}),
		targets: captureTargets{root: pid, parent: captureParent(pid), reused: reusedPID(pid)}}
	_, err := within(ctx, "capturing a program", func() (struct{}, error) { return struct{}{}, b.open() },
		func(struct{}) { b.run.close() })
	if err != nil {
		return nil, err
	}
	go b.loop()
	return b.close, nil
}

// open makes a tap and records it.
func (b *tapCapture) open() error {
	pids, err := audioProcesses(nil)
	if err != nil {
		return err
	}
	b.pids = pids
	b.objects, b.muted = b.targets.update(pids), false
	b.run, err = openTap(b.cfg, b.objects, b.out)
	return err
}

// loop keeps the tap on the program's processes until close.
func (b *tapCapture) loop() {
	defer close(b.done)
	tick := time.NewTicker(captureLook)
	defer tick.Stop()
	var bad outage
	for {
		var heard chan struct{}
		if b.run != nil && !b.muted {
			heard = b.run.heard
		}
		select {
		case <-b.quit:
			if b.run != nil {
				b.run.close()
			}
			return
		case <-heard:
		case <-tick.C:
		}
		var err error
		if b.run != nil {
			if err = b.look(); err == nil {
				bad = outage{}
				continue
			}
			b.run.close()
			b.run = nil
			if errors.Is(err, os.ErrPermission) {
				b.out.fail(err)
				<-b.quit
				return
			}
			// The sound service was started again, or the format is
			// another one.
		}
		// A new tap is not yet an end of the outage: it has to last until
		// it was looked at.
		if err == nil || !bad.tooLong(time.Now()) {
			if err = b.open(); err == nil {
				continue
			}
		}
		if bad.tooLong(time.Now()) {
			b.out.fail(fmt.Errorf("%w: %w", ErrDeviceLost, err))
			<-b.quit
			return
		}
	}
}

// outage is a time in which no tap works. The zero value is none.
type outage struct{ since time.Time }

// tooLong notes that no tap works now, and reports whether that has gone
// on for so long that the capture ends.
func (o *outage) tooLong(now time.Time) bool {
	if o.since.IsZero() {
		o.since = now
	}
	return now.Sub(o.since) > captureClose
}

// look brings the tap up to date. An error says that a new one is needed.
func (b *tapCapture) look() error {
	rate, err := b.run.format()
	if err != nil {
		return err
	}
	if rate != b.run.rate {
		return errors.New("sound: another sample rate")
	}
	pids, err := audioProcesses(b.pids)
	if err != nil {
		return err
	}
	b.pids = pids
	objects := b.targets.update(pids)
	b.run.setGain(tapGain(playsOn(objects)))
	mute := b.muted
	select {
	case <-b.run.heard:
		mute = true
	default:
	}
	if mute == b.muted && slices.Equal(objects, b.objects) {
		return nil
	}
	if err := b.run.set(objects, mute); err != nil {
		return err
	}
	b.objects, b.muted = objects, mute
	return nil
}

func (b *tapCapture) close() error {
	close(b.quit)
	select {
	case <-b.done:
		return nil
	case <-time.After(captureClose):
		return errors.New("sound: closing the capture: Core Audio does not answer")
	}
}

// tapRun is a tap that is recorded.
type tapRun struct {
	desc   objc.ID // CATapDescription, retained
	tap    uint32  // AudioObjectIDs
	device uint32
	proc   uintptr // AudioDeviceIOProcID
	cb     *ffi.Callback
	rate   int
	raw    *captureBuffer // as the tap gives it
	heard  chan struct{}  // closed at the first sample that is not silence
	sound  atomic.Bool    // heard is closed
	gain   atomic.Uint32  // the bits of a float32, see tapGain
	scaled []float32      // of record, which is not called twice at once
	pumped sync.WaitGroup
}

// openTap records what the processes play and writes it to out.
func openTap(c config, objects []uint32, out *captureBuffer) (_ *tapRun, err error) {
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	r := &tapRun{heard: make(chan struct{})}
	r.setGain(1)
	r.setGain(tapGain(playsOn(objects)))
	defer func() {
		if err != nil {
			r.close()
		}
	}()
	r.desc = objc.Class("CATapDescription").Send("alloc").Send("initStereoMixdownOfProcesses:", objectArray(objects))
	if r.desc == 0 {
		return nil, errors.New("sound: describing the tap: no description")
	}
	r.desc.Send("setName:", objc.String("Captured by "+c.name))
	r.desc.Send("setPrivate:", true)
	if err := call("tapping the program", taps.createTap, frame().Int(uintptr(r.desc)).Ptr(unsafe.Pointer(&r.tap))); err != nil {
		return nil, err
	}
	err = appeared(captureAppear, func() (err error) {
		r.rate, err = r.format()
		return err
	})
	if err != nil {
		return nil, err
	}
	uid := r.desc.Send("UUID").Send("UUIDString")
	tap := objc.New("NSMutableDictionary").Send("autorelease")
	tap.Send("setObject:forKey:", uid, objc.String("uid"))
	list := objc.New("NSMutableArray").Send("autorelease")
	list.Send("addObject:", tap)
	setup := objc.New("NSMutableDictionary").Send("autorelease")
	for k, v := range map[string]objc.ID{
		"uid":     objc.String("radgo-capture-" + strconv.Itoa(os.Getpid()) + "-" + uid.GoString()),
		"name":    objc.String("Captured by " + c.name),
		"private": number(1), // it is in no list but this program's
		"taps":    list,
	} {
		setup.Send("setObject:forKey:", v, objc.String(k))
	}
	err = call("making the recording device", taps.createDevice, frame().Int(uintptr(setup)).Ptr(unsafe.Pointer(&r.device)))
	if err != nil {
		return nil, err
	}

	r.raw = newCaptureBuffer(2, frames(captureHold, r.rate))
	src, err := convertTap(r.raw, r.rate, c)
	if err != nil {
		return nil, err
	}
	r.cb, err = ffi.NewCallback(r.record)
	if err != nil {
		return nil, fmt.Errorf("sound: capturing a program: %w", err)
	}
	err = call("recording the tap", taps.createProc, frame().Uint32(r.device).Int(r.cb.Addr()).Int(0).Ptr(unsafe.Pointer(&r.proc)))
	if err != nil {
		return nil, err
	}
	r.pumped.Add(1)
	go func() {
		defer r.pumped.Done()
		buf := make([]float32, max(1, c.rate/100)*c.chans)
		for {
			n, err := src.ReadFloat32(buf)
			out.writeFloats(buf[:n])
			if err != nil {
				return
			}
		}
	}()
	// This is what asks the user for permission.
	if err := call("starting to record", taps.startDevice, frame().Uint32(r.device).Int(r.proc)); err != nil {
		return nil, err
	}
	// The start succeeds after a No too. A change of the tap is then
	// refused, so this one, which changes nothing, tells.
	if err := r.set(objects, false); err != nil {
		return nil, err
	}
	return r, nil
}

// appeared calls read until it knows the object it reads. Core Audio can
// return the ID of a new tap a moment before the tap is there, as seen once in
// about a thousand captures on macOS 15.
func appeared(most time.Duration, read func() error) error {
	for end := time.Now().Add(most); ; time.Sleep(5 * time.Millisecond) {
		if err := read(); !errors.Is(err, errObject) || time.Now().After(end) {
			return err
		}
	}
}

// convertTap gives the sound of raw in the format of c.
func convertTap(raw *captureBuffer, rate int, c config) (audio.Source, error) {
	to := c.layout
	if to == 0 {
		to = audio.DefaultLayout(c.chans)
	}
	var src audio.Source = &rawSource{raw, audio.Format{SampleRate: rate, Channels: 2, Layout: audio.Stereo, BitsPerSample: 32, Float: true}}
	var err error
	if to != audio.Stereo {
		src, err = dsp.NewRemix(src, to, nil)
	}
	if err == nil && rate != c.rate {
		src, err = dsp.NewResampler(src, c.rate, nil)
	}
	if err != nil {
		return nil, fmt.Errorf("sound: capturing %d Hz with %d channels: %w: %w", c.rate, c.chans, errors.ErrUnsupported, err)
	}
	return src, nil
}

// rawSource is a captureBuffer as an audio.Source.
type rawSource struct {
	buf *captureBuffer
	f   audio.Format
}

func (s *rawSource) Format() audio.Format                   { return s.f }
func (s *rawSource) ReadFloat32(dst []float32) (int, error) { return s.buf.read(dst) }

// objectArray returns an autoreleased NSArray of NSNumbers.
func objectArray(objects []uint32) objc.ID {
	a := objc.New("NSMutableArray").Send("autorelease")
	for _, id := range objects {
		a.Send("addObject:", number(id))
	}
	return a
}

func number(v uint32) objc.ID {
	return objc.Class("NSNumber").Send("numberWithUnsignedInt:", v)
}

// format returns the sample rate of the tap, which is that of the device
// the program plays on.
func (r *tapRun) format() (int, error) {
	var d streamDescription
	if err := getProperty(r.tap, propTapFormat, scopeGlobal, &d); err != nil {
		return 0, err
	}
	if d.format != formatLinearPCM || d.flags&flagsFloat != flagsFloat || d.flags&flagNonInterleaved != 0 ||
		d.bits != 32 || d.channels != 2 || !(d.rate >= 1 && d.rate <= dsp.MaxSampleRate) {
		return 0, fmt.Errorf("sound: a tap with an unknown format: %+v", d)
	}
	return int(math.Round(d.rate)), nil
}

// set changes what the tap captures while it runs.
func (r *tapRun) set(objects []uint32, mute bool) error {
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	r.desc.Send("setProcesses:", objectArray(objects))
	if mute {
		r.desc.Send("setMuteBehavior:", mutedWhenTapped)
	}
	addr := property{propTapSetup, scopeGlobal, 0}
	desc := uintptr(r.desc)
	err := call("changing the tap", taps.setValue, frame().Uint32(r.tap).Ptr(unsafe.Pointer(&addr)).
		Uint32(0).Int(0).Uint32(uint32(unsafe.Sizeof(desc))).Ptr(unsafe.Pointer(&desc)))
	if errors.Is(err, errPermission) {
		return fmt.Errorf("sound: the user has not allowed to capture a program: %w: %w", os.ErrPermission, err)
	}
	return err
}

// audioBufferList is an AudioBufferList with its first buffer.
type audioBufferList struct {
	count    uint32
	_        uint32 // the buffers hold pointers
	channels uint32
	size     uint32
	data     unsafe.Pointer
}

// record is the AudioDeviceIOProc. A thread of Core Audio waits for it.
func (r *tapRun) record(a *ffi.CallbackArgs) { r.take((*audioBufferList)(a.Ptr(2))) }

func (r *tapRun) take(in *audioBufferList) {
	if in == nil || in.count == 0 || in.channels != 2 || in.data == nil {
		return
	}
	s := unsafe.Slice((*float32)(in.data), in.size/8*2)
	if !r.sound.Load() && slices.ContainsFunc(s, func(v float32) bool { return v != 0 }) {
		r.sound.Store(true)
		close(r.heard)
	}
	if gain := math.Float32frombits(r.gain.Load()); gain != 1 {
		r.scaled = append(r.scaled[:0], s...)
		for i := range r.scaled {
			// The program can have gone to a device with fewer channels
			// since the last look. That must not become a blast.
			r.scaled[i] = max(-1, min(1, r.scaled[i]*gain))
		}
		s = r.scaled
	}
	r.raw.writeFloats(s)
}

// setGain sets a result of tapGain. In a pause the last one stays.
func (r *tapRun) setGain(v float32) {
	if v > 0 {
		r.gain.Store(math.Float32bits(v))
	}
}

// close ends the recording and removes the tap. It works on what openTap
// left half done too.
func (r *tapRun) close() {
	if r.proc != 0 {
		frame().Uint32(r.device).Int(r.proc).Call(taps.stopDevice)
		frame().Uint32(r.device).Int(r.proc).Call(taps.destroyProc)
	}
	if r.device != 0 {
		frame().Uint32(r.device).Call(taps.destroyDevice)
	}
	if r.tap != 0 {
		frame().Uint32(r.tap).Call(taps.destroyTap)
	}
	if r.raw != nil {
		r.raw.fail(ErrClosed)
	}
	r.pumped.Wait()
	if r.cb != nil {
		r.cb.Free()
	}
	if r.desc != 0 {
		r.desc.Release()
	}
}
