package airplay

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"math/rand/v2"
	"net"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/net/mdns"
)

// musicSender is a Sender for music, and a speaker of each kind.
func musicSender(t *testing.T, opt Options) (s *Sender, buffered, realtime *receiver) {
	t.Helper()
	buffered, realtime = newReceiver(t), newReceiver(t)
	buffered.model, buffered.ptp, buffered.buf = "AudioAccessory11,1", newPTPListener(t), true
	s, clk := ptpSender(t, buffered.ptp, opt)
	askTimes(t, clk)
	return s, buffered, realtime
}

// askTimes asks for the time as a speaker does that has taken the clock.
func askTimes(t *testing.T, clk *ptpClock) (stop func()) {
	u, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: int(udpPort(clk.event))})
	if err != nil {
		t.Fatal(err)
	}
	quit := make(chan struct{})
	stop = sync.OnceFunc(func() { close(quit) })
	t.Cleanup(stop)
	go func() {
		defer u.Close()
		q := make([]byte, 44)
		q[0], q[1] = 0x10|ptpDelayReq, 2
		for {
			_, _ = u.Write(q)
			select {
			case <-quit:
				return
			case <-time.After(20 * time.Millisecond):
			}
		}
	}()
	return stop
}

// busy is what a computer that does other things too may be late by.
const busy = 700 * time.Millisecond

func within(t *testing.T, what string, got, want, by time.Duration) {
	t.Helper()
	if (got - want).Abs() > by {
		t.Errorf("%s: %v, not %v", what, got, want)
	}
}

// TestMusic plays on both kinds of stream at once, with a pause, a jump and
// an end.
func TestMusic(t *testing.T) {
	const delay = 300 * time.Millisecond
	s, b, r := musicSender(t, Options{Delay: delay, Buffer: 3 * time.Second})
	sb, sr := connectTo(t, s, b, 0.5), connectTo(t, s, r, 0.5)
	if !sb.Stats().Buffered || sr.Stats().Buffered {
		t.Fatal("the wrong kinds of stream")
	}
	began := time.Now()
	if n, err := s.Write(ramp(1, 2*SampleRate)); err != nil || n != 2*SampleRate*frameBytes {
		t.Fatal(n, err)
	}
	within(t, "time of a Write that has room", time.Since(began), 0, busy)
	// What the network could take is there long before it is heard.
	b.waitFor("two seconds of sound", func() bool { return len(b.frames) >= 250 })
	within(t, "time to send 2 s", time.Since(began), 0, busy)
	r.waitFor("a second of sound", func() bool {
		n := 0
		for _, p := range r.frames {
			if binary.LittleEndian.Uint32(p) != 0 {
				n++
			}
		}
		return n > 125
	})
	hb, hr := b.heard(t), r.heard(t)
	within(t, "delay of a buffered stream", hb[1].Sub(began), delay+3*8*time.Millisecond, busy)
	for f, at := range hr {
		if d := at.Sub(hb[f]); d.Abs() > 50*time.Microsecond {
			t.Fatalf("frame %d is heard %v apart", f, d)
		}
	}

	time.Sleep(time.Until(began.Add(800 * time.Millisecond)))
	within(t, "position", time.Duration(s.Position())*time.Second/SampleRate, time.Since(hb[1]), busy)
	asked := time.Now()
	s.Pause()
	pos := s.Position()
	b.waitFor("rate 0", func() bool { return b.anchors[len(b.anchors)-1].rate == 0 })
	r.waitFor("FLUSH", func() bool { return len(r.flushes) == 1 })
	within(t, "pause", time.Since(asked), 0, busy)
	time.Sleep(100 * time.Millisecond)
	if p := s.Position(); p != pos || !s.Paused() {
		t.Errorf("the position went from %d to %d in a pause", pos, p)
	}
	r.with(func() { clear(r.frames) })
	asked = time.Now()
	s.Resume()
	b.waitFor("an anchor", func() bool { return b.anchors[len(b.anchors)-1].rate == 1 })
	a := b.anchors[len(b.anchors)-1]
	next := uint32(pos + 1) // the ramp starts with 1
	b.with(func() {
		if f := binary.LittleEndian.Uint32(b.frames[a.frame]); f != next {
			t.Errorf("goes on with frame %d, not %d", f, next)
		}
	})
	within(t, "delay of Resume", time.Unix(0, a.unix).Sub(asked), delay+3*8*time.Millisecond, busy)
	r.waitFor("sound after the pause", func() bool {
		for _, p := range r.frames {
			if binary.LittleEndian.Uint32(p) == next {
				return true
			}
		}
		return false
	})
	time.Sleep(20 * time.Millisecond)
	within(t, "after a pause, apart", r.heard(t)[next].Sub(time.Unix(0, a.unix)), 0, 50*time.Microsecond)

	// A jump.
	r.with(func() { clear(r.frames) })
	b.with(func() { clear(b.frames) })
	asked = time.Now()
	s.Flush()
	if p := s.Position(); p != 0 {
		t.Errorf("position %d after a Flush", p)
	}
	_, _ = s.Write(ramp(1e6, SampleRate/2))
	b.waitFor("the new sound", func() bool { return len(b.frames) > 60 && len(b.bufFlush) == 1 })
	r.waitFor("the new sound", func() bool { return len(r.frames) > 60 && len(r.flushes) == 2 })
	time.Sleep(20 * time.Millisecond)
	hb, hr = b.heard(t), r.heard(t)
	within(t, "delay of a jump", hb[1e6].Sub(asked), delay+3*8*time.Millisecond, busy)
	within(t, "after a jump, apart", hr[1e6].Sub(hb[1e6]), 0, 50*time.Microsecond)
	b.with(func() {
		if b.bufFlush[0]["flushUntilTS"].(int64)%packetFrames != 0 || int64(b.anchors[len(b.anchors)-1].frame) != b.bufFlush[0]["flushUntilTS"] {
			t.Errorf("flush %v, then %+v", b.bufFlush[0], b.anchors[len(b.anchors)-1])
		}
	})

	if err := s.Drain(context.Background()); err != nil {
		t.Fatal(err)
	}
	within(t, "Drain", time.Since(hb[1e6]), 500*time.Millisecond, busy)
	if st := sr.Stats(); st.Late > 0 {
		t.Logf("late: %+v", st) // a busy computer
	}
}

