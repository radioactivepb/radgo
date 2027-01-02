package airplay

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"math/rand/v2"
	"net"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"
)

// ptpListener is a speaker's side of PTP, on ports of its own.
type ptpListener struct{ event, general *net.UDPConn }

func newPTPListener(t *testing.T) *ptpListener {
	listen := func() *net.UDPConn {
		u, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = u.Close() })
		return u
	}
	return &ptpListener{listen(), listen()}
}

func udpPort(u *net.UDPConn) uint16 { return uint16(u.LocalAddr().(*net.UDPAddr).Port) }

// want reads from u until a message of the kind comes.
func want(t *testing.T, u *net.UDPConn, kind byte, seq int) []byte {
	t.Helper()
	b := make([]byte, 512)
	_ = u.SetReadDeadline(time.Now().Add(3 * time.Second))
	for {
		n, err := u.Read(b)
		if err != nil {
			t.Fatalf("no message %#x: %v", kind, err)
		}
		if b[0] != 0x10|kind || seq >= 0 && int(binary.BigEndian.Uint16(b[30:])) != seq {
			continue
		}
		if b[1] != 2 || int(binary.BigEndian.Uint16(b[2:])) != n {
			t.Fatalf("message % x of %d bytes", b[:34], n)
		}
		return b[:n]
	}
}

func timeIn(b []byte) time.Time {
	ns, _ := ptpTime(b)
	return time.Unix(0, ns)
}

// ptpSender is a Sender whose clock talks to l, from any two ports.
func ptpSender(t *testing.T, l *ptpListener, opt Options) (*Sender, *ptpClock) {
	opt.ClockPorts = func() (_, _ *net.UDPConn, err error) {
		l := newPTPListener(t)
		return l.event, l.general, nil
	}
	s := NewSender(NewIdentity(), &opt)
	t.Cleanup(func() { _ = s.Close() })
	c, err := s.clockPTP()
	if err != nil {
		t.Fatal(err)
	}
	c.toEvent, c.toGeneral = udpPort(l.event), udpPort(l.general)
	return s, c
}

