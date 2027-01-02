package airplay

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"net/netip"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/net/mdns"
)

// ramp is sound in which every frame says which one it is, from 1.
func ramp(from, n int) []byte {
	b := make([]byte, 0, n*frameBytes)
	for i := from; i < from+n; i++ {
		b = binary.LittleEndian.AppendUint32(b, uint32(i))
	}
	return b
}

// heard is when each packet's first frame, by the number that ramp gave it, is
// heard. Silence is left out.
func (r *receiver) heard(t *testing.T) map[uint32]time.Time {
	t.Helper()
	type mark struct {
		frame uint32
		at    time.Time // when frame is heard
		since time.Time
	}
	out := map[uint32]time.Time{}
	r.with(func() {
		var lines []mark
		for _, y := range r.syncs {
			lines = append(lines, mark{y.heard - ntpLead, fromNTP(y.ntp), y.arrivedAt})
		}
		for _, y := range r.ptpSyncs {
			lines = append(lines, mark{binary.BigEndian.Uint32(y.b[4:]) - ptpLead, time.Unix(0, int64(binary.BigEndian.Uint64(y.b[8:]))), y.at})
		}
		for _, y := range r.anchors {
			if y.rate == 1 {
				lines = append(lines, mark{y.frame, time.Unix(0, y.unix), time.Time{}})
			}
		}
		for ts, pcm := range r.frames {
			first := binary.LittleEndian.Uint32(pcm)
			if first == 0 {
				continue
			}
			var l mark
			for _, m := range lines { // the last one that was there with the packet
				if l.at.IsZero() || m.since.Before(r.arrived[ts].Add(2*time.Millisecond)) {
					l = m
				}
			}
			if _, ok := out[first]; ok {
				t.Errorf("frame %d came twice", first)
			}
			out[first] = l.at.Add(time.Duration(int64(int32(ts-l.frame)) * int64(time.Second) / SampleRate))
		}
	})
	return out
}

// feed writes sound at the real pace until the test is over.
func feed(t *testing.T, s *Sender) {
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		start, n := time.Now(), 0
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
				if m := int(time.Since(start) * SampleRate / time.Second); m > n {
					_, _ = s.Write(ramp(n+1, m-n))
					n = m
				}
			}
		}
	}()
	t.Cleanup(func() { close(stop); <-done })
}

// The tests' speakers are on this computer; only TestInterop, which has
// AIRPLAY_SPEAKERS, needs the network. A socket on all addresses makes Windows
// cover the screen with a question from its firewall, over every test window.
func init() {
	if runtime.GOOS == "windows" && os.Getenv("AIRPLAY_SPEAKERS") == "" {
		listenIP = net.IPv4(127, 0, 0, 1)
	}
}

func noPorts() (_, _ *net.UDPConn, err error) { return nil, nil, errors.New("no ports") }

func connectTo(t *testing.T, s *Sender, r *receiver, volume float64) *Speaker {
	t.Helper()
	sp, err := s.Connect(context.Background(), r.device(), &ConnectOptions{Volume: volume})
	if err != nil {
		t.Fatal(err)
	}
	return sp
}

