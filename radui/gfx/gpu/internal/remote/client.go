//go:build linux || windows || (darwin && arm64)

package remote

import (
	"bufio"
	"errors"
	"fmt"
	"image"
	"io"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// Options say which card the helper opens.
type Options struct {
	// Software allows a program that stands for a card, for tests.
	Software bool
	// Name, if not empty, must be part of the card's name.
	Name string
	// Log gets the mistakes that the system's own checks find. They are
	// slow, so they are on only if Log isn't nil.
	Log func(string)

	// Had says, to the helper, that the app has had a card before.
	Had bool
}

// failed is what Failed reports.
var failed atomic.Bool

// Failed reports whether a helper has crashed or hung since the app started.
func Failed() bool { return failed.Load() }

// had is Options.Had.
var had atomic.Bool

// limits are how long the helper may take.
type limits struct {
	open    time.Duration // to open the card
	quiet   time.Duration // to say anything while it owes an answer
	drawing time.Duration // the same while only the card has something to do
	texture time.Duration // to make a texture, before device.ErrBusy: a window stands still
	program time.Duration // to make a program, before that is given up
	slot    time.Duration // for frames in flight to finish, before device.ErrBusy
}

var (
	// Windows takes a card away that doesn't answer for two seconds, and
	// calls a window that stands still for five hung.
	// A card that is busy with a game may take a while longer to draw.
	cardLimits     = limits{open: 60 * time.Second, quiet: 4 * time.Second, drawing: 10 * time.Second, texture: time.Second, program: 30 * time.Second, slot: 2 * time.Second}
	softwareLimits = limits{open: 60 * time.Second, quiet: 30 * time.Second, drawing: 30 * time.Second, texture: 10 * time.Second, program: 60 * time.Second, slot: 10 * time.Second}
)

// Device is a graphics card whose driver runs in a helper. It is a
// [device.Device].
type Device struct {
	proc *process
	info device.Info
	log  func(string)

	mu       sync.Mutex
	err      error         // why the device is lost
	lost     chan struct{} // closed then
	changed  chan struct{} // closed at the next answer; nil if nobody waits
	lim      limits
	numbers  uint32 // the last number of a texture or memory
	owed     []func(*Reader, error)
	sent     uint64    // frames submitted
	taken    uint64    // of them, those that the driver has
	drawn    uint64    // and those that the card is done with, as far as known
	asked    uint64    // the helper says at once when so many are
	last     time.Time // when the last one was submitted
	flying   []*frame
	free     []*frame
	restIn   time.Duration // restAfter, but for tests
	resting  *time.Timer   // until rest, or nil
	wakers   map[waker]func()
	programs map[uint32]*clientProgram // that aren't freed
	released bool
	// stuck means that somebody has waited in vain and the helper has said
	// nothing since. Nobody else then waits: a thread with many windows would
	// stand still for each of them.
	stuck bool

	// The watch for a helper that hangs, and for a card that does: other
	// answers say nothing about that.
	watching     bool
	timer        *time.Timer
	heard, drew  bool          // from the helper, and that a frame is drawn, since the last look
	quiet, still time.Duration // for so long not
	looked       time.Time

	outMu   sync.Mutex
	out     []byte // messages that haven't gone out yet
	writing bool   // write has others, which go first
	more    chan struct{}
}

var _ device.Device = (*Device)(nil)

// ErrStart is part of the error of Open when no helper could be started,
// which says nothing about the card or its driver: neither was touched.
var ErrStart = errors.New("the helper process can't be started")

// errClosed is why a device is lost that was closed.
var errClosed = errors.New("remote: the device is closed")

// Open starts a helper, which opens the card. Errors of the driver are an
// [Error]; others are [ErrStart] and [ErrEnded].
func Open(o Options) (*Device, error) {
	p, err := start(helloLimit)
	if err != nil {
		return nil, fmt.Errorf("remote: %w: %w", ErrStart, err)
	}
	d := &Device{proc: p, log: o.Log, lim: cardLimits, restIn: restAfter, lost: make(chan struct{}), wakers: map[waker]func(){}, programs: map[uint32]*clientProgram{}, more: make(chan struct{}, 1)}
	if o.Software {
		d.lim = softwareLimits
	}
	lim := d.lim
	d.lim.quiet, d.lim.drawing = lim.open, lim.open
	go d.write()
	go d.read()
	var b Body
	b.Bool(o.Software)
	b.Bool(o.Log != nil)
	b.Text(o.Name)
	b.Bool(had.Load())
	r, err := d.call(opOpen, b)
	if err != nil {
		d.Close()
		return nil, err
	}
	d.mu.Lock()
	d.info = device.Info{Name: r.Text(), Software: r.Bool(), MaxTexture: r.Int(), DualSource: r.Bool(), Missing: r.U32(), Programs: device.Language(r.U32())}
	copy(d.info.Card[:], r.take(len(d.info.Card)))
	d.lim = lim
	d.mu.Unlock()
	if r.Over {
		d.Close()
		return nil, fmt.Errorf("remote: %w: it says too little of the card", ErrEnded)
	}
	go func() {
		// The end of the pipe says it first, unless a program that the app
		// has started got hold of the other end.
		<-p.ended
		time.Sleep(endLimit)
		d.lose(d.proc.why(io.EOF))
	}()
	had.Store(true)
	return d, nil
}

func (d *Device) Info() device.Info { return d.info }

// Err returns why the device is lost, or nil.
func (d *Device) Err() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.err
}