func TestPTPSpeaker(t *testing.T) {
	r := newReceiver(t)
	r.model, r.ptp = "AudioAccessory11,1", newPTPListener(t)
	s, clk := ptpSender(t, r.ptp, Options{Live: true})
	feed(t, s)
	sp := connectTo(t, s, r, 0.5)
	r.waitFor("sound", func() bool { return len(r.frames) > 100 && len(r.ptpSyncs) > 1 && r.eventOK > 0 })
	steps := []string{"GET /info", "POST /pair-setup", "POST /pair-setup", "SETUP", "RECORD", "SETUP", "SETPEERSX", "SET_PARAMETER"}
	r.with(func() {
		if len(r.requests) < len(steps) || !slices.Equal(r.requests[:len(steps)], steps) {
			t.Errorf("requests %q", r.requests)
		}
		if id, _ := r.peer["ClockID"].(int64); uint64(id) != binary.BigEndian.Uint64(clk.id[:]) {
			t.Errorf("timing peer %v", r.peer)
		}
		a, b := r.ptpSyncs[0].b, r.ptpSyncs[1].b
		if a[0] != 0x90 || b[0] != 0x80 || !bytes.Equal(a[20:], clk.id[:]) {
			t.Errorf("sync packets % x, % x", a, b)
		}
		// Both are on one line: as many frames apart as the times are.
		dt := int64(binary.BigEndian.Uint64(b[8:]) - binary.BigEndian.Uint64(a[8:]))
		df := int64(binary.BigEndian.Uint32(b[4:]) - binary.BigEndian.Uint32(a[4:]))
		if d := df - dt*SampleRate/1e9; d < -1 || d > 1 {
			t.Errorf("the line jumps by %d frames", d)
		}
		if d := time.Since(time.Unix(0, int64(binary.BigEndian.Uint64(b[8:])))).Abs(); d > 5*time.Second {
			t.Errorf("the time is %v off", d)
		}
	})

	an := want(t, r.ptp.general, ptpAnnounce, -1)
	if len(an) != 76 || an[47] != 128 || an[48] != 6 || !bytes.Equal(an[53:61], clk.id[:]) || !bytes.Equal(an[64:68], []byte{0, 8, 0, 8}) {
		t.Errorf("announce % x", an)
	}
	fu := want(t, r.ptp.general, ptpFollowUp, -1)
	if d := time.Since(timeIn(fu[34:])).Abs(); len(fu) != 96 || d > 5*time.Second {
		t.Errorf("%d bytes of follow-up, %v off", len(fu), d)
	}
	want(t, r.ptp.event, ptpSync, -1)

	// The questions of a speaker.
	ask := func(from *net.UDPConn, to *net.UDPConn, kind byte, seq uint16, body []byte) {
		q := make([]byte, 34, 64)
		q[0], q[1] = 0x10|kind, 2
		copy(q[20:], "speaker!\x00\x07")
		binary.BigEndian.PutUint16(q[30:], seq)
		q = append(q, body...)
		if _, err := from.WriteToUDP(q, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: int(udpPort(to))}); err != nil {
			t.Fatal(err)
		}
	}
	ask(r.ptp.event, clk.event, ptpDelayReq, 77, make([]byte, 10))
	if m := want(t, r.ptp.general, ptpDelayResp, 77); string(m[44:54]) != "speaker!\x00\x07" || time.Since(timeIn(m[34:])).Abs() > 5*time.Second {
		t.Errorf("answer % x", m)
	}
	ask(r.ptp.event, clk.event, ptpPdelayReq, 78, make([]byte, 20))
	want(t, r.ptp.event, ptpPdelayResp, 78)
	want(t, r.ptp.general, ptpPdelayFollow, 78)
	req := append(make([]byte, 10), 0, 4, 0, 6, 0xb0, 0, 0, 0, 1, 44)
	ask(r.ptp.general, clk.general, ptpSignaling, 1, req)
	if m := want(t, r.ptp.general, ptpSignaling, -1); !bytes.Equal(m[44:], []byte{0, 5, 0, 8, 0xb0, 0, 0, 0, 1, 44, 0, 1}) {
		t.Errorf("grant % x", m)
	}
	if n := sp.clockAsks.Load(); n != 2 {
		t.Errorf("asked %d times", n)
	}
}

// TestPTPFollow has a speaker that keeps to its own clock.
func TestPTPFollow(t *testing.T) {
	t.Parallel()
	r := newReceiver(t)
	r.model, r.ptp = "AudioAccessory11,1", newPTPListener(t)
	s, clk := ptpSender(t, r.ptp, Options{Live: true})
	sp := connectTo(t, s, r, 0.5)

	ahead := -1000 * time.Hour
	theirs := &ptpClock{
		id: [8]byte{1, 2, 3, 4, 5, 6, 0, 8}, clk: &clock{start: s.clk.start, add: ahead},
		event: r.ptp.event, general: r.ptp.general, toEvent: udpPort(clk.event), toGeneral: udpPort(clk.general),
	}
	home := netip.MustParseAddr("127.0.0.1")
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			theirs.sendAnnounce(home)
			theirs.sendSync(home)
			select {
			case <-stop:
				return
			case <-time.After(50 * time.Millisecond):
			}
		}
	}()
	defer func() { close(stop); <-done }()

	r.waitFor("their clock", func() bool {
		return len(r.ptpSyncs) > 1 && bytes.Equal(r.ptpSyncs[len(r.ptpSyncs)-1].b[20:], theirs.id[:])
	})
	r.with(func() {
		n := slices.IndexFunc(r.ptpSyncs, func(b ptpSyncInfo) bool { return b.b[20] == 1 })
		a, b := r.ptpSyncs[n-1].b, r.ptpSyncs[n].b
		if b[0] != 0x90 {
			t.Error("the change of clock is not marked as a start")
		}
		// The same line, told in another clock.
		dt := int64(binary.BigEndian.Uint64(b[8:])-binary.BigEndian.Uint64(a[8:])) - int64(ahead)
		df := int64(binary.BigEndian.Uint32(b[4:]) - binary.BigEndian.Uint32(a[4:]))
		if d := time.Duration(dt - df*1e9/SampleRate).Abs(); d > 2*time.Millisecond {
			t.Errorf("the line jumps by %v", d)
		}
	})
	if !sp.Timed() {
		t.Error("not timed")
	}
	if c := sp.Clock(); !strings.Contains(c, "0102030405060008") {
		t.Error(c)
	}
	// The next time it is not offered our clock for long.
	sp.Close()
	r.with(func() { r.ptpSyncs = nil })
	began := time.Now()
	sp = connectTo(t, s, r, 0.5)
	for !sp.Timed() && time.Since(began) < followAfter {
		time.Sleep(10 * time.Millisecond)
	}
	// Half of that is connecting, on a busy 32-bit machine.
	if d := time.Since(began); d >= followAfter {
		t.Errorf("followed after %v", d)
	}
}

