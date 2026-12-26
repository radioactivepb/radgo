package homekit

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net"
	"os"
	"strings"
	"testing"
	"testing/iotest"
	"time"
)

const testPIN = "123-45-678"

func unhex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestSRPVector(t *testing.T) {
	raw, err := os.ReadFile("testdata/srp.json")
	if err != nil {
		t.Fatal(err)
	}

	var m map[string]string
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}

	c, err := newSRP(m["user"], m["password"], unhex(t, m["salt"]), unhex(t, m["B"]), bytes.NewReader(unhex(t, m["a"])))
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range []struct {
		name string
		got  []byte
	}{{"A", c.public}, {"K", c.key}, {"M1", c.proof}, {"M2", c.expect}} {
		if g := hex.EncodeToString(x.got); g != m[x.name] {
			t.Errorf("%s = %s\nwant %s", x.name, g, m[x.name])
		}
	}
}

// A secret whose A has a leading zero byte is passed over: implementations
// disagree on how to hash it.
func TestSRPLeadingZero(t *testing.T) {
	one := append(make([]byte, 31), 1) // A = 5
	b := new(big.Int).Exp(srpG, big.NewInt(12345), srpN).Bytes()
	good := bytes.Repeat([]byte{7}, 32)
	c, err := newSRP(srpUser, testPIN, []byte("salt"), b, bytes.NewReader(append(one, good...)))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.public) != srpLen {
		t.Errorf("A has %d bytes", len(c.public))
	}
}

func TestSRPBadKeys(t *testing.T) {
	over := new(big.Int).Add(srpN, big.NewInt(1))
	x := number(hash512([]byte("salt"), hash512([]byte(srpUser+":"+testPIN))))
	k := number(hash512(srpN.Bytes(), srpPad(srpG)))
	zero := k.Mul(k, new(big.Int).Exp(srpG, x, srpN)).Mod(k, srpN) // makes S 0
	for name, b := range map[string][]byte{
		"empty": nil, "zero": make([]byte, srpLen), "N": srpN.Bytes(), "N+1": over.Bytes(),
		"long": append([]byte{0}, make([]byte, srpLen)...), "S=0": zero.Bytes(),
	} {
		if _, err := newSRP(srpUser, testPIN, []byte("salt"), b, zeroes{1}); !errors.Is(err, ErrProtocol) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, salt := range [][]byte{nil, make([]byte, 65)} {
		if _, err := newSRP(srpUser, testPIN, salt, []byte{5}, zeroes{1}); !errors.Is(err, ErrProtocol) {
			t.Errorf("salt of %d: %v", len(salt), err)
		}
	}
}

type zeroes struct{ b byte }

func (z zeroes) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = z.b
	}
	return len(p), nil
}