// Lost returns a channel that is closed when the device is lost or closed.
func (d *Device) Lost() <-chan struct{} { return d.lost }

// post sends an order. It never waits. d.mu is held, so that orders go out
// in the order in which their numbers were given.
func (d *Device) post(op Op, body Body) {
	if d.err != nil {
		return
	}
	d.outMu.Lock()
	d.out = appendMessage(d.out, op, body)
	if !d.writing {
		// Most of the time the pipe has room, and no other thread has to wake.
		d.out = append(d.out[:0], d.out[tryWrite(d.proc.in, d.out):]...)
	}
	left := len(d.out) > 0
	d.outMu.Unlock()
	if left {
		select {
		case d.more <- struct{}{}:
		default:
		}
	}
}

// tell has the helper say it as soon as a frame is drawn. Otherwise the app
// learns of it with the answer to a later frame. d.mu is held.
func (d *Device) tell(frame uint64) {
	if d.drawn >= frame || d.asked >= frame {
		return
	}
	d.asked = frame
	var b Body
	b.U64(frame)
	d.post(opTell, b)
}

// ask sends an order that is answered. The function then gets the answer, on
// a goroutine that hears of nothing else until it returns. d.mu is held.
func (d *Device) ask(op Op, body Body, then func(*Reader, error)) {
	if len(d.owed) == 0 {
		d.quiet = 0 // until now it owed nothing
	}
	d.owed = append(d.owed, then)
	d.post(op, body)
	d.watch()
}

// call sends an order and waits for the answer. A device that is lost
// returns that error.
func (d *Device) call(op Op, body Body) (*Reader, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.callLocked(op, body, 0)
}

// callLocked is call for those who hold d.mu, which it lets go of while it
// waits. With a limit it returns [device.ErrBusy] when that is over; the
// order may be carried out later all the same.
func (d *Device) callLocked(op Op, body Body, limit time.Duration) (r *Reader, err error) {
	if d.err != nil {
		return nil, d.err
	}
	answered := false
	d.ask(op, body, func(answer *Reader, failed error) {
		d.mu.Lock()
		defer d.mu.Unlock()
		r, err, answered = answer, failed, true
		d.change()
	})
	wait := d.await
	if limit > 0 {
		wait = d.patient
	}
	ok := wait(func() bool { return answered }, limit)
	if d.err != nil {
		return nil, d.err
	}
	if !ok {
		return nil, device.ErrBusy
	}
	return r, err
}

// callTexture sends an order that makes textures, and waits.
func (d *Device) callTexture(op Op, body Body, ts ...*texture) error {
	if d.stuck && d.err == nil {
		return device.ErrBusy // the helper hasn't heard of them
	}
	_, err := d.callLocked(op, body, d.lim.texture)
	if errors.Is(err, device.ErrBusy) {
		for _, t := range ts {
			t.free() // when it is there
		}
	}
	return err
}

