package airplay

import (
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/auth/homekit"
)

const (
	// DefaultDelay is the time from the first Write until it is heard.
	DefaultDelay = 300 * time.Millisecond
	// MinDelay and MaxDelay are the limits of Options.Delay.
	MinDelay = 100 * time.Millisecond
	MaxDelay = 2 * time.Second

	// DefaultBuffer is how much sound is sent ahead of being heard.
	DefaultBuffer = 8 * time.Second
	// MaxBuffer is the limit of Options.Buffer.
	MaxBuffer = time.Minute

	// realtimeAhead is the most that goes ahead to speakers with a
	// realtime stream. They hold 2 s.
	realtimeAhead = 1500 * time.Millisecond
	// maxMargin is when a packet that isn't there yet is given up, before it
	// should be heard.
	maxMargin = 100 * time.Millisecond
	// liveSlack is how much more than Delay live sound may get behind, as
	// programs write it in pieces.
	liveSlack = 100 * time.Millisecond

	tick = 4 * time.Millisecond // half a packet
)

// StreamKind chooses between AirPlay 2's kinds of stream.
type StreamKind int

const (
	// AutoStream is a buffered stream for Apple's speakers that take it, if
	// the sound isn't live, and else a realtime one.
	AutoStream StreamKind = iota
	// RealtimeStream is always a realtime stream.
	RealtimeStream
	// BufferedStream is a buffered stream for every speaker that takes it,
	// also for live sound and other makers' speakers, which may play nothing.
	// Shairport Sync always gets a realtime one.
	BufferedStream
)

// Options are for NewSender. Nil means all defaults.
type Options struct {
	// Name is what speakers show as the sender. Empty means "AirPlay".
	Name string

	// Delay is the time from the first Write, from Resume, and with Live
	// from every Write, until it is heard. Zero means DefaultDelay, and what
	// is outside MinDelay to MaxDelay is brought there.
	Delay time.Duration

	// Buffer is how much sound Write takes ahead of what is heard. Zero
	// means DefaultBuffer; it is at least Delay and at most MaxBuffer. Each
	// second takes 180 kB of memory. It has no use with Live.
	Buffer time.Duration

	// Live is for sound that is made as it is heard: Write never waits.
	Live bool

	// Stream is for finding faults. Zero means AutoStream.
	Stream StreamKind

	// ClockPorts returns UDP ports 319 and 320, opened on all addresses. It
	// is called when the first speaker needs them, and the Sender closes
	// them. Nil means that the Sender opens them itself, which Linux allows
	// only programs with cap_net_bind_service.
	ClockPorts func() (event, general *net.UDPConn, err error)

	// OnLost is called, from a goroutine of its own, when a connected
	// speaker stops answering or won't play. It is closed by then.
	OnLost func(sp *Speaker, err error)

	// Trace gets a line for each step of connecting, for finding faults. It
	// is called from several goroutines. The lines name devices and
	// addresses.
	Trace func(format string, args ...any)
}

// Sender sends one stream of sound to any number of speakers. The sound goes
// on in time whether speakers are connected or not, and one that connects
// joins in. Its methods are safe for concurrent use.
type Sender struct {
	id     *homekit.Identity
	opt    Options
	clk    *clock
	margin time.Duration

	mu     sync.Mutex
	cond   *sync.Cond // room in the ring, all heard, or closed
	closed bool

	// The sound is cut into packets, which are counted from 0. ring holds
	// those from head, the one that is heard now, up to tail.
	ring       [][alacBytes]byte
	head, tail int64
	part       []byte // of packet tail
	squeeze    squeezer
	ep         epoch
	paused     bool
	flushed    int64 // tail at the last Flush

	speakers map[*Speaker]struct{}

	clockMu sync.Mutex
	ptp     *ptpClock // nil until a speaker needs it

	done chan struct{}
	idle group
}

// epoch is a time without a gap. Time is cut into slots as long as a packet.
// While playing, packet first is heard in slot slot, and so on.
type epoch struct {
	id          int64 // counts all changes
	cuts        int64 // counts those after which sound that was sent is not heard
	flushes     int64 // counts those after which it never is
	playing     bool
	first, slot int64
	next        int64 // the packet to go on with; not in use while playing
}

// slotStart is when a slot begins, by the Sender's clock.
func slotStart(n int64) time.Duration {
	return time.Duration(n/SampleRate)*packetFrames*time.Second +
		time.Duration(n%SampleRate*packetFrames*int64(time.Second)/SampleRate)
}

// slotAt is the slot at a time.
func slotAt(t time.Duration) int64 {
	n := int64(float64(t) * (float64(SampleRate) / packetFrames / float64(time.Second)))
	for slotStart(n) > t {
		n--
	}
	for slotStart(n+1) <= t {
		n++
	}
	return n
}