// TestFull has a Write wait for room, a Flush drop the rest of it, and Close
// end it.
func TestFull(t *testing.T) {
	s := NewSender(NewIdentity(), &Options{Buffer: 500 * time.Millisecond, ClockPorts: noPorts})
	began := time.Now()
	if _, err := s.Write(ramp(1, SampleRate)); err != nil {
		t.Fatal(err)
	}
	// All but Buffer has been heard, which began after the delay.
	within(t, "Write", time.Since(began), 800*time.Millisecond, busy)
	s.Pause()
	got := make(chan error, 1)
	write := func() {
		n, err := s.Write(ramp(1, SampleRate))
		if err == nil && n != SampleRate*frameBytes {
			err = io.ErrShortWrite
		}
		got <- err
	}
	go write()
	select {
	case err := <-got:
		t.Fatal("Write did not wait in a pause", err)
	case <-time.After(100 * time.Millisecond):
	}
	s.Flush()
	if err := <-got; err != nil {
		t.Error(err)
	}
	s.mu.Lock()
	if s.tail != s.head || len(s.part) != 0 {
		t.Error("something is left after Flush")
	}
	s.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, _ = s.Write(ramp(1, 1000))
	if err := s.Drain(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Drain in a pause: %v", err)
	}
	go write()
	time.Sleep(50 * time.Millisecond)
	_ = s.Close()
	if err := <-got; !errors.Is(err, ErrClosed) {
		t.Error(err)
	}
	if err := s.Drain(context.Background()); !errors.Is(err, ErrClosed) {
		t.Error(err)
	}
}

// TestGap has a source that stops for a while.
func TestGap(t *testing.T) {
	r := newReceiver(t)
	s := NewSender(NewIdentity(), &Options{Delay: 200 * time.Millisecond, ClockPorts: noPorts})
	defer s.Close()
	sp := connectTo(t, s, r, 1)
	_, _ = s.Write(ramp(1, 4*packetFrames))
	time.Sleep(400 * time.Millisecond)
	again := time.Now()
	_, _ = s.Write(ramp(4*packetFrames+1, 4*packetFrames))
	time.Sleep(100 * time.Millisecond)
	h := r.heard(t)
	if sp.Stats().Late > 0 {
		t.Skip("the computer is too busy")
	}
	if len(h) != 8 {
		t.Fatalf("%d packets came", len(h))
	}
	within(t, "delay after a gap", h[4*packetFrames+1].Sub(again), 224*time.Millisecond, busy)
	r.with(func() {
		if len(r.flushes) > 0 {
			t.Error("a gap is no reason to flush")
		}
	})
}

