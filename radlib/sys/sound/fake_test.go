package sound

import (
	"context"
	"errors"
	"io"
	"slices"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media/audio"
)

// fakeDevice is a backend whose clock the test turns.
type fakeDevice struct {
	mu      sync.Mutex
	cfg     config
	ev      *events
	size    int       // frames it holds
	owed    int       // of them, not offered yet
	queue   []float32 // written and not heard
	heard   []float32
	running bool
	starts  int
	flushes int
	dead    error // every call fails with it
	noStart error // run(true) fails with it
	closed  bool
	drained chan struct{} // closed when the queue is empty
	calls   []string
}

func (d *fakeDevice) chans() int { return d.cfg.chans }

func (d *fakeDevice) room() (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.use()
	return max(d.size-d.owed-len(d.queue)/d.chans(), 0), d.dead
}

func (d *fakeDevice) use() {
	if d.closed {
		panic("closed backend used")
	}
}

func (d *fakeDevice) write(p []float32) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.use()
	if len(p)%d.chans() != 0 || len(p)/d.chans() > d.size-len(d.queue)/d.chans() {
		panic("write past room")
	}
	if d.dead == nil {
		d.queue = append(d.queue, p...)
	}
	return d.dead
}

func (d *fakeDevice) queued() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.use()
	return len(d.queue) / d.chans()
}

func (d *fakeDevice) run(on bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.use()
	if on == d.running {
		panic("run told twice")
	}
	d.running = on
	if on {
		d.starts++
		if d.noStart != nil {
			return d.noStart
		}
	}
	return d.dead
}

func (d *fakeDevice) flush() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.use()
	if d.running {
		panic("flush while running")
	}
	d.queue = nil
	d.flushes++
	return d.dead
}

func (d *fakeDevice) drain(stop <-chan struct{}) error {
	d.mu.Lock()
	if len(d.queue) == 0 {
		d.mu.Unlock()
		return nil
	}
	ch := make(chan struct{})
	d.drained = ch
	d.mu.Unlock()
	select {
	case <-ch:
		return nil
	case <-stop:
		return errStopped
	}
}

func (d *fakeDevice) close() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.use()
	d.closed = true
}

// play lets n frames pass, if the device runs, and returns how many had
// sound.
func (d *fakeDevice) play(n int) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.running || d.closed || d.dead != nil {
		return 0
	}
	k := min(n*d.chans(), len(d.queue))
	d.heard = append(d.heard, d.queue[:k]...)
	d.queue = d.queue[k:]
	if len(d.queue) == 0 && d.drained != nil {
		close(d.drained)
		d.drained = nil
	} else if k < n*d.chans() {
		d.ev.underrun()
	}
	d.ev.wake()
	return k / d.chans()
}

func (d *fakeDevice) kill(err error) {
	d.mu.Lock()
	d.dead = err
	d.mu.Unlock()
	d.ev.lost(err)
}

func (d *fakeDevice) snapshot() (queue, heard []float32, running bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.queue), slices.Clone(d.heard), d.running
}

// fakeSystem opens fakeDevices.
type fakeSystem struct {
	mu      sync.Mutex
	devices []*fakeDevice
	fail    error
	opens   int
	slow    map[string]chan struct{} // opening one of these waits
}