func TestPairAndVerify(t *testing.T) {
	ctx := context.Background()
	a := newAccessory(testPIN)
	id := NewIdentity("")
	peer, err := Setup(ctx, a.setup, testPIN, id)
	if err != nil {
		t.Fatal(err)
	}
	if peer.ID != a.id || !a.paired[id.ID].Equal(id.Key.Public()) {
		t.Fatalf("paired as %+v", peer)
	}
	// Both come back from storage.
	var id2 Identity
	var peer2 Peer
	for in, out := range map[any]any{id: &id2, peer: &peer2} {
		b, err := json.Marshal(in)
		if err == nil {
			err = json.Unmarshal(b, out)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	s, err := Verify(ctx, a.verify, &id2, &peer2)
	if err != nil {
		t.Fatal(err)
	}
	checkConn(t, s, a.verified)

	if _, err := Verify(ctx, a.verify, NewIdentity(""), peer); !errors.Is(err, ErrAuth) {
		t.Errorf("as someone else: %v", err)
	}
	if _, err := Verify(ctx, newAccessory(testPIN).verify, id, peer); !errors.Is(err, ErrAuth) {
		t.Errorf("with another accessory: %v", err)
	}
	if _, err := Setup(ctx, a.setup, "123-45-679", id); !errors.Is(err, ErrAuth) {
		t.Errorf("wrong PIN: %v", err)
	}
}

func TestTransient(t *testing.T) {
	a := newAccessory(TransientPIN)
	s, err := SetupTransient(context.Background(), a.setup, TransientPIN)
	if err != nil {
		t.Fatal(err)
	}
	if !a.transient {
		t.Error("the transient flag was not sent")
	}
	checkConn(t, s, a.session)
}

// An accessory without the PIN can't pretend to have it.
func TestFalseAccessory(t *testing.T) {
	a := newAccessory(testPIN)
	a.change = func(state byte, b []byte) []byte {
		if state == 4 {
			b[len(b)-1] ^= 1
		}
		return b
	}
	if _, err := Setup(context.Background(), a.setup, testPIN, NewIdentity("")); !errors.Is(err, ErrAuth) {
		t.Errorf("got %v", err)
	}
	a.change = func(state byte, b []byte) []byte { return tlvEncode(tlvItem{tlvState, []byte{state}}) }
	if _, err := SetupTransient(context.Background(), a.setup, testPIN); !errors.Is(err, ErrProtocol) {
		t.Errorf("without a key: %v", err)
	}
}

func TestErrorCodes(t *testing.T) {
	for code, want := range map[byte]error{
		1: ErrRefused, 2: ErrAuth, 3: ErrTooManyTries, 4: ErrTooManyPeers, 5: ErrTooManyTries, 6: ErrRefused, 7: ErrBusy, 99: ErrRefused,
	} {
		_, err := SetupTransient(context.Background(), func(context.Context, []byte) ([]byte, error) { return fail(2, code), nil }, "1")
		if !errors.Is(err, want) || want != ErrAuth && !errors.Is(err, ErrRefused) {
			t.Errorf("code %d: %v", code, err)
		}
	}
	mine := errors.New("status 470")
	_, err := SetupTransient(context.Background(), func(context.Context, []byte) ([]byte, error) { return nil, mine }, "1")
	if !errors.Is(err, mine) {
		t.Errorf("got %v", err)
	}
}

func TestBadArguments(t *testing.T) {
	ctx := context.Background()
	post := func(context.Context, []byte) ([]byte, error) { t.Error("sent something"); return nil, io.EOF }
	id := NewIdentity("x")
	for _, bad := range []*Identity{nil, {}, {ID: "x"}, {Key: id.Key}, {ID: strings.Repeat("x", 256), Key: id.Key}} {
		if _, err := Setup(ctx, post, "1", bad); err == nil {
			t.Errorf("Setup took %+v", bad)
		}
		if _, err := Verify(ctx, post, bad, &Peer{Key: make([]byte, 32)}); err == nil {
			t.Errorf("Verify took %+v", bad)
		}
	}
	for _, bad := range []*Peer{nil, {}, {Key: make([]byte, 31)}} {
		if _, err := Verify(ctx, post, id, bad); err == nil {
			t.Errorf("Verify took %+v", bad)
		}
	}
}

// Every answer, cut off anywhere or with any byte changed, is an error or
// harmless, and never a panic.
func TestDamagedAnswers(t *testing.T) {
	ctx := context.Background()
	id := NewIdentity("me")
	a := newAccessory("1")
	peer, err := Setup(ctx, a.setup, "1", id)
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range []byte{2, 6} {
		size := 0
		a.change = func(s byte, b []byte) []byte {
			if s == state {
				size = len(b)
			}
			return b
		}
		run := func() error {
			if state == 6 {
				_, err := Setup(ctx, a.setup, "1", id)
				return err
			}
			_, err := Verify(ctx, a.verify, id, peer)
			return err
		}
		if err := run(); err != nil {
			t.Fatal(err)
		}
		step := 1
		if state == 6 {
			step = 11 // SRP takes a while
		}
		for i := 0; i < size; i += step {
			a.change = func(s byte, b []byte) []byte {
				if s == state {
					return b[:i]
				}
				return b
			}
			if run() == nil {
				t.Errorf("state %d cut to %d bytes was taken", state, i)
			}
			a.change = func(s byte, b []byte) []byte {
				if s == state {
					b[i] ^= 0x41
				}
				return b
			}
			if run() == nil {
				t.Errorf("state %d with byte %d changed was taken", state, i)
			}
		}
	}
}

// What is inside the encrypted answers is checked too: only an accessory
// with the secret can send it, but it may be another one than it says.
func TestBadSignatures(t *testing.T) {
	ctx := context.Background()
	id := NewIdentity("me")
	a := newAccessory("1")
	peer, err := Setup(ctx, a.setup, "1", id)
	if err != nil {
		t.Fatal(err)
	}
	for name, f := range map[string]func([]tlvItem) []tlvItem{
		"signature":    func(i []tlvItem) []tlvItem { i[len(i)-1].v[3] ^= 1; return i },
		"no signature": func(i []tlvItem) []tlvItem { return i[:len(i)-1] },
		"another name": func(i []tlvItem) []tlvItem { i[0].v = []byte("other"); return i },
		"nothing":      func([]tlvItem) []tlvItem { return nil },
	} {
		a.inner = func(_ byte, items []tlvItem) []tlvItem { return f(items) }
		if _, err := Setup(ctx, a.setup, "1", id); !errors.Is(err, ErrProtocol) {
			t.Errorf("%s: Setup: %v", name, err)
		}
		if _, err := Verify(ctx, a.verify, id, peer); !errors.Is(err, ErrAuth) {
			t.Errorf("%s: Verify: %v", name, err)
		}
	}
}

func TestLowOrderKey(t *testing.T) {
	id := NewIdentity("me")
	post := func(context.Context, []byte) ([]byte, error) {
		return tlvEncode(tlvItem{tlvState, []byte{2}}, tlvItem{tlvPublicKey, make([]byte, 32)}, tlvItem{tlvEncrypted, make([]byte, 80)}), nil
	}
	if _, err := Verify(context.Background(), post, id, &Peer{Key: make([]byte, 32)}); !errors.Is(err, ErrProtocol) {
		t.Errorf("got %v", err)
	}
}

func TestTLV(t *testing.T) {
	long := bytes.Repeat([]byte("abc"), 200)
	full := long[:510] // ends in a full item
	b := tlvEncode(tlvItem{1, long}, tlvItem{2, nil}, tlvItem{3, full}, tlvItem{4, []byte{9}})
	m, err := tlvDecode(b)
	if err != nil || !bytes.Equal(m[1], long) || len(m[2]) != 0 || !bytes.Equal(m[3], full) || m[4][0] != 9 {
		t.Errorf("%v %v", m, err)
	}
	for name, b := range map[string][]byte{
		"twice": {1, 1, 0, 1, 1, 0}, "no length": {1}, "short": {1, 2, 0}, "large": make([]byte, maxMessage+2),
	} {
		if _, err := tlvDecode(b); !errors.Is(err, ErrProtocol) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func FuzzTLV(f *testing.F) {
	f.Add([]byte{6, 1, 2, 3, 2, 1, 2})
	f.Fuzz(func(t *testing.T, b []byte) {
		m, err := tlvDecode(b)
		if err != nil {
			return
		}
		n := 0
		for _, v := range m {
			n += len(v)
		}
		if n > len(b) {
			t.Errorf("%d bytes out of %d", n, len(b))
		}
	})
}

// FuzzVerify answers Verify's first message with anything.
func FuzzVerify(f *testing.F) {
	id := NewIdentity("me")
	peer := &Peer{Key: ed25519.PublicKey(id.Key[32:])}
	f.Add([]byte{6, 1, 2})
	f.Fuzz(func(t *testing.T, b []byte) {
		if _, err := Verify(context.Background(), func(context.Context, []byte) ([]byte, error) { return b, nil }, id, peer); err == nil {
			t.Error("verified")
		}
	})
}

// checkConn talks over the channels between the two sides of a session.
func checkConn(t *testing.T, mine, theirs *Session) {
	t.Helper()
	for _, ch := range []Channel{Control, AirPlayEvents} {
		p, q := net.Pipe()
		a, b := mine.Conn(p, ch), theirs.Conn(q, other(ch))
		_ = a.SetDeadline(time.Now().Add(10 * time.Second))
		_ = b.SetDeadline(time.Now().Add(10 * time.Second))
		msg := bytes.Repeat([]byte("0123456789abcdef!"), 5000) // over 32 blocks
		for _, dir := range [][2]*Conn{{a, b}, {b, a}} {
			go func() {
				for _, m := range [][]byte{[]byte("hello"), nil, msg} {
					if n, err := dir[0].Write(m); n != len(m) || err != nil {
						t.Errorf("wrote %d of %d: %v", n, len(m), err)
					}
				}
			}()
			got := make([]byte, 5+len(msg))
			if _, err := io.ReadFull(iotest.OneByteReader(dir[1]), got); err != nil {
				t.Fatal(err)
			}
			if string(got[:5]) != "hello" || !bytes.Equal(got[5:], msg) {
				t.Error("something else arrived")
			}
		}
		go func() { _ = a.Close() }()
		if _, err := b.Read(make([]byte, 1)); err != io.EOF {
			t.Errorf("at the end: %v", err)
		}
	}
}

// bytesConn reads from r and keeps what is written.
type bytesConn struct {
	net.Conn
	r io.Reader
	w bytes.Buffer
}

func (c *bytesConn) Read(p []byte) (int, error)  { return c.r.Read(p) }
func (c *bytesConn) Write(p []byte) (int, error) { return c.w.Write(p) }

func TestConnDamage(t *testing.T) {
	s := &Session{[]byte("secret")}
	var wire bytesConn
	w := s.Conn(&wire, Control)
	_, _ = w.Write([]byte("first"))
	first := wire.w.Len()
	_, _ = w.Write([]byte("second"))
	good := wire.w.Bytes()
	read := func(b []byte) (string, error) {
		c := s.Conn(&bytesConn{r: bytes.NewReader(b)}, other(Control))
		out, err := io.ReadAll(c)
		if _, again := c.Read(make([]byte, 1)); err != nil && again != err {
			t.Errorf("a second Read gave %v after %v", again, err)
		}
		return string(out), err
	}
	if s, err := read(good); s != "firstsecond" || err != nil {
		t.Fatalf("%q %v", s, err)
	}
	for i := range good {
		b := bytes.Clone(good)
		b[i] ^= 1
		if s, err := read(b); err == nil || strings.Contains(s, "second") {
			t.Errorf("byte %d changed: %q %v", i, s, err)
		}
		s, err := read(good[:i])
		if i == 0 || i == first {
			if err != nil {
				t.Errorf("cut between blocks: %v", err)
			}
		} else if err != io.ErrUnexpectedEOF {
			t.Errorf("cut at %d: %q %v", i, s, err)
		}
	}
	// Blocks in another order, or again.
	if _, err := read(append(bytes.Clone(good[first:]), good[:first]...)); !errors.Is(err, ErrProtocol) {
		t.Errorf("swapped: %v", err)
	}
	if s, err := read(append(bytes.Clone(good[:first]), good[:first]...)); s != "first" || !errors.Is(err, ErrProtocol) {
		t.Errorf("repeated: %q %v", s, err)
	}
}