// TestPTPRestarted has a speaker with a clock of its own that comes back after
// a restart, with its clock set back.
func TestPTPRestarted(t *testing.T) {
	t.Parallel()
	r := newReceiver(t)
	r.model, r.ptp = "AudioAccessory11,1", newPTPListener(t)
	s, clk := ptpSender(t, r.ptp, Options{Live: true})
	home := netip.MustParseAddr("127.0.0.1")

	speak := func(ahead time.Duration) (stop func()) {
		theirs := &ptpClock{
			id: [8]byte{1, 2, 3, 4, 5, 6, 0, 8}, clk: &clock{start: s.clk.start, add: ahead},
			event: r.ptp.event, general: r.ptp.general, toEvent: udpPort(clk.event), toGeneral: udpPort(clk.general),
		}
		quit, done := make(chan struct{}), make(chan struct{})
		go func() {
			defer close(done)
			for {
				theirs.sendAnnounce(home)
				theirs.sendSync(home)
				select {
				case <-quit:
					return
				case <-time.After(ptpSyncEvery):
				}
			}
		}()
		return func() { close(quit); <-done }
	}

	stop := speak(1000 * time.Hour)
	sp := connectTo(t, s, r, 0.5)
	r.waitFor("their clock", func() bool {
		return len(r.ptpSyncs) > 0 && r.ptpSyncs[len(r.ptpSyncs)-1].b[20] == 1
	})
	sp.Close()
	stop()

	// The restart.
	const ahead = 500 * time.Hour
	r.with(func() { r.ptpSyncs = nil })
	stop = speak(ahead)
	defer stop()
	feed(t, s)
	sp = connectTo(t, s, r, 0.5)
	r.waitFor("sync packets", func() bool { return len(r.ptpSyncs) > 2 })
	r.with(func() {
		for _, p := range r.ptpSyncs {
			theirs := bytes.Equal(p.b[20:], []byte{1, 2, 3, 4, 5, 6, 0, 8})
			at := time.Unix(0, int64(binary.BigEndian.Uint64(p.b[8:])))
			want := p.at
			if theirs {
				want = want.Add(ahead)
			}
			if d := at.Sub(want).Abs(); d > time.Second {
				t.Errorf("a sync packet names a time %v off, by their clock: %v", d.Round(time.Second), theirs)
			}
		}
	})
}

