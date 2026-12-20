package turn

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"git.radon.win/radon/radgo/radlib/net/stun"
)

// testServer is a small UDP TURN server for hermetic tests: one user,
// nonce rotation on demand, permissions and channels without expiry.
type testServer struct {
	t         *testing.T
	pc        net.PacketConn
	mu        sync.Mutex
	nonce     string
	allocs    map[string]*testAlloc // by client address
	staleNext bool
}

type testAlloc struct {
	client   net.Addr
	relay    net.PacketConn
	perms    map[netip.Addr]bool
	channels map[uint16]netip.AddrPort
	chanOf   map[netip.AddrPort]uint16
}

const realm = "radlib"

func newTestServer(t *testing.T) *testServer {
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &testServer{t: t, pc: pc, nonce: "n1", allocs: map[string]*testAlloc{}}
	go s.serve()
	t.Cleanup(func() {
		pc.Close()
		s.mu.Lock()
		for _, a := range s.allocs {
			a.relay.Close()
		}
		s.mu.Unlock()
	})
	return s
}

func (s *testServer) serve() {
	buf := make([]byte, 65536)
	key := stun.LongTermKey("user", realm, "pass")
	for {
		n, from, err := s.pc.ReadFrom(buf)
		if err != nil {
			return
		}
		b := buf[:n]
		s.mu.Lock()
		a := s.allocs[from.String()]
		s.mu.Unlock()
		if b[0]&0xc0 == 0x40 {
			if a == nil {
				continue
			}
			num := binary.BigEndian.Uint16(b)
			l := int(binary.BigEndian.Uint16(b[2:]))
			s.mu.Lock()
			peer, ok := a.channels[num]
			s.mu.Unlock()
			if ok && 4+l <= len(b) {
				a.relay.WriteTo(b[4:4+l], net.UDPAddrFromAddrPort(peer))
			}
			continue
		}
		m, err := stun.Parse(b)
		if err != nil {
			continue
		}
		if m.Type.Class == stun.ClassIndication && m.Type.Method == stun.MethodSend {
			peer, err := m.XORAddress(stun.AttrXORPeerAddress)
			data, _ := m.Get(stun.AttrData)
			s.mu.Lock()
			okp := a != nil && a.perms[peer.Addr()]
			s.mu.Unlock()
			if err == nil && okp {
				a.relay.WriteTo(data, net.UDPAddrFromAddrPort(peer))
			}
			continue
		}
		if m.Type.Class != stun.ClassRequest {
			continue
		}
		reply := func(b *stun.Builder) { s.pc.WriteTo(b.Bytes(), from) }
		s.mu.Lock()
		nonce, stale := s.nonce, s.staleNext
		s.staleNext = false
		s.mu.Unlock()
		if !m.Has(stun.AttrMessageIntegrity) {
			reply(stun.NewResponse(m, stun.ClassError).AddError(401, "Unauthorized").
				AddString(stun.AttrRealm, realm).AddString(stun.AttrNonce, nonce))
			continue
		}
		if err := m.CheckIntegrity(key); err != nil {
			reply(stun.NewResponse(m, stun.ClassError).AddError(401, "Unauthorized").
				AddString(stun.AttrRealm, realm).AddString(stun.AttrNonce, nonce))
			continue
		}
		if got, _ := m.String(stun.AttrNonce); got != nonce || stale {
			s.mu.Lock()
			s.nonce += "x"
			nonce = s.nonce
			s.mu.Unlock()
			reply(stun.NewResponse(m, stun.ClassError).AddError(438, "Stale Nonce").
				AddString(stun.AttrRealm, realm).AddString(stun.AttrNonce, nonce))
			continue
		}
		ok := stun.NewResponse(m, stun.ClassSuccess)
		switch m.Type.Method {
		case stun.MethodAllocate:
			if a != nil {
				reply(stun.NewResponse(m, stun.ClassError).AddError(437, "Allocation Mismatch"))
				continue
			}
			relay, _ := net.ListenPacket("udp4", "127.0.0.1:0")
			a = &testAlloc{client: from, relay: relay, perms: map[netip.Addr]bool{},
				channels: map[uint16]netip.AddrPort{}, chanOf: map[netip.AddrPort]uint16{}}
			s.mu.Lock()
			s.allocs[from.String()] = a
			s.mu.Unlock()
			go s.relayLoop(a)
			ok.AddXORAddress(stun.AttrXORRelayedAddress, relay.LocalAddr().(*net.UDPAddr).AddrPort())
			ok.AddXORAddress(stun.AttrXORMappedAddress, from.(*net.UDPAddr).AddrPort())
			ok.AddUint32(stun.AttrLifetime, 600)
		case stun.MethodRefresh:
			lt, _ := m.Uint32(stun.AttrLifetime)
			ok.AddUint32(stun.AttrLifetime, lt)
		case stun.MethodCreatePermission:
			s.mu.Lock()
			for _, at := range m.Attributes {
				if at.Type == stun.AttrXORPeerAddress {
					p, _ := m.XORAddress(stun.AttrXORPeerAddress)
					a.perms[p.Addr()] = true
				}
			}
			s.mu.Unlock()
		case stun.MethodChannelBind:
			v, _ := m.Get(stun.AttrChannelNumber)
			peer, _ := m.XORAddress(stun.AttrXORPeerAddress)
			num := binary.BigEndian.Uint16(v)
			s.mu.Lock()
			a.channels[num] = peer
			a.chanOf[peer] = num
			a.perms[peer.Addr()] = true
			s.mu.Unlock()
		}
		ok.AddIntegrity(key)
		reply(ok)
	}
}