// TestLoss loses every tenth packet on its way.
func TestLoss(t *testing.T) {
	r := newReceiver(t)
	r.lossy = true
	s := NewSender(NewIdentity(), &Options{ClockPorts: noPorts})
	defer s.Close()
	sp := connectTo(t, s, r, 1)
	_, _ = s.Write(ramp(1, 100*packetFrames))
	r.waitFor("all of the sound", func() bool {
		n := 0
		for _, p := range r.frames {
			if binary.LittleEndian.Uint32(p) != 0 {
				n++
			}
		}
		return n == 100
	})
	if n := sp.Stats(); n.Resent < 10 || n.Missed > 0 {
		t.Errorf("%+v", n)
	}
}

// TestNoBuffered has a speaker that turns the buffered stream down.
func TestNoBuffered(t *testing.T) {
	s, b, _ := musicSender(t, Options{})
	b.noBuf = true
	if sp := connectTo(t, s, b, 1); sp.Stats().Buffered {
		t.Error("a buffered stream")
	}
	_, _ = s.Write(ramp(1, SampleRate/10))
	b.waitFor("sound", func() bool { return len(b.frames) > 10 })
}

// TestAnchorRetry has a speaker that refuses the first anchor.
func TestAnchorRetry(t *testing.T) {
	s, b, _ := musicSender(t, Options{})
	b.noAnchor = 1
	connectTo(t, s, b, 1)
	_, _ = s.Write(ramp(1, SampleRate))
	b.waitFor("sound", func() bool { return len(b.frames) > 50 && len(b.anchors) == 1 })
}

// TestSyncAfterFlush: a speaker forgets the line with a FLUSH, so it needs the
// new one after it, not up to a second later.
func TestSyncAfterFlush(t *testing.T) {
	r := newReceiver(t)
	r.flushTime = 80 * time.Millisecond
	s := NewSender(NewIdentity(), &Options{ClockPorts: noPorts})
	defer s.Close()
	connectTo(t, s, r, 1)
	// A Flush before the stream runs has nothing to take back.
	_, _ = s.Write(ramp(1, SampleRate))
	r.waitFor("sound", func() bool { return len(r.frames) > 0 })
	for range 5 { // or the regular sync packet could come just then
		_, _ = s.Write(ramp(1, 2*SampleRate))
		n := 0
		r.with(func() { n = len(r.flushes) })
		s.Flush()
		r.waitFor("a FLUSH", func() bool { return len(r.flushes) > n })
		time.Sleep(200 * time.Millisecond)
		r.with(func() {
			if y := r.syncs[len(r.syncs)-1]; !y.first || y.arrivedAt.Before(r.flushedAt) {
				t.Error("no new start after the FLUSH")
			}
		})
	}
}

// TestAnchorWaits has a speaker that takes a while to ask for the time.
// Before that an anchor says nothing to it.
func TestAnchorWaits(t *testing.T) {
	b := newReceiver(t)
	b.model, b.ptp, b.buf = "AudioAccessory11,1", newPTPListener(t), true
	s, clk := ptpSender(t, b.ptp, Options{})
	_, _ = s.Write(ramp(1, SampleRate))
	var asks atomic.Int64
	time.AfterFunc(300*time.Millisecond, func() {
		b.with(func() { asks.Store(int64(len(b.anchors)) + 1) })
		askTimes(t, clk)
	})
	connectTo(t, s, b, 1)
	b.waitFor("an anchor", func() bool { return len(b.anchors) > 0 })
	if n := asks.Load(); n != 1 {
		t.Errorf("%d anchors before the speaker knew the clock", n-1)
	}
}

// TestStartSwallowed has one that says yes to two anchors and doesn't play.
func TestStartSwallowed(t *testing.T) {
	s, b, _ := musicSender(t, Options{})
	b.swallow = 2
	connectTo(t, s, b, 1)
	_, _ = s.Write(ramp(1, 5*SampleRate))
	b.waitFor("three anchors", func() bool { return len(b.anchors) == 3 })
	time.Sleep(2 * startCheck)
	b.with(func() {
		if len(b.anchors) != 3 {
			t.Errorf("%d anchors, though it plays", len(b.anchors))
		}
		x, y := b.anchors[0], b.anchors[2]
		if d := y.unix - x.unix - int64(y.frame-x.frame)*1e9/SampleRate; abs(d) > 1e6 {
			t.Errorf("the sound moved by %v", time.Duration(d))
		}
	})
}