func TestTwoSpeakers(t *testing.T) {
	s := NewSender(NewIdentity(), &Options{Live: true, ClockPorts: noPorts})
	defer s.Close()
	feed(t, s)
	a, b := newReceiver(t), newReceiver(t)
	sa := connectTo(t, s, a, 0.5)
	time.Sleep(100 * time.Millisecond)
	sb := connectTo(t, s, b, 0)
	b.waitFor("sound", func() bool { return len(b.frames) > 200 && len(b.syncs) > 1 && b.clock > 2 && b.eventOK > 0 })

	want := []string{"GET /info", "POST /pair-setup", "POST /pair-setup", "SETUP", "RECORD", "SETUP", "SET_PARAMETER"}
	a.with(func() {
		if len(a.requests) < len(want) || !slices.Equal(a.requests[:len(want)], want) {
			t.Errorf("requests %q", a.requests)
		}
		if a.volumes[0] != "volume: -15.000000" || a.badClock != "" {
			t.Errorf("volume %q, clock: %s", a.volumes, a.badClock)
		}
		if a.stream["ct"] != int64(2) || a.stream["spf"] != int64(352) || a.stream["audioFormat"] != int64(0x40000) {
			t.Errorf("stream %v", a.stream)
		}
	})
	b.with(func() {
		if b.volumes[0] != "volume: -144.000000" {
			t.Errorf("volume %q", b.volumes)
		}
	})

	// All sound is heard once, in one piece, and at the same moment on both.
	ha, hb := a.heard(t), b.heard(t)
	same := 0
	for frame, at := range hb {
		if o, ok := ha[frame]; ok {
			same++
			if d := at.Sub(o).Abs(); d > 50*time.Microsecond {
				t.Fatalf("frame %d is heard %v apart", frame, d)
			}
		}
	}
	if same < 150 {
		t.Errorf("only %d packets are on both", same)
	}

	// Both are told the same clock: the frame heard at one moment.
	line := func(r *receiver) (at float64) {
		first := 0.0
		r.with(func() {
			if !r.syncs[0].first || r.syncs[1].first {
				t.Error("the first sync packet is not marked, or a later one is")
			}
			for i, y := range r.syncs {
				if d := y.arrivedAt.Sub(fromNTP(y.ntp)).Abs(); d > 200*time.Millisecond {
					t.Errorf("sync %d is %v off", i, d)
				}
				at = float64(fromNTP(y.ntp).Sub(s.clk.start))/1e9 - float64(int32(y.heard-r.syncs[0].heard))/SampleRate
				if i == 0 {
					first = at
				}
				if d := at - first; d > 1e-6 || d < -1e-6 {
					t.Errorf("the line moves by %v s", d)
				}
			}
		})
		return at
	}
	line(a)
	line(b)

	// A lost packet is sent again.
	var lost uint16
	a.with(func() {
		for seq := range a.seqs {
			if lost == 0 || int16(seq-lost) > 0 {
				lost = seq
			}
		}
		lost += 5
		a.drop[lost] = true
	})
	a.waitFor("the lost packet", func() bool { return a.seqs[lost] })
	if n := sa.Stats(); n.Resent != 1 || n.Missed != 0 || n.Late != 0 || n.Buffered {
		t.Errorf("%+v", n)
	}

	sb.SetVolume(1)
	b.waitFor("the volume", func() bool { return b.volumes[len(b.volumes)-1] == "volume: 0.000000" })
	b.waitFor("feedback", func() bool { return slices.Contains(b.requests, "POST /feedback") })

	s.Flush()
	a.waitFor("a flush", func() bool { return len(a.flushes) == 1 && strings.HasPrefix(a.flushes[0], "seq=") })
	a.waitFor("a new start", func() bool { return a.syncs[len(a.syncs)-1].first && len(a.syncs) > 1 })

	sb.Close()
	sb.Close()
	b.with(func() {
		if b.requests[len(b.requests)-1] != "TEARDOWN" {
			t.Errorf("the end was %q", b.requests[len(b.requests)-1])
		}
	})
	if l := s.Speakers(); len(l) != 1 || l[0] != sa {
		t.Errorf("connected: %v", l)
	}
}

