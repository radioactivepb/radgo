package airplay

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/net/mdns"
)

// stranger is a way to send from an address that is not the speaker's.
func stranger(t *testing.T, to *net.UDPConn) *net.UDPConn {
	t.Helper()
	network, from, host := "udp6", (*net.UDPAddr)(nil), net.IPv6loopback
	if runtime.GOOS == "windows" { // the speaker listens on 127.0.0.1 alone there
		network, from, host = "udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 2)}, net.IPv4(127, 0, 0, 1)
	}
	u, err := net.DialUDP(network, from, &net.UDPAddr{IP: host, Port: int(udpPort(to))})
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { _ = u.Close() })
	return u
}

// TestStrangerAsksTime: a question for NTP time once counted as one of the
// speaker for PTP, and one that keeps its own clock was no longer followed.
func TestStrangerAsksTime(t *testing.T) {
	r := newReceiver(t)
	s := NewSender(NewIdentity(), &Options{ClockPorts: noPorts})
	defer s.Close()
	sp := connectTo(t, s, r, 0)
	q := make([]byte, 32)
	q[0], q[1] = 0x80, 0xd2
	ask := func(u *net.UDPConn) (answered bool) {
		_, _ = u.Write(q)
		_ = u.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
		_, err := u.Read(make([]byte, 64))
		return err == nil
	}
	if ask(stranger(t, sp.timing)) {
		t.Error("a stranger was told the time")
	}
	u, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: int(udpPort(sp.timing))})
	if err != nil {
		t.Fatal(err)
	}
	defer u.Close()
	if !ask(u) {
		t.Error("the speaker was not told the time")
	}

	p := newReceiver(t)
	p.model, p.ptp = "AudioAccessory11,1", newPTPListener(t)
	s, _ = ptpSender(t, p.ptp, Options{})
	sp = connectTo(t, s, p, 0)
	n := sp.clockAsks.Load()
	u, err = net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: int(udpPort(sp.timing))})
	if err != nil {
		t.Fatal(err)
	}
	defer u.Close()
	if ask(u); sp.clockAsks.Load() != n {
		t.Error("an NTP question counts for PTP")
	}
}

// TestStrangerAsksResend: one could use up all that is sent again in a second.
func TestStrangerAsksResend(t *testing.T) {
	r := newReceiver(t)
	s := NewSender(NewIdentity(), &Options{Live: true, Delay: time.Second, ClockPorts: noPorts})
	defer s.Close()
	feed(t, s)
	sp := connectTo(t, s, r, 0)
	r.waitFor("sound", func() bool { return len(r.frames) > 100 })
	u := stranger(t, sp.ctl)
	q := []byte{0x80, 0xd5, 0, 1, 0, 0, 0, 0}
	binary.BigEndian.PutUint16(q[6:], 65535)
	before := sp.resent.Load() + sp.missed.Load()
	for range 10 {
		_, _ = u.Write(q)
	}
	time.Sleep(200 * time.Millisecond)
	if n := sp.resent.Load() + sp.missed.Load() - before; n != 0 {
		t.Errorf("%d packets for a stranger", n)
	}
}

// TestCloseWhileConnecting: Connect once opened the clock's ports again.
func TestCloseWhileConnecting(t *testing.T) {
	var opened atomic.Int64
	s := NewSender(NewIdentity(), &Options{ClockPorts: func() (_, _ *net.UDPConn, err error) {
		opened.Add(1)
		return noPorts()
	}})
	_ = s.Close()
	if _, err := s.clockPTP(); !errors.Is(err, ErrClosed) || opened.Load() != 0 {
		t.Errorf("%v, opened %d times", err, opened.Load())
	}
}