// TestAnchorRepeated has one that is so late that Connect didn't wait.
func TestAnchorRepeated(t *testing.T) {
	b := newReceiver(t)
	b.model, b.ptp, b.buf = "AudioAccessory11,1", newPTPListener(t), true
	s, clk := ptpSender(t, b.ptp, Options{})
	if connectTo(t, s, b, 1).Timed() {
		t.Fatal("timed")
	}
	_, _ = s.Write(ramp(1, 5*SampleRate))
	b.waitFor("an anchor", func() bool { return len(b.anchors) == 1 })
	askTimes(t, clk)
	b.waitFor("another", func() bool { return len(b.anchors) == 2 })
}

// TestAnchorRefused has a speaker that never takes one.
func TestAnchorRefused(t *testing.T) {
	lost := make(chan error, 1)
	s, b, _ := musicSender(t, Options{OnLost: func(_ *Speaker, err error) { lost <- err }})
	b.noAnchor = 1000
	sp := connectTo(t, s, b, 1)
	sp.buf.mu.Lock()
	sp.buf.refused = anchorTries - 3
	sp.buf.mu.Unlock()
	_, _ = s.Write(ramp(1, SampleRate))
	select {
	case err := <-lost:
		if !errors.Is(err, ErrProtocol) {
			t.Error(err)
		}
	case <-time.After(10 * time.Second):
		t.Error("the speaker is still there")
	}
}

// TestALAC checks the fast encoder against a plain one.
func TestALAC(t *testing.T) {
	pcm := make([]byte, packetBytes)
	for i := range pcm {
		pcm[i] = byte(rand.Uint32())
	}
	var got [alacBytes]byte
	alacEncode(&got, pcm)
	if out := (&receiver{t: t}).decode(got[:]); !bytes.Equal(out, pcm) {
		t.Error("another sound comes out")
	}
}

func TestSlots(t *testing.T) {
	for _, n := range []int64{0, 1, 2, 44099, 44100, 44101, 1e9 + 7} {
		at := slotStart(n)
		if slotAt(at) != n || slotAt(at-1) != n-1 {
			t.Errorf("slot %d starts at %v, which is in slot %d", n, at, slotAt(at))
		}
		if want := float64(n) * packetFrames / SampleRate; math.Abs(at.Seconds()-want) > 1e-6 {
			t.Errorf("slot %d starts at %v", n, at)
		}
	}
}

// TestLiveDrift plays an hour of live sound, in fast motion, from sources
// whose clocks are off.
func TestLiveDrift(t *testing.T) {
	for _, ppm := range []float64{-200, 0, 200} {
		var q squeezer
		ahead := float64(300 * time.Millisecond)
		lo, hi := ahead, ahead
		for range 3600 * SampleRate / packetFrames {
			// This much sound came while a packet was heard.
			frames := float64(q.want()/frameBytes) * (1 - ppm/1e6)
			ahead += (packetFrames - frames) / SampleRate * 1e9
			q.note(time.Duration(ahead + rand.Float64()*2e7)) // it comes in pieces
			lo, hi = min(lo, ahead), max(hi, ahead)
		}
		if hi-lo > float64(12*time.Millisecond) {
			t.Errorf("%v ppm: the delay is from %v to %v", ppm, time.Duration(lo), time.Duration(hi))
		}
	}
	in := ramp(0, packetFrames+1)
	for i := range packetFrames + 1 { // a slope in both channels
		binary.LittleEndian.PutUint16(in[4*i:], uint16(int16(50*(i-176))))
		binary.LittleEndian.PutUint16(in[4*i+2:], uint16(int16(-50*(i-176))))
	}
	for _, n := range []int{packetFrames - 1, packetFrames, packetFrames + 1} {
		out := stretch(in[:n*frameBytes])
		if !bytes.Equal(out[:4], in[:4]) || !bytes.Equal(out[packetBytes-4:], in[(n-1)*4:n*4]) {
			t.Errorf("%d frames: the ends moved", n)
		}
		for i := 4; i < packetBytes; i += 4 {
			d := int(int16(binary.LittleEndian.Uint16(out[i:]))) - int(int16(binary.LittleEndian.Uint16(out[i-4:])))
			if d < 49 || d > 51 {
				t.Fatalf("%d frames: a step of %d at %d", n, d, i/4)
			}
		}
	}
}