func (f *fakeSystem) open(ctx context.Context, c config, ev *events) (backend, error) {
	if ch := f.slow[c.device]; ch != nil {
		select {
		case <-ch:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.opens++
	if f.fail != nil {
		return nil, f.fail
	}
	d := &fakeDevice{cfg: c, ev: ev, size: c.latency}
	f.devices = append(f.devices, d)
	return d, nil
}

func (f *fakeSystem) last() *fakeDevice {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.devices[len(f.devices)-1]
}

// eventually waits for something another goroutine does.
func eventually(t *testing.T, what string, f func() bool) {
	t.Helper()
	for i := 0; !f(); i++ {
		if i == 5000 {
			t.Fatalf("never happened: %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

// mono1k has a frame each millisecond, so that 100 frames are the
// default latency and a volume ramp takes 10.
var mono1k = audio.Format{SampleRate: 1000, Channels: 1}

func ramp(from, n int) []float32 {
	p := make([]float32, n)
	for i := range p {
		p[i] = float32(from+i) / 65536
	}
	return p
}

func openFake(t *testing.T, opt *Options) (*Stream, *fakeSystem) {
	t.Helper()
	f := &fakeSystem{}
	s, err := openWith(context.Background(), mono1k, opt, f.open)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, f
}

func write(t *testing.T, s *Stream, p []float32) {
	t.Helper()
	if n, err := s.Write(p); n != len(p) || err != nil {
		t.Fatalf("Write: %d, %v", n, err)
	}
}

func TestStreamStartRule(t *testing.T) {
	s, f := openFake(t, nil)
	d := f.last()
	write(t, s, ramp(0, 49))
	if _, _, on := d.snapshot(); on {
		t.Error("started before half the latency")
	}
	if s.Position() != 0 || s.Queued() != 49 {
		t.Errorf("position %d, queued %d", s.Position(), s.Queued())
	}
	write(t, s, ramp(49, 1))
	if _, _, on := d.snapshot(); !on {
		t.Error("not started at half the latency")
	}
	d.play(20)
	if s.Position() != 20 || s.Queued() != 30 {
		t.Errorf("position %d, queued %d", s.Position(), s.Queued())
	}
}

func TestStreamGap(t *testing.T) {
	s, f := openFake(t, nil)
	d := f.last()
	write(t, s, ramp(0, 60))
	d.play(70) // dry
	if s.Underruns() != 1 {
		t.Errorf("%d underruns, want 1", s.Underruns())
	}
	// The sound waits for half the latency again.
	write(t, s, ramp(60, 10))
	if _, _, on := d.snapshot(); on {
		t.Error("goes on with too little after a gap")
	}
	write(t, s, ramp(70, 40))
	if _, _, on := d.snapshot(); !on {
		t.Error("does not go on after a gap")
	}
	d.play(50)
	if _, heard, _ := d.snapshot(); !slices.Equal(heard, ramp(0, 110)) {
		t.Errorf("heard %d frames, or wrong ones", len(heard))
	}
	if s.Position() != 110 {
		t.Errorf("position %d", s.Position())
	}
}

// After a flush a sound server says a little late that there is room. The
// sound must not start with the few frames that fit before that.
func TestStreamRoomComesLate(t *testing.T) {
	s, f := openFake(t, nil)
	d := f.last()
	for _, late := range []bool{true, false} {
		d.mu.Lock()
		d.owed = 95
		d.mu.Unlock()
		wrote := make(chan struct{})
		go func() {
			write(t, s, ramp(0, 60))
			close(wrote)
		}()
		eventually(t, "5 frames", func() bool { q, _, _ := d.snapshot(); return len(q) == 5 })
		if late {
			time.Sleep(10 * time.Millisecond)
			if _, _, on := d.snapshot(); on {
				t.Error("started with 5 frames")
			}
		} else {
			// No more room comes: the device is that small.
			eventually(t, "a start", func() bool { _, _, on := d.snapshot(); return on })
		}
		d.mu.Lock()
		d.owed = 0
		d.mu.Unlock()
		d.ev.wake()
		<-wrote
		if q, _, on := d.snapshot(); len(q) != 60 || !on {
			t.Errorf("%d frames, running %v", len(q), on)
		}
		s.Flush()
	}
}

func TestStreamWriteWaits(t *testing.T) {
	s, f := openFake(t, nil)
	d := f.last()
	done := make(chan error, 1)
	go func() { _, err := s.Write(ramp(0, 250)); done <- err }()
	for range 40 {
		eventually(t, "a full queue", func() bool {
			q, h, _ := d.snapshot()
			return len(q) == 100 || len(q)+len(h) == 250
		})
		d.play(10)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, heard, _ := d.snapshot(); !slices.Equal(heard, ramp(0, 250)) {
		t.Errorf("heard %d frames, or wrong ones", len(heard))
	}
	// A pause fills the queue and holds the writer; Close frees it.
	s.Pause()
	go func() { _, err := s.Write(ramp(0, 101)); done <- err }()
	eventually(t, "a full queue", func() bool { q, _, _ := d.snapshot(); return len(q) == 100 })
	select {
	case err := <-done:
		t.Fatalf("Write did not wait: %v", err)
	case <-time.After(10 * time.Millisecond):
	}
	s.Close()
	if err := <-done; !errors.Is(err, ErrClosed) {
		t.Errorf("Write on Close: %v", err)
	}
	if _, err := s.Write(ramp(0, 1)); !errors.Is(err, ErrClosed) {
		t.Errorf("Write after Close: %v", err)
	}
	for _, err := range []error{s.Pause(), s.Resume(), s.Flush(), s.Drain(context.Background())} {
		if !errors.Is(err, ErrClosed) {
			t.Errorf("after Close: %v", err)
		}
	}
	if err := s.Close(); err != nil {
		t.Errorf("second Close: %v", err)
	}
	if s.Position() != 250 {
		t.Errorf("position after Close: %d", s.Position())
	}
}

func TestStreamDrain(t *testing.T) {
	s, f := openFake(t, nil)
	d := f.last()
	if err := s.Drain(context.Background()); err != nil {
		t.Fatal(err) // nothing to wait for
	}
	done := make(chan error, 1)
	drain := func(ctx context.Context) { go func() { done <- s.Drain(ctx) }() }
	draining := func() bool { d.mu.Lock(); defer d.mu.Unlock(); return d.drained != nil }

	write(t, s, ramp(0, 5)) // short of the start rule
	drain(context.Background())
	eventually(t, "drain", draining)
	d.play(3)
	// A pause does not end it.
	s.Pause()
	time.Sleep(2 * time.Millisecond)
	if n := d.play(9); n != 0 {
		t.Errorf("%d frames played in the pause", n)
	}
	s.Resume()
	eventually(t, "drain after the pause", func() bool { _, _, on := d.snapshot(); return on && draining() })
	select {
	case err := <-done:
		t.Fatalf("ended early: %v", err)
	default:
	}
	d.play(3)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if s.Position() != 5 || s.Underruns() != 0 {
		t.Errorf("position %d, %d underruns", s.Position(), s.Underruns())
	}

	// ctx ends the wait, not the sound.
	ctx, cancel := context.WithCancel(context.Background())
	write(t, s, ramp(5, 60))
	drain(ctx)
	eventually(t, "drain", draining)
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
	if n := d.play(10); n != 10 {
		t.Errorf("%d frames played after the cancel", n)
	}

	// Flush ends it.
	drain(context.Background())
	eventually(t, "drain", draining)
	s.Flush()
	if err := <-done; err != nil {
		t.Errorf("flushed: %v", err)
	}
	if s.Position() != 65 || s.Queued() != 0 {
		t.Errorf("position %d, queued %d after the flush", s.Position(), s.Queued())
	}

	// So does Close.
	write(t, s, ramp(0, 60))
	drain(context.Background())
	eventually(t, "drain", draining)
	s.Close()
	if err := <-done; !errors.Is(err, ErrClosed) {
		t.Errorf("closed: %v", err)
	}
}

func TestStreamVolume(t *testing.T) {
	s, f := openFake(t, &Options{Latency: time.Second})
	d := f.last()
	ones := make([]float32, 40)
	for i := range ones {
		ones[i] = 1
	}
	s.SetVolume(0.5) // before the sound: no ramp
	write(t, s, ones[:10])
	s.SetVolume(1)
	write(t, s, ones[:20])
	s.SetVolume(-3)
	write(t, s, ones[:20])
	q, _, _ := d.snapshot()
	if q[0] != 0.5 || q[9] != 0.5 || q[14] != 1 || q[29] != 1 || q[39] > 1e-6 || q[49] != 0 {
		t.Errorf("volumes %v", q)
	}
	for i := 1; i < len(q); i++ {
		if c := q[i] - q[i-1]; c > 0.1001 || c < -0.1001 {
			t.Errorf("a jump of %v at %d", c, i)
		}
	}
	// Values that would hurt.
	s2, f2 := openFake(t, nil)
	nan := float32(0)
	nan /= nan
	inf := float32(1e38)
	inf *= 10
	write(t, s2, []float32{nan, inf, -inf, 3, -3, 0.25})
	if q, _, _ := f2.last().snapshot(); !slices.Equal(q, []float32{0, 1, -1, 1, -1, 0.25}) {
		t.Errorf("out of range: %v", q)
	}
}

func TestStreamLoss(t *testing.T) {
	defer func(w []time.Duration) { reopenWaits = w }(reopenWaits)
	reopenWaits = []time.Duration{0, time.Millisecond, time.Millisecond}

	s, f := openFake(t, nil)
	write(t, s, ramp(0, 60))
	d := f.last()
	d.play(20)
	d.kill(errors.New("unplugged"))
	if s.Position() > 60 {
		t.Errorf("position %d", s.Position())
	}
	// The next write goes to a new device; the 40 frames are lost.
	write(t, s, ramp(60, 60))
	if f.last() == d {
		t.Fatal("no new device")
	}
	if !d.closed {
		t.Error("the old device is not closed")
	}
	if q, _, on := f.last().snapshot(); !slices.Equal(q, ramp(60, 60)) || !on {
		t.Errorf("new device: %d frames, running %v", len(q), on)
	}
	if s.Position() != 60 {
		t.Errorf("position %d", s.Position())
	}

	// A drain on a lost device ends, and a pause is kept.
	done := make(chan error, 1)
	go func() { done <- s.Drain(context.Background()) }()
	eventually(t, "drain", func() bool { d := f.last(); d.mu.Lock(); defer d.mu.Unlock(); return d.drained != nil })
	f.last().kill(errors.New("unplugged"))
	if err := <-done; err != nil {
		t.Errorf("drain: %v", err)
	}
	// While the Stream is paused nothing is opened.
	s.Pause()
	opens := f.opens
	wrote := make(chan struct{})
	go func() {
		if _, err := s.Write(ramp(0, 60)); err != nil {
			t.Errorf("Write: %v", err)
		}
		close(wrote)
	}()
	select {
	case <-wrote:
		t.Error("written while paused without a device")
	case <-time.After(20 * time.Millisecond):
	}
	if f.opens != opens {
		t.Error("a device opened during the pause")
	}
	s.Resume()
	<-wrote
	if _, _, on := f.last().snapshot(); !on {
		t.Error("not running after the pause")
	}

	// No new device: the error stays.
	f.mu.Lock()
	f.fail = ErrNoDevice
	f.mu.Unlock()
	f.last().kill(errors.New("unplugged"))
	for range 2 {
		if _, err := s.Write(ramp(0, 1)); !errors.Is(err, ErrDeviceLost) || !errors.Is(err, ErrNoDevice) {
			t.Errorf("Write: %v", err)
		}
	}
	if err := s.Flush(); !errors.Is(err, ErrDeviceLost) {
		t.Errorf("Flush: %v", err)
	}
	if err := s.SetDevice(context.Background(), "x"); !errors.Is(err, ErrDeviceLost) {
		t.Errorf("SetDevice: %v", err)
	}
}

// A device that opens and then fails at once is not tried for ever.
func TestStreamBrokenDevice(t *testing.T) {
	defer func(w []time.Duration) { reopenWaits = w }(reopenWaits)
	reopenWaits = []time.Duration{0, time.Millisecond, time.Millisecond}
	opens := 0
	s, err := openWith(context.Background(), mono1k, &Options{Device: "x"}, func(_ context.Context, c config, ev *events) (backend, error) {
		if c.device != "x" {
			t.Errorf("opened %q", c.device)
		}
		opens++
		return &fakeDevice{cfg: c, ev: ev, size: c.latency, dead: errors.New("broken")}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Write(ramp(0, 10)); !errors.Is(err, ErrDeviceLost) {
		t.Errorf("Write: %v", err)
	}
	if opens != 4 {
		t.Errorf("%d opens", opens)
	}
}

func TestStreamSetDevice(t *testing.T) {
	s, f := openFake(t, nil)
	write(t, s, ramp(0, 100))
	a := f.last()
	a.play(20)
	wrote := make(chan struct{})
	go func() {
		write(t, s, ramp(100, 100)) // waits after 20 frames
		close(wrote)
	}()
	eventually(t, "full", func() bool { q, _, _ := a.snapshot(); return len(q) == 100 })
	if err := s.SetDevice(context.Background(), "b"); err != nil {
		t.Fatal(err)
	}
	<-wrote
	b := f.last()
	if b == a || b.cfg.device != "b" || !a.closed {
		t.Fatalf("not moved: %q", b.cfg.device)
	}
	if q, _, on := b.snapshot(); !slices.Equal(q, ramp(120, 80)) || !on {
		t.Errorf("new device: %d frames, running %v", len(q), on)
	}
	if n := s.Position(); n != 120 {
		t.Errorf("position %d", n)
	}
	// One that does not open changes nothing.
	f.mu.Lock()
	f.fail = ErrNoDevice
	f.mu.Unlock()
	if err := s.SetDevice(context.Background(), "c"); !errors.Is(err, ErrNoDevice) {
		t.Errorf("SetDevice: %v", err)
	}
	if n := b.play(10); n != 10 {
		t.Error("the old device was stopped")
	}
	s.Close()
	if err := s.SetDevice(context.Background(), ""); !errors.Is(err, ErrClosed) {
		t.Errorf("SetDevice: %v", err)
	}
}

// lateDrain is a device whose drain ends at the moment ctx does.
type lateDrain struct {
	*fakeDevice
	cancel func()
}

func (d lateDrain) drain(stop <-chan struct{}) error {
	d.play(1000)
	d.cancel()
	<-stop
	return nil
}

// A drain that is through counts, also when ctx has ended: the device has
// stopped, and the next write must start it.
func TestStreamDrainAtDeadline(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	d := &fakeDevice{}
	s, err := openWith(context.Background(), mono1k, nil, func(_ context.Context, c config, ev *events) (backend, error) {
		d.cfg, d.ev, d.size = c, ev, c.latency
		return lateDrain{d, cancel}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	write(t, s, ramp(0, 20))
	if err := s.Drain(ctx); err != nil {
		t.Errorf("Drain: %v", err)
	}
	write(t, s, ramp(0, 60))
	if d.starts != 2 {
		t.Errorf("%d starts", d.starts)
	}
}

// A Write that waits for room goes on when Resume finds the device gone.
func TestStreamLossAtResume(t *testing.T) {
	s, f := openFake(t, nil)
	write(t, s, ramp(0, 100))
	d := f.last()
	s.Pause()
	res := make(chan error, 1)
	go func() {
		_, err := s.Write(ramp(100, 60))
		res <- err
	}()
	time.Sleep(10 * time.Millisecond)
	d.mu.Lock()
	d.noStart = errors.New("unplugged")
	d.mu.Unlock()
	s.Resume()
	select {
	case err := <-res:
		if err != nil || f.last() == d {
			t.Errorf("Write: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Write hangs")
	}
}

// After a gap what the device still holds counts for the start.
func TestStreamGapRest(t *testing.T) {
	s, f := openFake(t, nil)
	write(t, s, ramp(0, 60))
	d := f.last()
	d.ev.underrun() // with 60 frames left, as PipeWire does with fewer
	start := time.Now()
	write(t, s, ramp(0, 40))
	write(t, s, nil)
	if _, _, on := d.snapshot(); !on || time.Since(start) > fullAfter/2 {
		t.Errorf("running %v after %v", on, time.Since(start))
	}
}

// Sounds that each begin with a Flush prove a device too, and the error
// at the end stays as it is.
func TestStreamTriesStartOver(t *testing.T) {
	defer func(w []time.Duration) { reopenWaits = w }(reopenWaits)
	reopenWaits = []time.Duration{0, 0}
	s, f := openFake(t, nil)
	for i := range 6 {
		s.Flush()
		if _, err := s.Write(ramp(0, 60)); err != nil {
			t.Fatal(i, err)
		}
		f.last().play(30)
		s.mu.Lock()
		s.opened = s.opened.Add(-2 * provenAfter)
		s.mu.Unlock()
		s.Flush()
		f.last().kill(errors.New("unplugged"))
	}
	f.mu.Lock()
	f.fail = ErrNoDevice
	f.mu.Unlock()
	_, first := s.Write(ramp(0, 1))
	for range 3 {
		if _, err := s.Write(ramp(0, 1)); !errors.Is(err, ErrDeviceLost) || err.Error() != first.Error() {
			t.Errorf("%v, first %v", err, first)
		}
	}
}

// While Write tries to get a lost device back the user can choose
// another one, or pause.
func TestStreamLossThenChoice(t *testing.T) {
	lost := func(waits ...time.Duration) (*Stream, *fakeSystem, chan error) {
		reopenWaits = waits
		s, f := openFake(t, &Options{Device: "a"})
		write(t, s, ramp(0, 60))
		f.mu.Lock()
		f.fail = ErrNoDevice
		f.mu.Unlock()
		f.last().kill(errors.New("unplugged"))
		res := make(chan error, 1)
		go func() {
			_, err := s.Write(ramp(0, 60))
			res <- err
		}()
		time.Sleep(20 * time.Millisecond)
		f.mu.Lock()
		f.fail = nil
		f.mu.Unlock()
		return s, f, res
	}
	defer func(w []time.Duration) { reopenWaits = w }(reopenWaits)

	// Write goes on at once, not after its wait of a minute.
	s, f, res := lost(0, time.Minute)
	if err := s.SetDevice(context.Background(), "b"); err != nil {
		t.Fatal(err)
	}
	if err := <-res; err != nil {
		t.Errorf("Write after SetDevice: %v", err)
	}
	if d := f.last(); d.cfg.device != "b" || d.closed || len(f.devices) != 2 {
		t.Errorf("on %q, closed %v, %d devices", d.cfg.device, d.closed, len(f.devices))
	}

	// A pause stops the tries, and they start over after it.
	s, f, res = lost(0, 100*time.Millisecond)
	s.Pause()
	f.mu.Lock()
	opens := f.opens
	f.mu.Unlock()
	time.Sleep(150 * time.Millisecond)
	f.mu.Lock()
	if f.opens != opens {
		t.Error("tried during the pause")
	}
	f.mu.Unlock()
	s.Resume()
	if err := <-res; err != nil {
		t.Errorf("Write after the pause: %v", err)
	}
}

func TestStreamSetDeviceTwice(t *testing.T) {
	f := &fakeSystem{slow: map[string]chan struct{}{"slow": make(chan struct{})}}
	s, err := openWith(context.Background(), mono1k, nil, f.open)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	first := make(chan error, 1)
	go func() { first <- s.SetDevice(context.Background(), "slow") }()
	eventually(t, "the first call", func() bool { s.mu.Lock(); defer s.mu.Unlock(); return s.picks == 1 })
	if err := s.SetDevice(context.Background(), "fast"); err != nil {
		t.Fatal(err)
	}
	close(f.slow["slow"])
	if err := <-first; err != nil {
		t.Error(err)
	}
	if got := s.b.(*fakeDevice).cfg.device; got != "fast" || !f.last().closed {
		t.Errorf("on %q", got)
	}
}

// delayed is a device with 60 frames of its own behind the queue.
type delayed struct{ *fakeDevice }

func (d delayed) queued() int { return d.fakeDevice.queued() + 60 }

// Late writes in small pieces make one gap, not one each, also when the
// device's own delay is over half the latency.
func TestStreamGapWithDelay(t *testing.T) {
	var d *fakeDevice
	s, err := openWith(context.Background(), mono1k, nil, func(_ context.Context, c config, ev *events) (backend, error) {
		d = &fakeDevice{cfg: c, ev: ev, size: c.latency}
		return delayed{d}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	write(t, s, ramp(0, 100))
	d.play(110)
	for range 5 {
		write(t, s, ramp(0, 5))
		d.play(10)
	}
	if n := s.Underruns(); n != 1 {
		t.Errorf("%d underruns", n)
	}
}

func TestWatchAgain(t *testing.T) {
	defer func(w time.Duration) { rewatchWait = w }(rewatchWait)
	rewatchWait = time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	down := errors.New("server gone")
	n := 0
	var seen [][]Device
	err := watchWith(ctx, func(d []Device) {
		if seen = append(seen, d); len(seen) == 3 {
			cancel()
		}
	}, func(ctx context.Context, report func([]Device)) error {
		if n++; n == 2 {
			return down // still away
		}
		report([]Device{{ID: "a"}})
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return down
	})
	if !errors.Is(err, context.Canceled) || len(seen) != 3 || len(seen[0]) != 1 || len(seen[1]) != 0 || len(seen[2]) != 1 {
		t.Errorf("%v, %v", seen, err)
	}
	if err := watchWith(context.Background(), nil, func(context.Context, func([]Device)) error { return down }); err != down {
		t.Errorf("no first list: %v", err)
	}
}

func TestStreamArguments(t *testing.T) {
	f := &fakeSystem{}
	for _, tc := range []struct {
		f    audio.Format
		opt  *Options
		want error // nil means any
	}{
		{audio.Format{}, nil, nil},
		{audio.Format{SampleRate: 48000}, nil, nil},
		{audio.Format{SampleRate: -1, Channels: 2}, nil, nil},
		{audio.Format{SampleRate: MaxSampleRate + 1, Channels: 2}, nil, errors.ErrUnsupported},
		{audio.Format{SampleRate: 48000, Channels: MaxChannels + 1}, nil, errors.ErrUnsupported},
		{audio.Format{SampleRate: 48000, Channels: 2, Layout: audio.Mono}, nil, nil},
		{stereo, &Options{Name: "a\x00b"}, nil},
		{stereo, &Options{Device: "a\x00b"}, nil},
	} {
		if _, err := openWith(context.Background(), tc.f, tc.opt, f.open); err == nil || tc.want != nil && !errors.Is(err, tc.want) {
			t.Errorf("%+v %+v: %v", tc.f, tc.opt, err)
		}
	}
	if f.opens != 0 {
		t.Error("opened a device")
	}
	for lat, want := range map[time.Duration]int{0: 4800, -1: 480, 1: 480, time.Hour: 96000, 50 * time.Millisecond: 2400} {
		c, err := newConfig(stereo, &Options{Latency: lat})
		if err != nil || c.latency != want {
			t.Errorf("latency %v: %d frames, %v", lat, c.latency, err)
		}
	}
	s, err := openWith(context.Background(), stereo, nil, f.open)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if n, err := s.Write(make([]float32, 3)); n != 0 || err == nil {
		t.Errorf("half a frame: %d, %v", n, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := openWith(ctx, stereo, nil, f.open); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}

var stereo = audio.Format{SampleRate: 48000, Channels: 2, Layout: audio.Stereo}

// steps is a decoder of a ramp.
type steps struct {
	mu      sync.Mutex
	at, n   int
	errAt   map[int]error // given once, before that frame
	seekErr error
}

func (s *steps) Format() audio.Format { return mono1k }
func (s *steps) Length() int64        { return int64(s.n) }
func (s *steps) SeekFrame(f int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.seekErr == nil {
		s.at = int(f)
	}
	return s.seekErr
}
func (s *steps) ReadFloat32(p []float32) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.errAt[s.at]; err != nil {
		delete(s.errAt, s.at)
		return 0, err
	}
	n := 0
	for n < len(p) && s.at < s.n {
		p[n] = float32(s.at) / 65536
		n++
		s.at++
		if s.errAt[s.at] != nil {
			break
		}
	}
	if n == 0 {
		return 0, io.EOF
	}
	return n, nil
}

func playFake(t *testing.T, src audio.Source, opt *PlayOptions) (*Player, *fakeSystem) {
	t.Helper()
	f := &fakeSystem{}
	p, err := playWith(context.Background(), src, opt, f.open)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return p, f
}

// turn lets a device play until stop is closed.
func turn(d *fakeDevice) (stop func()) {
	ch := make(chan struct{})
	go func() {
		for {
			select {
			case <-ch:
				return
			case <-time.After(100 * time.Microsecond):
				// Only what is there: a test under load must not count as
				// a gap.
				d.mu.Lock()
				n := min(10, len(d.queue))
				d.mu.Unlock()
				if n > 0 {
					d.play(n)
				}
			}
		}
	}()
	return sync.OnceFunc(func() { close(ch) })
}

func ctx10(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func TestPlayerEnd(t *testing.T) {
	ends := make(chan error, 9)
	src := &steps{n: 730, errAt: map[int]error{300: audio.ErrDamaged}}
	p, f := playFake(t, src, &PlayOptions{OnEnd: func(err error) { ends <- err }})
	d := f.last()
	defer turn(d)()
	if err := p.Wait(ctx10(t)); err != nil {
		t.Fatal(err)
	}
	if err := <-ends; err != nil {
		t.Fatal(err)
	}
	if _, heard, on := d.snapshot(); !slices.Equal(heard, ramp(0, 730)) || on {
		t.Errorf("heard %d frames, or wrong ones; running %v", len(heard), on)
	}
	if p.Position() != 730 || p.Underruns() != 0 {
		t.Errorf("position %d, %d underruns", p.Position(), p.Underruns())
	}
	// Back from the end.
	if err := p.SeekFrame(700); err != nil {
		t.Fatal(err)
	}
	if err := p.Wait(ctx10(t)); err != nil {
		t.Fatal(err)
	}
	if err := <-ends; err != nil {
		t.Fatal(err)
	}
	if _, heard, _ := d.snapshot(); !slices.Equal(heard[730:], ramp(700, 30)) || p.Position() != 730 {
		t.Errorf("after the seek: heard %d more, position %d", len(heard)-730, p.Position())
	}
	// An error of the source ends it too, after what came before.
	boom := errors.New("boom")
	src.mu.Lock()
	src.errAt = map[int]error{20: boom}
	src.mu.Unlock()
	p.SeekFrame(0)
	if err := p.Wait(ctx10(t)); err != boom {
		t.Errorf("Wait: %v", err)
	}
	if err := <-ends; err != boom {
		t.Errorf("OnEnd: %v", err)
	}
	if p.Position() != 20 {
		t.Errorf("position %d at the error", p.Position())
	}
	p.Close()
	if err := p.SeekFrame(0); !errors.Is(err, ErrClosed) {
		t.Errorf("seek after Close: %v", err)
	}
}

func TestPlayerSeekDropsOldSound(t *testing.T) {
	// Whatever the moment, nothing old is heard behind a seek.
	src := &steps{n: 1 << 15}
	p, f := playFake(t, src, nil)
	d := f.last()
	defer turn(d)()
	for i := range 200 {
		to := 100 * (i%100 + 1)
		if err := p.SeekFrame(int64(to)); err != nil {
			t.Fatal(err)
		}
		d.mu.Lock()
		mark := len(d.heard)
		d.mu.Unlock()
		if i%3 == 0 {
			time.Sleep(200 * time.Microsecond)
			continue
		}
		eventually(t, "sound after the seek", func() bool { _, h, _ := d.snapshot(); return len(h) > mark })
		// The device may have played a little of the new sound before mark
		// was taken.
		if _, h, _ := d.snapshot(); h[mark]*65536 < float32(to) || h[mark]*65536 > float32(to)+200 {
			t.Fatalf("seek %d to %d: heard %v", i, to, h[mark]*65536)
		}
		// It plays on, for long if this test is kept waiting.
		pos := p.Position()
		_, h, _ := d.snapshot()
		if played := int64(len(h) - mark); pos < int64(to) || pos > int64(to)+played+200 {
			t.Fatalf("seek %d to %d: position %d, %d frames heard since", i, to, pos, played)
		}
	}
}

func TestPlayerPauseAndDo(t *testing.T) {
	src := &steps{n: 1 << 15}
	p, f := playFake(t, src, &PlayOptions{Paused: true})
	d := f.last()
	if _, _, on := d.snapshot(); on || !p.Paused() {
		t.Error("not paused")
	}
	p.Resume()
	eventually(t, "a start", func() bool { _, _, on := d.snapshot(); return on })
	d.play(30)
	if p.Position() != 30 {
		t.Errorf("position %d", p.Position())
	}
	// A Do that fails changes nothing.
	boom := errors.New("boom")
	if err := p.Do(func() error { return boom }); err != boom || p.Position() != 30 || d.flushes != 0 {
		t.Errorf("failed Do: %v, position %d", err, p.Position())
	}
	src.seekErr = audio.ErrNotSeekable
	if err := p.SeekFrame(5); !errors.Is(err, audio.ErrNotSeekable) || d.flushes != 0 {
		t.Errorf("failed seek: %v", err)
	}
	p.Pause()
	if err := p.Do(func() error { src.at = 5000; return nil }); err != nil {
		t.Fatal(err)
	}
	if p.Position() != 0 {
		t.Errorf("position %d after Do", p.Position())
	}
	eventually(t, "a full queue", func() bool { q, _, _ := d.snapshot(); return len(q) == 100 })
	if q, _, on := d.snapshot(); on || q[0] != 5000./65536 {
		t.Errorf("after Do: running %v, first %v", on, q[0]*65536)
	}

	// Wait: ctx, then Close.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := p.Wait(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("Wait: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- p.Wait(context.Background()) }()
	p.Close()
	if err := <-done; !errors.Is(err, ErrClosed) {
		t.Errorf("Wait on Close: %v", err)
	}
	if !d.closed {
		t.Error("the device is open")
	}
}

func TestPlayerFromOnEnd(t *testing.T) {
	// OnEnd may use the Player: once around again, then close.
	var p *Player
	ready := make(chan struct{})
	closed := make(chan struct{})
	n := 0
	p, f := playFake(t, &steps{n: 80}, &PlayOptions{OnEnd: func(err error) {
		<-ready
		if n++; n < 3 {
			p.SeekFrame(0)
			return
		}
		p.Close()
		close(closed)
	}})
	close(ready)
	d := f.last()
	defer turn(d)()
	select {
	case <-closed:
	case <-time.After(10 * time.Second):
		t.Fatal("stuck")
	}
	if _, h, _ := d.snapshot(); len(h) != 240 {
		t.Errorf("heard %d frames", len(h))
	}
}

func TestPlayerNoDecoder(t *testing.T) {
	p, _ := playFake(t, struct{ audio.Source }{&steps{n: 80}}, nil)
	if err := p.SeekFrame(0); !errors.Is(err, audio.ErrNotSeekable) {
		t.Errorf("seek: %v", err)
	}
}

func TestDeviceOrder(t *testing.T) {
	a, b, c := Device{ID: "a"}, Device{ID: "b"}, Device{ID: "c", Default: true}
	if d := sortDevices([]Device{a, b, c}); !slices.Equal(d, []Device{c, a, b}) {
		t.Errorf("%v", d)
	}
	if d := sortDevices([]Device{a, b}); !slices.Equal(d, []Device{a, b}) {
		t.Errorf("%v", d)
	}
}

// steady is a source without an end whose samples are all 1.
type steady struct{}

func (steady) Format() audio.Format { return mono1k }
func (steady) ReadFloat32(p []float32) (int, error) {
	for i := range p {
		p[i] = 1
	}
	return len(p), nil
}

// The volume set on a Player that starts paused holds from its first
// sample on.
func TestPlayerPausedVolume(t *testing.T) {
	p, f := playFake(t, steady{}, &PlayOptions{Paused: true})
	time.Sleep(10 * time.Millisecond) // time to do it wrong
	p.SetVolume(0.25)
	p.Resume()
	eventually(t, "full", func() bool { q, _, on := f.last().snapshot(); return on && len(q) == 100 })
	if q, _, _ := f.last().snapshot(); q[0] != 0.25 || q[99] != 0.25 {
		t.Errorf("starts at %v, then %v", q[0], q[99])
	}
}

// empty breaks the rule that a read gives samples or an error.
type empty struct{}

func (empty) Format() audio.Format                 { return mono1k }
func (empty) ReadFloat32(p []float32) (int, error) { return 0, nil }

func TestPlayerFailure(t *testing.T) {
	defer func(w []time.Duration) { reopenWaits = w }(reopenWaits)
	reopenWaits = []time.Duration{0}
	p, _ := playFake(t, empty{}, nil)
	for range 2 { // again after a Do
		if err := p.Wait(context.Background()); !errors.Is(err, io.ErrNoProgress) {
			t.Errorf("Wait: %v", err)
		}
		p.Do(func() error { return nil })
	}

	// A failed Player says so once.
	ends := make(chan error, 9)
	p, f := playFake(t, steady{}, &PlayOptions{OnEnd: func(err error) { ends <- err }})
	f.mu.Lock()
	f.fail = ErrNoDevice
	f.mu.Unlock()
	f.last().kill(errors.New("unplugged"))
	if err := <-ends; !errors.Is(err, ErrDeviceLost) {
		t.Errorf("OnEnd: %v", err)
	}
	if err := p.Do(func() error { return nil }); !errors.Is(err, ErrDeviceLost) {
		t.Errorf("Do: %v", err)
	}
	time.Sleep(10 * time.Millisecond)
	if len(ends) != 0 {
		t.Error("OnEnd called again")
	}
}