// slotOf is where packet n is heard.
func (e *epoch) slotOf(n int64) int64 { return e.slot + n - e.first }

// packetIn is the packet that is heard in slot k.
func (e *epoch) packetIn(k int64) int64 { return e.first + k - e.slot }

// NewSender starts a Sender. The id is from NewIdentity. Close it in the end.
func NewSender(id *homekit.Identity, opt *Options) *Sender {
	s := &Sender{id: id, clk: newClock(), speakers: map[*Speaker]struct{}{}, done: make(chan struct{})}
	s.cond = sync.NewCond(&s.mu)
	if opt != nil {
		s.opt = *opt
	}
	o := &s.opt
	if o.Name == "" {
		o.Name = "AirPlay"
	}
	if o.ClockPorts == nil {
		o.ClockPorts = openClockPorts
	}
	if o.Delay == 0 {
		o.Delay = DefaultDelay
	}
	o.Delay = min(max(o.Delay, MinDelay), MaxDelay)
	if o.Buffer == 0 {
		o.Buffer = DefaultBuffer
	}
	if o.Live {
		o.Buffer = 0
	}
	o.Buffer = min(max(o.Buffer, o.Delay+liveSlack), MaxBuffer)
	s.margin = min(maxMargin, o.Delay/2)
	s.ring = make([][alacBytes]byte, slotAt(o.Buffer)+4)
	s.part = make([]byte, 0, packetBytes+frameBytes)
	s.idle.Go(s.run)
	return s
}

func openClockPorts() (event, general *net.UDPConn, err error) {
	if event, err = net.ListenUDP("udp", &net.UDPAddr{Port: ptpEvent}); err != nil {
		return nil, nil, err
	}
	if general, err = net.ListenUDP("udp", &net.UDPAddr{Port: ptpGeneral}); err != nil {
		_ = event.Close()
		return nil, nil, err
	}
	return event, general, nil
}

// clockPTP is the clock for PTP. It fails if its ports can't be opened.
func (s *Sender) clockPTP() (*ptpClock, error) {
	s.clockMu.Lock()
	defer s.clockMu.Unlock()
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return nil, ErrClosed // Close has been here, or waits for clockMu
	}
	if s.ptp == nil {
		event, general, err := s.opt.ClockPorts()
		if err != nil {
			return nil, err
		}
		s.ptp = newPTPClock(ptpID(s.id.ID), s.clk, s.askAll, s.trace, event, general)
	}
	return s.ptp, nil
}

// Write adds sound: 16 bit little-endian, left and right in turn. When
// Options.Buffer of it is ahead, or while the Sender is paused and has that
// much, it waits for room. With Options.Live it never waits: what comes while
// the Sender is paused, or much faster than it is heard, is dropped. It keeps
// nothing of p. The error is ErrClosed after Close.
//
// The last packet may be incomplete, and is heard only with more sound or a
// Drain, or when the speakers run out of sound.
func (s *Sender) Write(p []byte) (n int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for flushes := s.ep.flushes; ; {
		if s.closed {
			return n, ErrClosed
		}
		if s.ep.flushes != flushes {
			return n + len(p), nil // the rest is flushed too
		}
		if s.opt.Live && s.paused {
			return n + len(p), nil
		}
		if len(p) == 0 {
			return n, nil
		}
		want := s.squeeze.want()
		if len(s.part)+len(p) < want {
			s.part = append(s.part, p...)
			return n + len(p), nil
		}
		if s.tail-s.head >= int64(len(s.ring)) && !s.opt.Live {
			s.cond.Wait() // with a full ring, part has no packet yet
			continue
		}
		more := max(want-len(s.part), 0)
		s.part = append(s.part, p[:more]...)
		p, n = p[more:], n+more
		if s.opt.Live && !s.liveRoomLocked() {
			s.part = s.part[:0]
			continue
		}
		s.packetLocked()
	}
}

// liveRoomLocked reports whether live sound is not too far behind yet, and
// notes how far.
func (s *Sender) liveRoomLocked() bool {
	if s.tail-s.head >= int64(len(s.ring)) {
		return false
	}
	if !s.ep.playing {
		s.squeeze = squeezer{}
		return true
	}
	ahead := slotStart(s.ep.slotOf(s.tail)) - s.clk.now()
	if ahead > s.opt.Delay+liveSlack {
		return false
	}
	s.squeeze.note(ahead)
	return true
}