// TestClockDrift follows a speaker's clock for six hours, in fast motion. The
// Syncs come late at random, and the clock wanders with the temperature.
func TestClockDrift(t *testing.T) {
	rnd := rand.New(rand.NewPCG(1, 2))
	clk := &clock{start: time.Unix(1e9, 0)}
	home := netip.MustParseAddr("192.0.2.1")
	p := &ptpClock{clk: clk, peers: map[netip.Addr]*ptpPeer{home: {addr: home, following: true}}}
	f := &p.peers[home].theirs
	theirs := 7e14 // ns ahead
	var first float64
	worst, spread := 0.0, 0.0
	for i := range 6 * 3600 * 8 {
		raw := time.Duration(i+1) * ptpSyncEvery
		ppm := 60 + 5*math.Sin(float64(i)/8/1800*2*math.Pi)
		theirs += ppm * 1e-6 * float64(ptpSyncEvery)
		late := rnd.ExpFloat64() * 2e6 // 2 ms on average
		if rnd.IntN(50) == 0 {
			late += 80e6
		}
		at := raw + time.Duration(late)
		f.sync(uint16(i), 0, at)
		f.followUp(uint16(i), int64(raw)+int64(theirs))
		p.steerLocked(raw)
		// What the speaker is told, and what is true.
		told := float64(int64(raw) + f.offset(raw) - clk.unix(clk.of(raw)))
		truth := float64(int64(raw) + int64(theirs) - clk.unix(clk.of(raw)))
		switch {
		case i == 8*120:
			first = truth
		case i > 8*120:
			worst = max(worst, math.Abs(told-truth))
			spread = max(spread, math.Abs(truth-first))
		}
	}
	t.Logf("told within %v, the clocks stay within %v", time.Duration(worst), time.Duration(spread))
	if worst > 1e6 || spread > float64(anchorSlack) {
		t.Errorf("told within %v, the clocks stay within %v", time.Duration(worst), time.Duration(spread))
	}
	// The clock is set.
	for i := range 100 {
		raw := time.Duration(6*3600+1)*time.Second + time.Duration(i)*ptpSyncEvery
		f.sync(uint16(i), 0, raw)
		f.followUp(uint16(i), int64(raw)+5e15)
	}
	if off := f.offset(f.last); abs(off-5e15) > 1000 {
		t.Errorf("after a jump the offset is %d", off)
	}
}

func TestBrowse(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	events, out := make(chan mdns.BrowseEvent), make(chan []Device, 1)
	tries := 0
	go browse(ctx, events, out, func(_ context.Context, instance, _ string) (mdns.Service, error) {
		if tries++; tries == 1 {
			return mdns.Service{}, mdns.ErrNotFound
		}
		return mdns.Service{Instance: instance, Port: 7000, Addrs: []netip.Addr{netip.MustParseAddr("192.0.2.1")},
			Text: []string{"deviceid=02:00:00:00:00:01", "features=0x4A7FCFD5,0x174FDE", "model=AudioAccessory5,1"}}, nil
	})
	events <- mdns.BrowseEvent{Instance: "One"}
	if l := <-out; len(l) != 1 || l[0].Name != "One" || l[0].Kind() != HomePod || l[0].Features != 0x174FDE4A7FCFD5 {
		t.Errorf("found %+v", l)
	}
	events <- mdns.BrowseEvent{Instance: "One", Removed: true}
	if l := <-out; len(l) != 0 {
		t.Errorf("left %+v", l)
	}
	cancel()
	close(events)
	if _, ok := <-out; ok {
		t.Error("not closed")
	}
}

func FuzzMessage(f *testing.F) {
	f.Add([]byte("RTSP/1.0 200 OK\r\nCSeq: 1\r\nContent-Length: 2\r\n\r\nhi"))
	f.Add([]byte("POST /command RTSP/1.0\r\n\r\n"))
	f.Add([]byte("RTSP/1.0 200 OK\r\nContent-Length: 99999999999\r\n\r\n"))
	f.Fuzz(func(t *testing.T, b []byte) {
		m, err := readMessage(bufio.NewReader(bytes.NewReader(b)))
		if err == nil && (len(m.body) > len(b) || len(m.header) > maxHeaders) {
			t.Errorf("%d bytes of body, %d headers", len(m.body), len(m.header))
		}
		if err == nil {
			m.status()
		}
	})
}