func (s *testServer) relayLoop(a *testAlloc) {
	buf := make([]byte, 65536)
	for {
		n, from, err := a.relay.ReadFrom(buf)
		if err != nil {
			return
		}
		peer := from.(*net.UDPAddr).AddrPort()
		s.mu.Lock()
		okp := a.perms[peer.Addr()]
		num, bound := a.chanOf[peer]
		s.mu.Unlock()
		if !okp {
			continue
		}
		if bound {
			b := make([]byte, 4+n)
			binary.BigEndian.PutUint16(b, num)
			binary.BigEndian.PutUint16(b[2:], uint16(n))
			copy(b[4:], buf[:n])
			s.pc.WriteTo(b, a.client)
			continue
		}
		msg := stun.New(stun.Type{Method: stun.MethodData, Class: stun.ClassIndication}, stun.NewTransactionID()).
			AddXORAddress(stun.AttrXORPeerAddress, peer).Add(stun.AttrData, buf[:n])
		s.pc.WriteTo(msg.Bytes(), a.client)
	}
}

// exercise allocates on server, then echoes through a local UDP peer.
func exercise(t *testing.T, cfg Config) {
	ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(10*time.Second, 40*time.Second))
	defer cancel()
	r, err := Allocate(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if !r.RelayedAddr().IsValid() {
		t.Fatal("no relayed address")
	}
	peer, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	go func() {
		buf := make([]byte, 2000)
		for {
			n, from, err := peer.ReadFrom(buf)
			if err != nil {
				return
			}
			peer.WriteTo(append([]byte("echo:"), buf[:n]...), from)
		}
	}()
	buf := make([]byte, 2000)
	// Enough packets that the channel binding completes part way through.
	for i := 0; i < 20; i++ {
		msg := []byte(strings.Repeat("x", i*37))
		if _, err := r.WriteTo(msg, peer.LocalAddr()); err != nil {
			t.Fatal(err)
		}
		r.SetReadDeadline(time.Now().Add(3 * time.Second))
		n, from, err := r.ReadFrom(buf)
		if err != nil {
			t.Fatalf("packet %d: %v", i, err)
		}
		if !bytes.Equal(buf[:n], append([]byte("echo:"), msg...)) {
			t.Fatalf("packet %d: got %q", i, buf[:n])
		}
		if from.String() != peer.LocalAddr().String() {
			t.Fatalf("from %v", from)
		}
		time.Sleep(5 * time.Millisecond)
	}
	r.mu.Lock()
	bound := false
	for _, c := range r.channels {
		bound = bound || c.bound
	}
	r.mu.Unlock()
	if !bound {
		t.Error("channel never bound")
	}
}

func TestHermetic(t *testing.T) {
	s := newTestServer(t)
	exercise(t, Config{Server: s.pc.LocalAddr().String(), Username: "user", Password: "pass"})
}

func TestStaleNonce(t *testing.T) {
	s := newTestServer(t)
	s.mu.Lock()
	s.staleNext = true
	s.mu.Unlock()
	exercise(t, Config{Server: s.pc.LocalAddr().String(), Username: "user", Password: "pass"})
}

func TestBadPassword(t *testing.T) {
	s := newTestServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(5*time.Second, 20*time.Second))
	defer cancel()
	_, err := Allocate(ctx, Config{Server: s.pc.LocalAddr().String(), Username: "user", Password: "nope"})
	if err != ErrAuth {
		t.Fatalf("err %v", err)
	}
}

func TestReadDeadline(t *testing.T) {
	s := newTestServer(t)
	r, err := Allocate(context.Background(), Config{Server: s.pc.LocalAddr().String(), Username: "user", Password: "pass"})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	r.SetReadDeadline(time.Now().Add(20 * time.Millisecond))
	_, _, err = r.ReadFrom(make([]byte, 10))
	if ne, ok := err.(net.Error); !ok || !ne.Timeout() {
		t.Fatalf("err %v", err)
	}
}

// startPion runs the Pion reference TURN server when RADLIB_PION is set.
func startPion(t *testing.T) string {
	bin := os.Getenv("RADLIB_PION")
	if bin == "" {
		t.Skip("RADLIB_PION not set (build internal/interop/pion)")
	}
	cmd := exec.Command(bin, "turnserver")
	stdin, _ := cmd.StdinPipe()
	out, _ := cmd.StdoutPipe()
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stdin.Close(); cmd.Wait() })
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "READY ") {
		t.Fatalf("pion: %q %v", line, err)
	}
	return strings.TrimSpace(line[6:])
}

func TestPionUDP(t *testing.T) {
	addr := startPion(t)
	exercise(t, Config{Server: addr, Username: "user", Password: "pass"})
}

func TestPionTCP(t *testing.T) {
	addr := startPion(t)
	exercise(t, Config{Server: addr, Network: "tcp", Username: "user", Password: "pass"})
}