// packetLocked makes a packet of part, and starts to play if that waited for
// sound.
func (s *Sender) packetLocked() {
	pcm := s.part
	if len(pcm) != packetBytes {
		pcm = stretch(pcm)
	}
	alacEncode(&s.ring[s.tail%int64(len(s.ring))], pcm)
	s.part = s.part[:0]
	s.tail++
	s.startLocked()
	for sp := range s.speakers {
		sp.wakeUp()
	}
}

// padLocked makes a packet of what part has, with silence after it.
func (s *Sender) padLocked() {
	if len(s.part) >= frameBytes && s.tail-s.head < int64(len(s.ring)) {
		n := len(s.part) &^ (frameBytes - 1)
		s.part = append(s.part[:n], make([]byte, max(packetBytes-n, 0))...)
		s.packetLocked()
	}
}

// startLocked plays on if there is something to play.
func (s *Sender) startLocked() {
	if s.ep.playing || s.paused || s.closed || s.tail <= s.ep.next {
		return
	}
	s.ep.playing = true
	s.ep.first = s.ep.next
	// Some slots more, as realtime streams have their silence for the
	// first ones on its way.
	s.ep.slot = slotAt(s.clk.now()+s.opt.Delay) + 3
	s.changedLocked()
}

// stopLocked ends the epoch. Playing will go on with packet next.
func (s *Sender) stopLocked(next int64, cut bool) {
	s.ep.playing, s.ep.next = false, next
	if cut {
		s.ep.cuts++
		s.ep.first, s.ep.slot = next, slotAt(s.clk.now())
	}
	s.changedLocked()
}

func (s *Sender) changedLocked() {
	s.ep.id++
	for sp := range s.speakers {
		sp.ask()
		sp.wakeUp()
	}
	s.cond.Broadcast()
}

// heardLocked is the packet that is heard now, or the next one if none is.
func (s *Sender) heardLocked(now time.Duration) int64 {
	if s.paused {
		return s.ep.next
	}
	n := s.ep.packetIn(slotAt(now))
	if !s.ep.playing && n >= s.ep.next {
		return s.ep.next // the epoch is over, and all of it was heard
	}
	return min(max(n, s.ep.first), s.tail)
}

// Pause makes the speakers silent at once. What was written and not heard yet
// is kept for Resume, except with Options.Live. It does not wait for the
// speakers.
func (s *Sender) Pause() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.paused || s.closed {
		return
	}
	next := s.heardLocked(s.clk.now())
	if s.opt.Live {
		next, s.part = s.tail, s.part[:0]
	}
	s.head = next
	s.paused = true
	s.stopLocked(next, true)
}

// Resume goes on where Pause stopped, after Options.Delay.
func (s *Sender) Resume() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.paused {
		s.paused = false
		s.startLocked()
	}
}

// Paused reports whether the Sender is paused.
func (s *Sender) Paused() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.paused
}

// Flush throws away all that was written and not heard yet, for a jump to
// another place: the speakers go silent at once, and what is written next is
// heard after Options.Delay, or after Resume if the Sender is paused. A Write
// that waits for room returns, with the rest of its sound thrown away too.
func (s *Sender) Flush() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.part = s.part[:0]
	s.head, s.flushed = s.tail, s.tail
	s.ep.flushes++
	s.stopLocked(s.tail, true)
}

// Position is the number of the frame that is heard now, counted from 0 at
// the start and again at each Flush. It stands still while nothing is
// heard. The speakers' own delay is in it, as far as they keep to the time.
func (s *Sender) Position() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.clk.now()
	n := s.heardLocked(now)
	pos := (n - s.flushed) * packetFrames
	if k := slotAt(now); s.ep.id > 0 && !s.paused && n < s.tail && s.ep.packetIn(k) == n {
		pos += int64(now-slotStart(k)) * SampleRate / int64(time.Second)
	}
	return pos
}

// Drain waits until all that was written has been heard, which is never while
// the Sender is paused. The error is ErrClosed or that of ctx.
func (s *Sender) Drain(ctx context.Context) error {
	stop := context.AfterFunc(ctx, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.cond.Broadcast()
	})
	defer stop()
	s.mu.Lock()
	defer s.mu.Unlock()
	for {
		switch {
		case s.closed:
			return ErrClosed
		case ctx.Err() != nil:
			return fmt.Errorf("airplay: %w", ctx.Err())
		}
		s.padLocked()
		if len(s.part) < frameBytes && s.heardLocked(s.clk.now()) >= s.tail {
			return nil
		}
		s.cond.Wait()
	}
}

// Speakers returns the connected speakers, in no order.
func (s *Sender) Speakers() []*Speaker {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []*Speaker
	for sp := range s.speakers {
		out = append(out, sp)
	}
	return out
}

