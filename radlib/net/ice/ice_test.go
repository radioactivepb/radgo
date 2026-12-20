package ice

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"git.radon.win/radon/radgo/radlib/net/stun"
)

func TestParseCandidate(t *testing.T) {
	for _, s := range []string{
		"candidate:842163049 1 udp 1677729535 203.0.113.7 61665 typ srflx raddr 192.168.1.5 rport 61665 generation 0 ufrag sXeD network-id 1 network-cost 10",
		"a=candidate:1 1 UDP 2130706431 9b36eaac-bb2e-49bb-bb78-21c41c499900.local 49152 typ host",
		"candidate:2 1 tcp 1518280447 192.168.1.5 9 typ host tcptype active generation 0",
		"3 1 udp 33562623 198.51.100.1 3478 typ relay raddr 0.0.0.0 rport 0",
	} {
		c, err := ParseCandidate(s)
		if err != nil {
			t.Fatalf("%q: %v", s, err)
		}
		c2, err := ParseCandidate(c.String())
		if err != nil || c2.String() != c.String() {
			t.Fatalf("roundtrip %q -> %q", s, c.String())
		}
	}
	c, _ := ParseCandidate("candidate:1 1 UDP 2130706431 x.local 49152 typ host")
	if !c.IsMDNS() || c.Protocol != "udp" {
		t.Fatal(c)
	}
	for _, bad := range []string{"", "candidate:1 1 udp", "candidate:1 1 udp 1 1.2.3.4 99999 typ host", "candidate:1 1 udp 1 1.2.3.4 1 typ weird", "candidate:1 1 udp 1 1.2.3.4 1 typ host raddr"} {
		if _, err := ParseCandidate(bad); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}

func TestPriority(t *testing.T) {
	if p := Priority(Host, 65535, 1); p != 2130706431 {
		t.Fatalf("host priority %d", p)
	}
	if pairPriority(true, 10, 20) != pairPriority(false, 20, 10) {
		t.Fatal("pair priority not symmetric")
	}
}

// link wires two agents together with trickle signalling.
func link(t *testing.T, ca, cb Config) (*Agent, *Agent) {
	a, err := NewAgent(ca)
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewAgent(cb)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close(); b.Close() })
	a.OnCandidate(func(c *Candidate) {
		if c != nil {
			b.AddRemoteCandidate(*c)
		}
	})
	b.OnCandidate(func(c *Candidate) {
		if c != nil {
			a.AddRemoteCandidate(*c)
		}
	})
	au, ap := a.LocalCredentials()
	bu, bp := b.LocalCredentials()
	a.SetRemoteCredentials(bu, bp)
	b.SetRemoteCredentials(au, ap)
	a.Gather()
	b.Gather()
	return a, b
}

func connectBoth(t *testing.T, a, b *Agent, aCtl, bCtl bool) (*Conn, *Conn) {
	ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(15*time.Second, 60*time.Second))
	defer cancel()
	type res struct {
		c   *Conn
		err error
	}
	ch := make(chan res, 1)
	go func() {
		c, err := b.Connect(ctx, bCtl)
		ch <- res{c, err}
	}()
	ca, err := a.Connect(ctx, aCtl)
	if err != nil {
		t.Fatal("a:", err)
	}
	r := <-ch
	if r.err != nil {
		t.Fatal("b:", r.err)
	}
	return ca, r.c
}

func pingPong(t *testing.T, x, y *Conn) {
	for i := 0; i < 50; i++ {
		msg := []byte(fmt.Sprintf("packet %d", i))
		if _, err := x.Write(msg); err != nil {
			t.Fatal(err)
		}
		y.SetReadDeadline(time.Now().Add(3 * time.Second))
		buf := make([]byte, 1500)
		n, err := y.Read(buf)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(buf[:n], msg) {
			t.Fatalf("got %q want %q", buf[:n], msg)
		}
		x, y = y, x
	}
}

func loopCfg() Config {
	return Config{IncludeLoopback: true, Interface: func(i *net.Interface) bool { return i.Flags&net.FlagLoopback != 0 }}
}

func TestConnect(t *testing.T) {
	a, b := link(t, loopCfg(), loopCfg())
	x, y := connectBoth(t, a, b, true, false)
	pingPong(t, x, y)
	if a.State() != StateConnected || b.State() != StateConnected {
		t.Fatal(a.State(), b.State())
	}
	if _, _, ok := a.SelectedPair(); !ok {
		t.Fatal("no selected pair")
	}
}

func TestRoleConflict(t *testing.T) {
	a, b := link(t, loopCfg(), loopCfg())
	x, y := connectBoth(t, a, b, true, true)
	if a.Controlling() == b.Controlling() {
		t.Fatal("role conflict not resolved")
	}
	pingPong(t, x, y)
}

func TestBothControlled(t *testing.T) {
	a, b := link(t, loopCfg(), loopCfg())
	x, y := connectBoth(t, a, b, false, false)
	pingPong(t, x, y)
}