// TestFollowForHours runs three hours of two speakers with clocks of their
// own, one fast and one slow, whose Syncs take their time. The Sender has to
// know both clocks all along, and to keep the distance to the first.
func TestFollowForHours(t *testing.T) {
	rnd := rand.New(rand.NewPCG(1, 2))
	c := &ptpClock{clk: newClock(), peers: map[netip.Addr]*ptpPeer{}}
	speakers := []*struct {
		ppm   float64
		epoch int64
		peer  ptpPeer
		worst time.Duration
	}{{ppm: 40, epoch: 5e12}, {ppm: -40, epoch: 9e14}}
	for i, sp := range speakers {
		sp.peer = ptpPeer{addr: netip.AddrFrom4([4]byte{10, 0, 0, byte(i)}), following: true, since: time.Unix(int64(i), 0)}
		c.peers[sp.peer.addr] = &sp.peer
	}
	theirs := func(i int, raw time.Duration) int64 {
		return speakers[i].epoch + int64(raw) + int64(float64(raw)*speakers[i].ppm*1e-6)
	}
	ahead := func(i int, raw time.Duration) int64 { // of the Sender's clock
		return int64(raw) + speakers[i].peer.theirs.offset(raw) - c.clk.unix(c.clk.of(raw))
	}
	var first int64
	for n := range int(3 * time.Hour / ptpSyncEvery) {
		raw := time.Duration(n) * ptpSyncEvery
		for i, sp := range speakers {
			// Half a millisecond on its way, most often some more, and now
			// and then much more.
			way := time.Duration(5e5 + rnd.ExpFloat64()*2e6)
			if rnd.IntN(500) == 0 {
				way += time.Duration(rnd.IntN(200)) * time.Millisecond
			}
			sp.peer.theirs.sync(uint16(n), 0, raw+way)
			sp.peer.theirs.followUp(uint16(n), theirs(i, raw))
		}
		now := raw + ptpSyncEvery/2
		c.steerLocked(now)
		if now < 2*time.Minute {
			continue
		}
		if first == 0 {
			first = ahead(0, now)
		}
		for i, sp := range speakers {
			off := time.Duration(int64(now) + sp.peer.theirs.offset(now) - theirs(i, now))
			sp.worst = max(sp.worst, off.Abs())
		}
		if d := time.Duration(ahead(0, now) - first).Abs(); d > 3*time.Millisecond {
			t.Fatalf("after %v the Sender's clock is %v off the first speaker's", now, d)
		}
	}
	for _, sp := range speakers {
		t.Logf("%+.0f ppm: off by %v at most", sp.ppm, sp.worst)
		if sp.worst > 3*time.Millisecond {
			t.Errorf("%+.0f ppm: off by %v", sp.ppm, sp.worst)
		}
	}
}

// TestNoPTPPorts has speakers that need PTP, and no ports for it. A HomePod
// is known to need it. Of others it shows.
func TestNoPTPPorts(t *testing.T) {
	refused := errors.New("no such right")
	s := NewSender(NewIdentity(), &Options{ClockPorts: func() (_, _ *net.UDPConn, err error) { return nil, nil, refused }})
	defer s.Close()
	for model, steps := range map[string]int{"AudioAccessory11,1": 3, "AppleTV18,1": 6} {
		r := newReceiver(t)
		r.model, r.ptp = model, newPTPListener(t)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		if _, err := s.Connect(ctx, r.device(), nil); !errors.Is(err, ErrClockPorts) || !errors.Is(err, refused) {
			t.Errorf("%s: %v", model, err)
		}
		cancel()
		r.with(func() {
			if len(r.requests) != steps {
				t.Errorf("%s: requests %q", model, r.requests)
			}
		})
	}
}

// TestMacPairing: Macs may have the flag for a PIN and not want one.
func TestMacPairing(t *testing.T) {
	r := newReceiver(t)
	r.model, r.flags = "Mac17,3", flagPairOnce
	s := NewSender(NewIdentity(), &Options{ClockPorts: noPorts})
	defer s.Close()
	connectTo(t, s, r, 1)
	for code, want := range map[int]error{403: ErrRefused, 470: ErrPairing} {
		r := newReceiver(t)
		r.model, r.flags, r.refuse = "Mac17,3", flagPairOnce, code
		if _, err := s.Connect(context.Background(), r.device(), nil); !errors.Is(err, want) || code == 403 && errors.Is(err, ErrPairing) {
			t.Errorf("status %d: %v", code, err)
		}
	}
}