// TestBadAnswers: what a speaker that talks nonsense or hangs up gives.
func TestBadAnswers(t *testing.T) {
	for answer, want := range map[string]error{
		"":                         ErrUnreachable,
		"RTSP/1.0 200":             ErrUnreachable,
		strings.Repeat("A", 1<<16): ErrProtocol,
		"what?\r\n\r\n":            ErrProtocol,
		"RTSP/1.0 200 OK\r\n\r\n":  ErrProtocol,
		"RTSP/1.0 200 OK\r\nContent-Length: 1000000\r\n\r\n": ErrProtocol,
		"RTSP/1.0 403 No\r\n\r\n":                            ErrRefused,
	} {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			defer ln.Close()
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_, _ = c.Read(make([]byte, 4096))
			_, _ = c.Write([]byte(answer))
			_ = c.(*net.TCPConn).CloseWrite()
			_, _ = c.Read(make([]byte, 1))
			_ = c.Close()
		}()
		ap := ln.Addr().(*net.TCPAddr).AddrPort()
		s := NewSender(NewIdentity(), &Options{ClockPorts: noPorts})
		_, err = s.Connect(context.Background(), Device{ID: "02:00:00:00:00:02", Addrs: []netip.Addr{ap.Addr()}, Port: ap.Port(), Features: featAudio | featCorePairing}, nil)
		if !errors.Is(err, want) {
			t.Errorf("%.40q: %v", answer, err)
		}
		_ = s.Close()
	}
}

// TestBrowseManyNames has names that come and go and that nobody answers for.
func TestBrowseManyNames(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	events, out := make(chan mdns.BrowseEvent), make(chan []Device, 1)
	var looking atomic.Int64
	go browse(ctx, events, out, func(c context.Context, instance, _ string) (mdns.Service, error) {
		if instance == "Real" {
			return mdns.Service{Instance: instance, Port: 7000, Addrs: []netip.Addr{netip.MustParseAddr("192.0.2.1")}, Text: []string{"deviceid=02:00:00:00:00:01", "features=0x4A7FCFD5,0x174FDE"}}, nil
		}
		looking.Add(1)
		defer looking.Add(-1)
		<-c.Done()
		return mdns.Service{}, mdns.ErrNotFound
	})
	for range 5 {
		for _, gone := range []bool{false, true} {
			for i := range 200 {
				events <- mdns.BrowseEvent{Instance: fmt.Sprint("x", i), Service: service, Removed: gone}
			}
		}
	}
	events <- mdns.BrowseEvent{Instance: "Real", Service: service}
	late := time.After(5 * time.Second)
	for {
		select {
		case l := <-out:
			if len(l) == 0 {
				continue
			}
		case <-late:
			t.Error("the speaker is not shown")
		}
		break
	}
	time.Sleep(50 * time.Millisecond)
	if n := looking.Load(); n != 0 {
		t.Errorf("%d lookups of names that are gone", n)
	}
}

func TestStrangeAddresses(t *testing.T) {
	var all []netip.Addr
	for _, a := range []string{"127.0.0.1", "::1", "::ffff:127.0.0.1", "0.0.0.0", "::", "224.0.0.251", "ff02::fb", "255.255.255.255", "192.0.2.1", "2001:db8::1"} {
		all = append(all, netip.MustParseAddr(a))
	}
	if got := parseDevice(mdns.Service{Addrs: all}).Addrs; len(got) != 2 || got[0] != all[8] || got[1] != all[9] {
		t.Errorf("got %v", got)
	}
}

// TestSameAddressTwice: when one of two speakers with the same address went, or
// failed to connect, the other lost its clock and fell silent.
func TestSameAddressTwice(t *testing.T) {
	a, b := newReceiver(t), newReceiver(t)
	a.model, a.ptp = "AudioAccessory11,1", newPTPListener(t)
	b.model, b.ptp = a.model, a.ptp
	s, clk := ptpSender(t, a.ptp, Options{})
	stop := askTimes(t, clk)
	first, second := connectTo(t, s, a, 0), connectTo(t, s, b, 0)
	for _, sp := range []*Speaker{first, second} {
		if !sp.settled() {
			t.Error("a speaker does not get the questions for the time")
		}
	}
	_ = second.Close()
	n := first.clockAsks.Load()
	time.Sleep(200 * time.Millisecond)
	if first.clockAsks.Load() == n {
		t.Error("the first speaker has no clock any more")
	}
	stop()
	_ = first.Close()
	clk.mu.Lock()
	defer clk.mu.Unlock()
	if len(clk.peers) != 0 {
		t.Errorf("%d addresses left", len(clk.peers))
	}
}
