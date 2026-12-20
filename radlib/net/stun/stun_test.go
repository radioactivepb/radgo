package stun

import (
	"context"
	"encoding/hex"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/v2/internal/testutil"
)

func unhex(s string) []byte {
	s = strings.Join(strings.Fields(s), "")
	b, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}

// RFC 5769 section 2.1.
var sampleRequest = unhex(`
00 01 00 58 21 12 a4 42 b7 e7 a7 01 bc 34 d6 86 fa 87 df ae
80 22 00 10 53 54 55 4e 20 74 65 73 74 20 63 6c 69 65 6e 74
00 24 00 04 6e 00 01 ff 80 29 00 08 93 2f f9 b1 51 26 3b 36
00 06 00 09 65 76 74 6a 3a 68 36 76 59 20 20 20 00 08 00 14
9a ea a7 0c bf d8 cb 56 78 1e f2 b5 b2 d3 f2 49 c1 b5 71 a2
80 28 00 04 e5 7a 3b cf`)

// RFC 5769 section 2.2.
var sampleIPv4Response = unhex(`
01 01 00 3c 21 12 a4 42 b7 e7 a7 01 bc 34 d6 86 fa 87 df ae
80 22 00 0b 74 65 73 74 20 76 65 63 74 6f 72 20 00 20 00 08
00 01 a1 47 e1 12 a6 43 00 08 00 14 2b 91 f5 99 fd 9e 90 c3
8c 74 89 f9 2a f9 ba 53 f0 6b e7 d7 80 28 00 04 c0 7d 4c 96`)

// RFC 5769 section 2.3.
var sampleIPv6Response = unhex(`
01 01 00 48 21 12 a4 42 b7 e7 a7 01 bc 34 d6 86 fa 87 df ae
80 22 00 0b 74 65 73 74 20 76 65 63 74 6f 72 20 00 20 00 14
00 02 a1 47 01 13 a9 fa a5 d3 f1 79 bc 25 f4 b5 be d2 b9 d9
00 08 00 14 a3 82 95 4e 4b e6 7b f1 17 84 c9 7c 82 92 c2 75
bf e3 ed 41 80 28 00 04 c8 fb 0b 4c`)

// RFC 5769 section 2.4 (long-term credentials).
var sampleLongTerm = unhex(`
00 01 00 60 21 12 a4 42 78 ad 34 33 c6 ad 72 c0 29 da 41 2e
00 06 00 12 e3 83 9e e3 83 88 e3 83 aa e3 83 83 e3 82 af e3
82 b9 00 00 00 15 00 1c 66 2f 2f 34 39 39 6b 39 35 34 64 36
4f 4c 33 34 6f 4c 39 46 53 54 76 79 36 34 73 41 00 14 00 0b
65 78 61 6d 70 6c 65 2e 6f 72 67 00 00 08 00 14 f6 70 24 65
6d d6 4a 3e 02 b8 e0 71 2e 85 c9 a2 8c a8 96 66`)

func TestRFC5769Request(t *testing.T) {
	m, err := Parse(sampleRequest)
	if err != nil {
		t.Fatal(err)
	}
	if m.Type != BindingRequest {
		t.Fatalf("type %v", m.Type)
	}
	if u, _ := m.String(AttrUsername); u != "evtj:h6vY" {
		t.Fatalf("username %q", u)
	}
	if p, _ := m.Uint32(AttrPriority); p != 0x6e0001ff {
		t.Fatalf("priority %x", p)
	}
	if err := m.CheckIntegrity([]byte("VOkJxbRl1RmTxUk/WvJxBt")); err != nil {
		t.Fatal(err)
	}
	if err := m.CheckIntegrity([]byte("wrong")); err != ErrIntegrity {
		t.Fatal("bad key accepted")
	}
	if err := m.CheckFingerprint(); err != nil {
		t.Fatal(err)
	}
	// Rebuild byte-exact. The SOFTWARE value has three trailing spaces of
	// padding in the vector; USERNAME is padded with spaces too.
	b := New(m.Type, m.TransactionID)
	b.AddString(AttrSoftware, "STUN test client")
	b.AddUint32(AttrPriority, 0x6e0001ff)
	b.AddUint64(AttrICEControlled, 0x932ff9b151263b36)
	b.b = append(b.b, 0x00, 0x06, 0x00, 0x09)
	b.b = append(b.b, "evtj:h6vY   "...)
	b.setLen()
	b.AddIntegrity([]byte("VOkJxbRl1RmTxUk/WvJxBt")).AddFingerprint()
	if hex.EncodeToString(b.Bytes()) != hex.EncodeToString(sampleRequest) {
		t.Fatalf("rebuild\n%x\n%x", b.Bytes(), sampleRequest)
	}
}