func TestLateCandidates(t *testing.T) {
	// Connect is called before any candidate is exchanged: trickle.
	ca, cb := loopCfg(), loopCfg()
	a, _ := NewAgent(ca)
	b, _ := NewAgent(cb)
	defer a.Close()
	defer b.Close()
	au, ap := a.LocalCredentials()
	bu, bp := b.LocalCredentials()
	a.SetRemoteCredentials(bu, bp)
	b.SetRemoteCredentials(au, ap)
	var aCands, bCands []Candidate
	doneA, doneB := make(chan bool), make(chan bool)
	a.OnCandidate(func(c *Candidate) {
		if c == nil {
			close(doneA)
			return
		}
		aCands = append(aCands, *c)
	})
	b.OnCandidate(func(c *Candidate) {
		if c == nil {
			close(doneB)
			return
		}
		bCands = append(bCands, *c)
	})
	a.Gather()
	b.Gather()
	<-doneA
	<-doneB
	go func() {
		time.Sleep(300 * time.Millisecond)
		for _, c := range aCands {
			b.AddRemoteCandidate(c)
		}
		time.Sleep(200 * time.Millisecond)
		for _, c := range bCands {
			a.AddRemoteCandidate(c)
		}
	}()
	x, y := connectBoth(t, a, b, true, false)
	pingPong(t, x, y)
}

func TestMDNSCandidates(t *testing.T) {
	testutil.SkipIfNoLocalNetwork(t)
	ca, cb := loopCfg(), loopCfg()
	ca.MDNS, cb.MDNS = MDNSGather, MDNSGather
	a, b := link(t, ca, cb)
	time.Sleep(200 * time.Millisecond)
	for _, c := range a.LocalCandidates() {
		if c.Type == Host && !c.IsMDNS() {
			t.Skip("mDNS responder unavailable; host candidate not hidden")
		}
	}
	x, y := connectBoth(t, a, b, true, false)
	pingPong(t, x, y)
}

func TestSrflxGathering(t *testing.T) {
	srv, _ := net.ListenPacket("udp4", "127.0.0.1:0")
	defer srv.Close()
	// A fake STUN server that reports a different mapped port, as a NAT
	// would.
	go func() {
		buf := make([]byte, 1500)
		for {
			n, from, err := srv.ReadFrom(buf)
			if err != nil {
				return
			}
			m, err := stun.Parse(buf[:n])
			if err != nil {
				continue
			}
			ap := from.(*net.UDPAddr).AddrPort()
			mapped := net.UDPAddrFromAddrPort(ap)
			mapped.Port++
			srv.WriteTo(stun.NewResponse(m, stun.ClassSuccess).AddXORAddress(stun.AttrXORMappedAddress, mapped.AddrPort()).Bytes(), from)
		}
	}()
	cfg := loopCfg()
	cfg.Servers = []Server{{URLs: []string{"stun:" + srv.LocalAddr().String()}}}
	a, _ := NewAgent(cfg)
	defer a.Close()
	done := make(chan bool)
	a.OnCandidate(func(c *Candidate) {
		if c == nil {
			close(done)
		}
	})
	a.Gather()
	<-done
	found := false
	for _, c := range a.LocalCandidates() {
		if c.Type == ServerReflexive && c.RelatedAddress == "127.0.0.1" {
			found = true
		}
	}
	if !found {
		t.Fatalf("no srflx candidate: %v", a.LocalCandidates())
	}
}

func TestFailure(t *testing.T) {
	cfg := loopCfg()
	cfg.FailedTimeout = 500 * time.Millisecond
	a, _ := NewAgent(cfg)
	defer a.Close()
	a.SetRemoteCredentials("abcd", "0123456789012345678901")
	a.Gather()
	// A remote candidate that never answers.
	silent, _ := net.ListenPacket("udp4", "127.0.0.1:0")
	defer silent.Close()
	c, _ := ParseCandidate(fmt.Sprintf("candidate:1 1 udp 2130706431 127.0.0.1 %d typ host", silent.LocalAddr().(*net.UDPAddr).Port))
	a.AddRemoteCandidate(c)
	a.checkTr.RTO = 10 * time.Millisecond
	a.checkTr.Rm = 2
	ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(10*time.Second, 40*time.Second))
	defer cancel()
	if _, err := a.Connect(ctx, true); err != ErrFailed {
		t.Fatalf("err %v", err)
	}
}

func TestDisconnect(t *testing.T) {
	ca, cb := loopCfg(), loopCfg()
	ca.KeepaliveInterval, cb.KeepaliveInterval = 50*time.Millisecond, 50*time.Millisecond
	ca.DisconnectedTimeout = 300 * time.Millisecond
	a, b := link(t, ca, cb)
	states := make(chan State, 10)
	a.OnStateChange(func(s State) { states <- s })
	connectBoth(t, a, b, true, false)
	b.Close()
	deadline := time.After(testutil.Scale(5 * time.Second))
	for {
		select {
		case s := <-states:
			if s == StateDisconnected {
				return
			}
		case <-deadline:
			t.Fatal("never disconnected")
		}
	}
}

func FuzzParseCandidate(f *testing.F) {
	f.Add("candidate:842163049 1 udp 1677729535 203.0.113.7 61665 typ srflx raddr 192.168.1.5 rport 61665 generation 0")
	f.Fuzz(func(t *testing.T, s string) {
		c, err := ParseCandidate(s)
		if err != nil {
			return
		}
		if _, err := ParseCandidate(c.String()); err != nil {
			t.Fatalf("%q -> %q: %v", s, c.String(), err)
		}
	})
}