// Close stops all speakers at once. It takes up to 2 s if one does not
// answer. It always returns nil.
func (s *Sender) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.cond.Broadcast()
	s.mu.Unlock()
	var wg group
	for _, sp := range s.Speakers() {
		wg.Go(func() { sp.close() })
	}
	wg.Wait()
	s.clockMu.Lock()
	if s.ptp != nil {
		s.ptp.close()
		s.ptp = nil
	}
	s.clockMu.Unlock()
	close(s.done)
	s.idle.Wait()
	return nil
}

// run moves head on, and ends the epoch when there is no more sound.
func (s *Sender) run() {
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		select {
		case <-s.done:
			return
		case <-t.C:
		}
		s.mu.Lock()
		now := s.clk.now()
		if h := s.heardLocked(now); h > s.head || h == s.tail {
			s.head = h
			s.cond.Broadcast()
		}
		if s.ep.playing && slotStart(s.ep.slotOf(s.tail))-now < s.margin {
			if len(s.part) >= frameBytes {
				s.padLocked()
			} else {
				s.stopLocked(s.tail, false)
			}
		}
		s.mu.Unlock()
	}
}

// ConnectOptions are for Connect. Nil means a speaker without a PIN that
// starts silent.
type ConnectOptions struct {
	// Peer is from Pairing.Finish. Nil is for a speaker that was never
	// paired.
	Peer *homekit.Peer
	// Volume is what the speaker starts with, from 0, silence, to 1. AirPlay
	// speakers can be much louder than a computer.
	Volume float64
}

// Connect connects d and has it play along. The errors match ErrPairing when
// d wants a PIN first, ErrRefused, ErrUnreachable, ErrBlocked, ErrClockPorts,
// ErrProtocol or ErrClosed. Give ctx a deadline of 10 s or more.
func (s *Sender) Connect(ctx context.Context, d Device, opt *ConnectOptions) (*Speaker, error) {
	var o ConnectOptions
	if opt != nil {
		o = *opt
	}
	sp, err := connect(ctx, s, d, o.Peer, o.Volume)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		sp.hangUp()
		return nil, ErrClosed
	}
	s.speakers[sp] = struct{}{}
	sp.start() // before a Close can find it
	s.mu.Unlock()
	return sp, nil
}

// askAll has the speakers look at the clock and the epoch again.
func (s *Sender) askAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for sp := range s.speakers {
		sp.ask()
	}
}

func (s *Sender) trace(format string, args ...any) {
	if s.opt.Trace != nil {
		s.opt.Trace(format, args...)
	}
}

func (s *Sender) remove(sp *Speaker) {
	s.mu.Lock()
	delete(s.speakers, sp)
	s.mu.Unlock()
}

// squeezer keeps live sound at the same distance from its being heard,
// although the clock of its source runs a little fast or slow: some packets
// are made of a frame more or less than they have.
type squeezer struct {
	n     int     // packets seen
	ahead float64 // on average, in ns
	aim   float64 // what that was in the beginning
}

const (
	squeezeAim   = 250  // packets, 2 s
	squeezeOver  = 1250 // packets, 10 s
	squeezeEvery = 8    // packets: 355 millionths
	squeezeFrom  = float64(2 * time.Millisecond)
)

func (q *squeezer) note(ahead time.Duration) {
	q.n++
	q.ahead += (float64(ahead) - q.ahead) / float64(min(q.n, squeezeOver))
	if q.n == squeezeAim {
		q.aim = q.ahead
	}
}

// want is how many bytes the next packet is made of.
func (q *squeezer) want() int {
	if q.n > squeezeAim && q.n%squeezeEvery == 0 {
		switch d := q.ahead - q.aim; {
		case d > squeezeFrom:
			return packetBytes + frameBytes
		case d < -squeezeFrom:
			return packetBytes - frameBytes
		}
	}
	return packetBytes
}

// stretch makes a packet of a little more or less sound.
func stretch(pcm []byte) []byte {
	out := make([]byte, packetBytes)
	n := len(pcm) / frameBytes
	for i := range packetFrames {
		at := i * (n - 1)
		j, f := at/(packetFrames-1), at%(packetFrames-1)
		for c := range Channels {
			a := int(int16(binary.LittleEndian.Uint16(pcm[j*frameBytes+2*c:])))
			if f > 0 {
				b := int(int16(binary.LittleEndian.Uint16(pcm[(j+1)*frameBytes+2*c:])))
				a += (b - a) * f / (packetFrames - 1)
			}
			binary.LittleEndian.PutUint16(out[i*frameBytes+2*c:], uint16(int16(a)))
		}
	}
	return out
}