func TestSpeakerGone(t *testing.T) {
	lost := make(chan *Speaker, 2)
	s := NewSender(NewIdentity(), &Options{Live: true, ClockPorts: noPorts, OnLost: func(sp *Speaker, err error) { lost <- sp }})
	defer s.Close()
	r := newReceiver(t)
	sp := connectTo(t, s, r, 1)
	r.hangUp()
	select {
	case l := <-lost:
		if l != sp || len(s.Speakers()) != 0 {
			t.Error("another speaker was lost")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("nobody noticed")
	}
	sp.Close()
	// Closing one is not losing it.
	r2 := newReceiver(t)
	connectTo(t, s, r2, 1).Close()
	select {
	case <-lost:
		t.Error("OnLost after Close")
	case <-time.After(100 * time.Millisecond):
	}
}

func TestRefusals(t *testing.T) {
	s := NewSender(NewIdentity(), &Options{Live: true, ClockPorts: noPorts})
	ctx := context.Background()
	for _, x := range []struct {
		flags    uint64
		status   int
		want     error
		password bool
	}{
		{flagPIN, 0, ErrPairing, false},
		{flagPassword, 0, ErrPairing, true},
		{0, 470, ErrPairing, false},
		{0, 403, ErrRefused, false},
	} {
		r := newReceiver(t)
		r.flags, r.refuse = x.flags, x.status
		if _, err := s.Connect(ctx, r.device(), nil); !errors.Is(err, x.want) {
			t.Errorf("flags %x, status %d: %v", x.flags, x.status, err)
		}
		if x.flags == 0 {
			continue
		}
		p, err := StartPairing(ctx, r.device(), NewIdentity())
		if err != nil {
			t.Fatal(err)
		}
		p.Close()
		r.with(func() {
			if asked := slices.Contains(r.requests, "POST /pair-pin-start"); p.Password != x.password || asked == x.password {
				t.Errorf("flags %x: password %v, asked for a PIN %v", x.flags, p.Password, asked)
			}
		})
	}
	s.Close()
	r := newReceiver(t)
	if _, err := s.Connect(ctx, r.device(), nil); !errors.Is(err, ErrClosed) {
		t.Errorf("after Close: %v", err)
	}
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.Connect(stopped, r.device(), nil); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}

// TestBadAddress connects although the first address is a dead one.
func TestBadAddress(t *testing.T) {
	r := newReceiver(t)
	s := NewSender(NewIdentity(), &Options{Live: true, ClockPorts: noPorts})
	defer s.Close()
	d := r.device()
	good := d.Addrs[0]
	d.Addrs = []netip.Addr{netip.MustParseAddr("127.0.0.99"), good}
	if _, err := s.Connect(context.Background(), d, nil); err != nil {
		t.Fatal(err)
	}
	d.Addrs = d.Addrs[:1]
	if _, err := s.Connect(context.Background(), d, nil); !errors.Is(err, ErrUnreachable) {
		t.Errorf("got %v", err)
	}
}

// TestBlocked has a speaker that waits for the time, which never comes.
func TestBlocked(t *testing.T) {
	r := newReceiver(t)
	r.blocked = true
	s := NewSender(NewIdentity(), &Options{Live: true, ClockPorts: noPorts})
	defer s.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	if _, err := s.Connect(ctx, r.device(), nil); !errors.Is(err, ErrBlocked) {
		t.Errorf("got %v", err)
	}
}

func TestDevices(t *testing.T) {
	ip := netip.MustParseAddr("192.0.2.5")
	mk := func(name string, text ...string) Device {
		return parseDevice(mdns.Service{Instance: name, Addrs: []netip.Addr{netip.MustParseAddr("fe80::1"), ip}, Port: 7000, Text: text})
	}
	feat := "features=0x4A7FCFD5,0x174FDE"
	found := map[string]Device{}
	for _, d := range []Device{
		mk("Kitchen", "deviceid=aa:00:00:00:00:01", feat, "model=AudioAccessory5,1", "flags=0x4"),
		mk("Left", "deviceid=AA:00:00:00:00:02", feat, "model=AudioAccessory6,1", "tsid=P", "gpn=Living room", "flags=0x4"),
		mk("Right", "deviceid=AA:00:00:00:00:03", feat, "model=AudioAccessory6,1", "tsid=P", "gpn=Living room", "flags=0x2004"),
		mk("attic", "deviceid=AA:00:00:00:00:04", feat, "model=Mac14,2"),
		mk("Printer", "deviceid=AA:00:00:00:00:05", "features=0x0"),
		mk("TV", "deviceid=AA:00:00:00:00:06", feat, "model=AppleTV11,1"),
	} {
		found[d.Name+d.ID] = d
	}
	var got []string
	for _, d := range list(found) {
		got = append(got, d.Name+" "+d.ID[15:])
		if ap := d.addrs(); len(ap) != 1 || ap[0].Addr() != ip {
			t.Errorf("%s: addresses %v", d.Name, ap)
		}
	}
	if want := []string{"attic 04", "Kitchen 01", "Living room 03", "TV 06"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	for model, kind := range map[string]Kind{"AudioAccessory5,1": HomePod, "AppleTV11,1": AppleTV, "Mac14,2": Mac, "MacBookPro18,1": Mac, "iMac21,1": Mac, "One": OtherDevice} {
		if k := (Device{Model: model}).Kind(); k != kind {
			t.Errorf("%s is %v", model, k)
		}
	}
	if a := (Device{Name: "x"}).addrs(); len(a) != 0 {
		t.Error("an address out of nowhere")
	}
}

func TestVolume(t *testing.T) {
	for v, want := range map[float64]float64{0: -144, -1: -144, 0.5: -15, 1: 0, 2: 0} {
		if got := volumeDB(v); got != want {
			t.Errorf("%v is %v dB, not %v", v, got, want)
		}
	}
}