func TestRFC5769Responses(t *testing.T) {
	for _, tc := range []struct {
		raw  []byte
		want string
	}{
		{sampleIPv4Response, "192.0.2.1:32853"},
		{sampleIPv6Response, "[2001:db8:1234:5678:11:2233:4455:6677]:32853"},
	} {
		m, err := Parse(tc.raw)
		if err != nil {
			t.Fatal(err)
		}
		a, err := m.MappedAddress()
		if err != nil || a.String() != tc.want {
			t.Fatalf("addr %v %v", a, err)
		}
		if err := m.CheckIntegrity([]byte("VOkJxbRl1RmTxUk/WvJxBt")); err != nil {
			t.Fatal(err)
		}
		if err := m.CheckFingerprint(); err != nil {
			t.Fatal(err)
		}
		// Round trip the address through the builder.
		b := New(m.Type, m.TransactionID).AddXORAddress(AttrXORMappedAddress, a).Message()
		a2, _ := b.XORAddress(AttrXORMappedAddress)
		if a2 != a {
			t.Fatalf("roundtrip %v", a2)
		}
	}
}

func TestRFC5769LongTerm(t *testing.T) {
	m, err := Parse(sampleLongTerm)
	if err != nil {
		t.Fatal(err)
	}
	// Username "マトリックス", password "TheMatrIX" after SASLprep.
	key := LongTermKey("マトリックス", "example.org", "TheMatrIX")
	if err := m.CheckIntegrity(key); err != nil {
		t.Fatal(err)
	}
	if n, _ := m.String(AttrNonce); n != "f//499k954d6OL34oL9FSTvy64sA" {
		t.Fatalf("nonce %q", n)
	}
}

func TestSHA256Integrity(t *testing.T) {
	key := LongTermKeySHA256("u", "r", "p")
	b := NewRequest(MethodAllocate).AddString(AttrUsername, "u").AddIntegritySHA256(key).AddFingerprint()
	m, err := Parse(b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if err := m.CheckIntegrity(key); err != nil {
		t.Fatal(err)
	}
	if err := m.CheckFingerprint(); err != nil {
		t.Fatal(err)
	}
	m.Raw[24] ^= 1
	if m.CheckIntegrity(key) == nil {
		t.Fatal("tamper accepted")
	}
}

func TestTypeEncoding(t *testing.T) {
	for m := Method(0); m < 0x1000; m += 7 {
		for c := Class(0); c < 4; c++ {
			ty := Type{m, c}
			if typeFrom(ty.value()) != ty {
				t.Fatalf("%v", ty)
			}
		}
	}
	if (Type{MethodBinding, ClassSuccess}).value() != 0x0101 {
		t.Fatal("binding success")
	}
	if (Type{MethodAllocate, ClassError}).value() != 0x0113 {
		t.Fatal("allocate error")
	}
}

func TestErrorCode(t *testing.T) {
	m := NewRequest(MethodAllocate).AddError(438, "Stale Nonce").Message()
	e, err := m.Error()
	if err != nil || e.Code != 438 || e.Reason != "Stale Nonce" {
		t.Fatal(e, err)
	}
}

func TestClientServer(t *testing.T) {
	srv, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	go Serve(srv)
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	c := NewClient(conn)
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(5*time.Second, 20*time.Second))
	defer cancel()
	a, err := c.Bind(ctx, srv.LocalAddr())
	if err != nil {
		t.Fatal(err)
	}
	if a != netip.MustParseAddrPort(conn.LocalAddr().String()) {
		t.Fatalf("mapped %v want %v", a, conn.LocalAddr())
	}
}

func TestRetransmit(t *testing.T) {
	// A server that drops the first two requests.
	srv, _ := net.ListenPacket("udp", "127.0.0.1:0")
	defer srv.Close()
	go func() {
		buf := make([]byte, 1500)
		for i := 0; ; i++ {
			n, addr, err := srv.ReadFrom(buf)
			if err != nil {
				return
			}
			if i < 2 {
				continue
			}
			m, _ := Parse(buf[:n])
			srv.WriteTo(NewResponse(m, ClassSuccess).AddXORAddress(AttrXORMappedAddress, addr.(*net.UDPAddr).AddrPort()).Bytes(), addr)
		}
	}()
	conn, _ := net.ListenPacket("udp", "127.0.0.1:0")
	defer conn.Close()
	c := NewClient(conn)
	c.Transactor().RTO = 20 * time.Millisecond
	defer c.Close()
	if _, err := c.Bind(context.Background(), srv.LocalAddr()); err != nil {
		t.Fatal(err)
	}
	// And a timeout against a silent socket.
	silent, _ := net.ListenPacket("udp", "127.0.0.1:0")
	defer silent.Close()
	c.Transactor().Rc = 2
	c.Transactor().Rm = 2
	if _, err := c.Bind(context.Background(), silent.LocalAddr()); err != ErrTimeout {
		t.Fatal(err)
	}
}

func FuzzParse(f *testing.F) {
	f.Add(sampleRequest)
	f.Add(sampleIPv6Response)
	f.Add(sampleLongTerm)
	f.Fuzz(func(t *testing.T, b []byte) {
		m, err := Parse(b)
		if err != nil {
			return
		}
		m.MappedAddress()
		m.Error()
		m.CheckIntegrity([]byte("k"))
		m.CheckFingerprint()
		m.XORAddress(AttrXORPeerAddress)
		m.Clone()
	})
}