// change wakes those that wait for something. d.mu is held.
func (d *Device) change() {
	if d.changed != nil {
		close(d.changed)
		d.changed = nil
	}
}

// await waits until ok returns true, the device is lost or the time is up,
// and reports whether ok does. Without a timeout the watch for a hung helper
// ends it. d.mu is held, but not while it waits.
func (d *Device) await(ok func() bool, timeout time.Duration) bool {
	var late <-chan time.Time
	for !ok() && d.err == nil {
		if timeout > 0 && late == nil {
			t := time.NewTimer(timeout)
			defer t.Stop()
			late = t.C
		}
		if d.changed == nil {
			d.changed = make(chan struct{})
		}
		c := d.changed
		d.mu.Unlock()
		over := false
		select {
		case <-c:
		case <-late:
			over = true
		}
		d.mu.Lock()
		if over {
			break
		}
	}
	return ok()
}

// patient is await for long waits: nobody waits for a helper that is stuck.
func (d *Device) patient(ok func() bool, timeout time.Duration) bool {
	if d.stuck {
		return ok()
	}
	yes := d.await(ok, timeout)
	d.stuck = !yes && timeout > 0
	return yes
}

// write sends the messages that post couldn't. It is a goroutine of its own
// because a pipe takes no more when the helper hangs.
func (d *Device) write() {
	var b []byte
	for range d.more {
		d.outMu.Lock()
		if len(d.out) == 0 {
			d.outMu.Unlock()
			continue
		}
		b, d.out = d.out, b[:0]
		d.writing = true
		d.outMu.Unlock()
		if _, err := d.proc.in.Write(b); err != nil {
			return // read finds out why
		}
		d.outMu.Lock()
		d.writing = false
		d.outMu.Unlock()
		if cap(b) > 1<<20 {
			b = nil
		}
	}
}

// read takes what the helper says, until it ends.
func (d *Device) read() {
	in := bufio.NewReaderSize(d.proc.out, 4<<10)
	for {
		op, body, err := readMessage(in, maxSaid)
		if err != nil {
			d.proc.kill()
			d.lose(d.proc.why(err))
		} else if err = d.hear(op, &Reader{b: body}); err != nil { // it has lost its mind
			d.fail(fmt.Errorf("remote: %w: %w", ErrEnded, err))
		}
		if err != nil {
			_ = d.proc.out.Close()
			return
		}
	}
}