func FuzzClock(f *testing.F) {
	u, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		f.Fatal(err)
	}
	f.Cleanup(func() { _ = u.Close() })
	f.Add(make([]byte, 60), make([]byte, 60))
	f.Add(append([]byte{0x1c, 2, 0, 54}, make([]byte, 50)...), append([]byte{0x1b, 2}, make([]byte, 80)...))
	f.Add(append([]byte{0x10, 2}, make([]byte, 42)...), append([]byte{0x18, 2}, make([]byte, 42)...))
	f.Fuzz(func(t *testing.T, a, b []byte) {
		home := netip.MustParseAddr("127.0.0.1")
		port := udpPort(u)
		p := &ptpClock{clk: newClock(), trace: func(string, ...any) {}, event: u, general: u, toEvent: port, toGeneral: port,
			peers: map[netip.Addr]*ptpPeer{}, stubborn: map[netip.Addr]follower{}}
		p.add(home, new(atomic.Int64))
		for i := range 20 {
			p.handle(a, home, time.Duration(i)*time.Second)
			p.handle(b, home, time.Duration(i)*time.Second)
			p.mu.Lock()
			p.peers[home].choose(time.Duration(i) * time.Second)
			p.steerLocked(time.Duration(i) * time.Second)
			p.mu.Unlock()
		}
		p.line(home)
	})
}

func FuzzDevice(f *testing.F) {
	f.Add("features=0x4A7FCFD5,0x174FDE", "deviceid=x", []byte{0x80, 0xd5, 0, 1, 0, 1, 0, 1})
	f.Fuzz(func(t *testing.T, a, b string, ask []byte) {
		d := parseDevice(mdns.Service{Text: []string{a, b}, Addrs: []netip.Addr{{}}})
		d.playable()
		d.addrs()
		d.Kind()
		parseResend(ask)
	})
}

func BenchmarkEncode(b *testing.B) {
	pcm := ramp(0, packetFrames)
	var out [alacBytes]byte
	b.SetBytes(packetBytes)
	b.ReportAllocs()
	for b.Loop() {
		alacEncode(&out, pcm)
	}
}

// BenchmarkSeal is the work for each packet of each speaker, but for the
// network.
func BenchmarkSeal(b *testing.B) {
	enc := &sealer{aead: newBox([]byte("k"), "s", "i").aead}
	var in [alacBytes]byte
	buf := make([]byte, 0, packetMax)
	b.SetBytes(packetBytes)
	b.ReportAllocs()
	for b.Loop() {
		enc.seal(buf, in[:])
	}
}

// TestWhichStream: only Apple's speakers get a buffered stream on their own.
// Others may take it and play nothing.
func TestWhichStream(t *testing.T) {
	for _, c := range []struct {
		model    string
		kind     StreamKind
		buffered bool
	}{
		{"AppleTV11,1", AutoStream, true},
		{"Mac14,2", AutoStream, true},
		{"One of another maker", AutoStream, false},
		{"One of another maker", BufferedStream, true},
		{"Shairport Sync", BufferedStream, false},
		{"ShairportSync", BufferedStream, false},
	} {
		r := newReceiver(t)
		r.model, r.ptp, r.buf = c.model, newPTPListener(t), true
		s, clk := ptpSender(t, r.ptp, Options{Stream: c.kind})
		askTimes(t, clk)
		if got := connectTo(t, s, r, 0).Stats().Buffered; got != c.buffered {
			t.Errorf("%s, kind %d: buffered %v", c.model, c.kind, got)
		}
		_ = s.Close()
	}
}

// TestSilentClock: Shairport Sync takes the clock and never asks for the time,
// so Connect must not wait for that, and Timed must not complain.
func TestSilentClock(t *testing.T) {
	for _, model := range []string{"Shairport Sync", "ShairportSync"} { // 4 and 5
		silentClock(t, model)
	}
}

func silentClock(t *testing.T, model string) {
	r := newReceiver(t)
	r.model, r.ptp = model, newPTPListener(t)
	s, _ := ptpSender(t, r.ptp, Options{})
	began := time.Now()
	sp := connectTo(t, s, r, 0)
	if d := time.Since(began); d >= settleWait {
		t.Errorf("connected in %v", d)
	}
	if !sp.Timed() || !strings.Contains(sp.Clock(), "without asking") {
		t.Errorf("Timed %v, %s", sp.Timed(), sp.Clock())
	}
}