func (d *Device) hear(op Op, r *Reader) error {
	if op == sayLog {
		if d.log != nil {
			d.log(r.Text())
		}
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.err != nil {
		return nil
	}
	d.heard, d.stuck = true, false
	switch op {
	case sayAnswer:
		if len(d.owed) == 0 {
			return errors.New("an answer to nothing")
		}
		then := d.owed[0]
		d.owed[0] = nil
		if d.owed = d.owed[1:]; len(d.owed) == 0 {
			d.owed = nil
		}
		err := r.Err()
		d.mu.Unlock()
		then(r, err)
		d.mu.Lock()
	case sayDrawn:
		if err := d.gotDrawn(r.U64()); err != nil {
			return err
		}
		d.change()
		if d.drawn == d.sent && len(d.owed) == 0 {
			d.quiet = 0
			if d.watching && d.timer.Stop() {
				d.watching = false
			}
		}
	case sayProgram:
		d.programMade(r)
	case sayLost:
		err := r.Err()
		if err == nil || r.Over {
			return errors.New("the card is lost, but not why")
		}
		go d.fail(err)
	default:
		return fmt.Errorf("what does %d mean", op)
	}
	return nil
}

// gotDrawn takes note that the card has drawn the first n frames. d.mu is
// held.
func (d *Device) gotDrawn(n uint64) error {
	if n > d.sent {
		return errors.New("a frame that nobody sent is drawn")
	}
	if n <= d.drawn {
		return nil
	}
	done := d.flying[:n-d.drawn]
	for _, f := range done {
		f.recycle()
	}
	d.flying = slices.Delete(d.flying, 0, len(done))
	d.drawn, d.drew = n, true
	for k, wake := range d.wakers {
		if k.frame <= n {
			delete(d.wakers, k)
			go wake()
		}
	}
	return nil
}

// fail notes that the device is lost, unless it was before, and ends the
// helper.
func (d *Device) fail(err error) {
	d.lose(err) // first, or read finds that it was killed
	d.proc.kill()
}

func (d *Device) lose(err error) {
	d.mu.Lock()
	if d.err != nil {
		d.mu.Unlock()
		return
	}
	d.err = err
	if errors.Is(err, ErrEnded) && !d.proc.dismissed.Load() {
		failed.Store(true)
	}
	close(d.lost)
	owed, wakers := d.owed, d.wakers
	d.owed, d.wakers = nil, map[waker]func(){}
	for _, f := range d.flying {
		f.recycle()
	}
	d.flying = nil
	for _, p := range d.programs {
		p.finish(err)
	}
	d.change()
	d.mu.Unlock()
	for _, then := range owed {
		then(nil, err)
	}
	for _, wake := range wakers {
		go wake()
	}
}

// watch starts looking whether the helper still answers. d.mu is held.
func (d *Device) watch() {
	if d.watching || d.err != nil {
		return
	}
	d.watching, d.heard, d.drew, d.quiet, d.still, d.looked = true, false, false, 0, 0, time.Now()
	d.timer = time.AfterFunc(d.pause(), d.look)
}

func (d *Device) pause() time.Duration { return min(d.lim.quiet/8, 250*time.Millisecond) }

// look ends a helper that owes an answer and has said nothing for too long.
// Only the time in which the app ran as well counts: if the computer slept,
// or is too busy for anything, a look comes late.
func (d *Device) look() {
	d.mu.Lock()
	pause := d.pause()
	if d.err != nil || len(d.owed) == 0 && d.drawn == d.sent {
		d.watching = false
		d.mu.Unlock()
		return
	}
	since := min(time.Since(d.looked), 2*pause)
	d.quiet, d.still, d.looked = d.quiet+since, d.still+since, time.Now()
	if d.heard {
		d.quiet = 0
	}
	if d.drew || d.drawn == d.sent {
		d.still = 0
	}
	d.heard, d.drew = false, false
	quiet, still := d.quiet, d.still
	hung := len(d.owed) > 0 && quiet >= d.lim.quiet
	idle := still >= d.lim.drawing
	if time.Since(d.last) > pause/4 {
		d.tell(d.sent) // no other frame may follow that would do it
	}
	if !hung && !idle {
		d.timer.Reset(pause)
	}
	d.mu.Unlock()
	switch {
	case hung:
		d.fail(fmt.Errorf("remote: %w: it hadn't answered for %v", ErrEnded, quiet.Round(100*time.Millisecond)))
	case idle:
		d.fail(fmt.Errorf("remote: %w: the card hadn't drawn anything for %v", ErrEnded, still.Round(100*time.Millisecond)))
	}
}

// NewTexture makes a texture.
func (d *Device) NewTexture(f device.Format, w, h int, target bool) (device.Texture, error) {
	if w <= 0 || h <= 0 || w > d.info.MaxTexture || h > d.info.MaxTexture || !d.info.Has(f) {
		return nil, fmt.Errorf("remote: a texture of %d x %d", w, h)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	t := d.newTexture(f, image.Pt(w, h), target)
	var b Body
	b.U32(t.id, uint32(f))
	b.Int(w, h)
	b.Bool(target)
	if err := d.callTexture(opTexture, b, t); err != nil {
		return nil, err
	}
	return t, nil
}

// Prepare has the helper make what drawing on targets of a format needs, which
// the first frame would wait for otherwise. Other goroutines can draw
// meanwhile.
func (d *Device) Prepare(f device.Format) error {
	for n, more := 0, true; more; n++ {
		var b Body
		b.U32(uint32(f))
		b.Int(n)
		r, err := d.call(opPrepare, b)
		if err != nil {
			return err
		}
		more = r.Bool()
	}
	return nil
}

// newTexture returns the client's part of a texture. d.mu is held.
func (d *Device) newTexture(f device.Format, size image.Point, target bool) *texture {
	d.numbers++
	return &texture{d: d, id: d.numbers, size: size, format: f, target: target}
}

// newBlock makes memory that both processes have. d.mu isn't held.
func (d *Device) newBlock(n int) (*block, error) {
	m, err := newMemory(n)
	if err != nil {
		return nil, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.numbers++
	x := &block{id: d.numbers, mem: m}
	if d.err != nil {
		return x, nil // nobody will read it
	}
	token, err := d.pass(m.handle())
	if err != nil {
		m.close()
		return nil, err
	}
	var b Body
	b.U32(x.id)
	b.U64(uint64(len(m.bytes())))
	b.U64(token)
	d.post(opMemory, b)
	return x, nil
}

// pass hands h to the helper. d.mu is held, but not while it finds out why
// that failed: the link can know before read does that the helper has ended.
func (d *Device) pass(h handle) (uint64, error) {
	token, err := d.proc.link.pass(h)
	if err != nil {
		if d.await(func() bool { return d.err != nil }, 200*time.Millisecond) {
			return 0, d.err
		}
		return 0, fmt.Errorf("remote: a handle for the helper: %w", err)
	}
	return token, nil
}

// freeBlock gives memory back that no frame in flight uses. d.mu is held.
func (d *Device) freeBlock(x *block) {
	if x == nil {
		return
	}
	var b Body
	b.U32(x.id)
	d.post(opForget, b)
	x.mem.close()
}

// With so many frames in line Ready says that the next has to wait. Several
// callers can ask at once and then all get one, so NewFrame waits only when
// there are some more. The driver's own limits are no lower.
const (
	maxFlying = 8
	extra     = 4
)

// NewFrame returns an empty frame. If the card is behind it waits for a
// frame to finish, and returns [device.ErrBusy] when that takes too long.
func (d *Device) NewFrame() (*device.Frame, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.sent >= maxFlying+extra {
		d.tell(d.sent - (maxFlying + extra) + 1)
	}
	ok := d.patient(func() bool { return len(d.flying) < maxFlying+extra }, d.lim.slot)
	if d.err != nil {
		return nil, d.err
	}
	if !ok {
		return nil, device.ErrBusy
	}
	var f *frame
	if n := len(d.free) - 1; n >= 0 {
		f, d.free = d.free[n], d.free[:n]
	} else {
		f = &frame{d: d, f: &device.Frame{}}
		f.f.Private = f
		for i, s := range streams(f.f) {
			s.Grow = func(n int) []byte { return f.grow(i, n) }
		}
	}
	f.taken = true
	return f.f, nil
}

// own returns the client's part of a frame that the caller has.
func (d *Device) own(df *device.Frame) (*frame, error) {
	if f, ok := df.Private.(*frame); ok && f.d == d && f.taken {
		return f, nil
	}
	return nil, errors.New("remote: the frame isn't one from NewFrame, or was submitted or dropped before")
}

// Drop gives a frame back that isn't submitted.
func (d *Device) Drop(df *device.Frame) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if f, err := d.own(df); err == nil {
		f.recycle()
	}
}

// Submit sends a frame off, without waiting for the driver. If that refuses
// the frame, the device is lost.
func (d *Device) Submit(df *device.Frame) (device.Ticket, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	f, err := d.own(df)
	if err != nil {
		return nil, err
	}
	if err = d.err; err == nil {
		err = f.err
	}
	if err == nil {
		err = df.Check(d.known, d.usable, maxStream)
	}
	if err != nil {
		f.recycle()
		return nil, err
	}
	var b Body
	f.encode(&b)
	f.taken = false
	d.flying = append(d.flying, f)
	d.sent++
	d.last = time.Now()
	d.ask(opFrame, b, d.frameTaken)
	return &ticket{d, d.sent}, nil
}

// frameTaken gets the answer to a frame.
func (d *Device) frameTaken(r *Reader, err error) {
	if err != nil {
		d.fail(err)
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.err != nil {
		return
	}
	d.taken++
	err = d.gotDrawn(r.U64())
	d.gotTimes(r)
	// If the card is behind, the frame that somebody will wait for can be
	// any but the newest.
	d.tell(d.taken - 1)
	d.change()
	if err != nil {
		go d.fail(fmt.Errorf("remote: %w: %w", ErrEnded, err))
	}
}

// known is for device.Frame.Check. d.mu is held.
func (d *Device) known(t device.Texture) (target bool, err error) {
	if x, ok := t.(*texture); ok && x.d == d && !x.freed {
		return x.target, nil
	}
	return false, errors.New("remote: a texture that is missing, freed or another device's")
}

// waker is one who waits for a frame.
type waker struct {
	frame  uint64
	caller any
}

// Idle reports whether the card has drawn all frames. The helper itself says
// when it failed.
func (d *Device) Idle() (bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.tell(d.sent)
	return d.drawn == d.sent, d.err
}

// Ready reports whether NewFrame would return without waiting for the
// card. If it wouldn't and wake isn't nil, wake is called once from
// another goroutine when it is time to ask again. A later call by the same
// caller, which can be of any comparable type, replaces the function.
func (d *Device) Ready(caller any, wake func()) (bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.reached(d.sent-min(d.sent, maxFlying-1), caller, wake)
}

// Drawn reports whether the card has drawn the frame that t stands for. If
// it hasn't, wake is called as by Ready.
func (d *Device) Drawn(t device.Ticket, caller any, wake func()) (bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.reached(t.(*ticket).frame, caller, wake)
}

func (d *Device) reached(frame uint64, caller any, wake func()) (bool, error) {
	if d.err != nil {
		return false, d.err
	}
	if d.drawn >= frame {
		return true, nil
	}
	if wake != nil {
		d.wakers[waker{frame, caller}] = wake
	}
	d.tell(frame)
	return false, nil
}

// Taken waits until the driver has the frame that t stands for. It returns
// [device.ErrBusy] if that takes longer than the timeout.
func (d *Device) Taken(t device.Ticket, timeout time.Duration) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	ok := d.patient(func() bool { return d.taken >= t.(*ticket).frame }, timeout)
	if d.err != nil {
		return d.err
	}
	if !ok {
		return device.ErrBusy
	}
	return nil
}

// ticket is a [device.Ticket]: the number of a frame.
type ticket struct {
	d     *Device
	frame uint64
}

// done is called with d.mu held.
func (t *ticket) done() bool {
	t.d.tell(t.frame)
	return t.d.drawn >= t.frame || t.d.err != nil
}

func (t *ticket) Done() bool {
	t.d.mu.Lock()
	defer t.d.mu.Unlock()
	return t.done()
}

func (t *ticket) Wait(timeout time.Duration) bool {
	t.d.mu.Lock()
	defer t.d.mu.Unlock()
	if timeout <= 0 {
		return t.done()
	}
	return t.d.await(t.done, timeout)
}

// Read copies a part of a texture.
func (d *Device) Read(t device.Texture, r image.Rectangle, pix []byte, stride int) error {
	d.mu.Lock()
	_, err := d.known(t)
	if d.err != nil {
		err = d.err
	}
	d.mu.Unlock()
	if err != nil {
		return err
	}
	row := r.Dx() * t.Format().Size()
	if r.Empty() || !r.In(image.Rectangle{Max: t.Size()}) || stride < row || len(pix) < row || (len(pix)-row)/stride < r.Dy()-1 {
		return fmt.Errorf("remote: a read of %v into %d bytes with a stride of %d", r, len(pix), stride)
	}
	x, err := d.newBlock(row * r.Dy())
	if err != nil {
		return err
	}
	var b Body
	b.U32(number(t), x.id)
	b.Rect(r)
	if _, err = d.call(opRead, b); err == nil {
		from := x.mem.bytes()
		for y := range r.Dy() {
			copy(pix[y*stride:][:row], from[y*row:])
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.freeBlock(x)
	return err
}

// Lose makes the device lost, as when the driver fails. It is for tests.
func (d *Device) Lose(err error) { d.fail(err) }

// Kill ends the helper in the middle of whatever it does. It is for tests.
func (d *Device) Kill() { d.proc.kill() }

// Close ends the helper. Frames that the card hasn't drawn yet count as
// done.
func (d *Device) Close() {
	d.mu.Lock()
	if d.released {
		d.mu.Unlock()
		return
	}
	d.released = true
	d.mu.Unlock()
	d.lose(errClosed)
	d.proc.stop() // the helper ends by itself when nothing more can come
	d.proc.wait(endLimit)
	d.proc.kill()
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.resting != nil {
		d.resting.Stop()
	}
	for _, f := range d.free {
		f.release()
	}
	d.free = nil
	close(d.more)
}
