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

// The same for a secret whose S has one.
func TestSRPLeadingZeroS(t *testing.T) {
	a, b := big.NewInt(2866), big.NewInt(12345)
	pubA, pubB := new(big.Int).Exp(srpG, a, srpN), new(big.Int).Exp(srpG, b, srpN)
	// S = (B - k*g^x)^(a + u*x)
	x := number(hash512([]byte("salt"), hash512([]byte(srpUser+":"+testPIN))))
	k := number(hash512(srpN.Bytes(), srpPad(srpG)))
	base := new(big.Int).Exp(srpG, x, srpN)
	base.Sub(pubB, base.Mul(base, k)).Mod(base, srpN)
	u := number(hash512(srpPad(pubA), srpPad(pubB)))
	s := new(big.Int).Exp(base, u.Mul(u, x).Add(u, a), srpN)
	if len(pubA.Bytes()) != srpLen || len(s.Bytes()) >= srpLen {
		t.Fatalf("A has %d bytes and S %d", len(pubA.Bytes()), len(s.Bytes()))
	}

	good := bytes.Repeat([]byte{7}, 32)
	want, err := newSRP(srpUser, testPIN, []byte("salt"), pubB.Bytes(), bytes.NewReader(good))
	if err != nil {
		t.Fatal(err)
	}
	c, err := newSRP(srpUser, testPIN, []byte("salt"), pubB.Bytes(), bytes.NewReader(append(a.FillBytes(make([]byte, 32)), good...)))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(c.public, want.public) || !bytes.Equal(c.key, want.key) {
		t.Error("the secret was not drawn again")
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

// An Error item is an error whatever is in it, also in the last answer of
// Verify, which has nothing else to check.
func TestBadErrorItem(t *testing.T) {
	ctx := context.Background()
	id := NewIdentity("me")
	a := newAccessory("1")
	peer, err := Setup(ctx, a.setup, "1", id)
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range [][]byte{nil, {2, 2}} {
		a.change = func(state byte, b []byte) []byte {
			if state == 4 {
				b = append(b, tlvEncode(tlvItem{tlvError, code})...)
			}
			return b
		}
		if _, err := Verify(ctx, a.verify, id, peer); !errors.Is(err, ErrProtocol) {
			t.Errorf("code %v: %v", code, err)
		}
	}
}

func TestBadState(t *testing.T) {
	for _, state := range [][]byte{nil, {4}, bytes.Repeat([]byte{200}, 16000)} {
		_, err := SetupTransient(context.Background(), func(context.Context, []byte) ([]byte, error) {
			return tlvEncode(tlvItem{tlvState, state}), nil
		}, "1")
		if !errors.Is(err, ErrProtocol) || len(err.Error()) > 100 {
			t.Errorf("state of %d bytes: %.200v", len(state), err)
		}
	}
}

func TestPeerID(t *testing.T) {
	for _, x := range []struct {
		id string
		ok bool
	}{
		{"x", true}, {strings.Repeat("x", 255), true}, {"Küche", true},
		{"", false}, {strings.Repeat("x", 256), false}, {"\xff\xfe", false},
	} {
		a := newAccessory("1")
		a.id = x.id // signed as it is
		peer, err := Setup(context.Background(), a.setup, "1", NewIdentity("me"))
		if x.ok {
			if err != nil || peer.ID != x.id {
				t.Errorf("%.10q: %+v %v", x.id, peer, err)
			}
		} else if !errors.Is(err, ErrProtocol) {
			t.Errorf("%.10q of %d bytes: %v", x.id, len(x.id), err)
		}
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

// FuzzSetup answers both messages of SRP with anything. Nobody without the
// PIN gets to the third one.
func FuzzSetup(f *testing.F) {
	id := NewIdentity("me")
	key := new(big.Int).Exp(srpG, big.NewInt(12345), srpN).Bytes()
	m2 := tlvEncode(tlvItem{tlvState, []byte{2}}, tlvItem{tlvSalt, make([]byte, 16)}, tlvItem{tlvPublicKey, key})
	f.Add(m2, tlvEncode(tlvItem{tlvState, []byte{4}}, tlvItem{tlvProof, make([]byte, 64)}))
	f.Add(m2, tlvEncode(tlvItem{tlvState, []byte{4}}))
	f.Add(m2, fail(4, 2))
	f.Add([]byte{6, 1, 2, 2, 1, 1, 3, 1, 5}, []byte{6, 1, 4, 7, 0})
	f.Fuzz(func(t *testing.T, m2, m4 []byte) {
		var n int
		post := func(context.Context, []byte) ([]byte, error) {
			switch n++; n {
			case 1:
				return m2, nil
			case 2:
				return m4, nil
			}
			t.Error("went on after the proof")
			return nil, io.EOF
		}
		if _, err := Setup(context.Background(), post, testPIN, id); err == nil {
			t.Error("paired")
		}
		n = 0
		if _, err := SetupTransient(context.Background(), post, testPIN); err == nil {
			t.Error("paired for one connection")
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

// FuzzConnRead reads a good stream that goes on with anything from some
// place on. Only the blocks before that place may come out.
func FuzzConnRead(f *testing.F) {
	s := &Session{[]byte("secret")}
	var wire bytesConn
	w := s.Conn(&wire, Control)
	texts := []string{"first", "second", "third"}
	var ends []int
	for _, text := range texts {
		_, _ = w.Write([]byte(text))
		ends = append(ends, wire.w.Len())
	}
	good := wire.w.Bytes()
	f.Add(uint8(0), []byte{1, 0, 3})
	f.Add(uint8(0), []byte{0xff, 0xff})
	f.Add(uint8(0), good)
	f.Add(uint8(ends[0]), good[:ends[0]])
	f.Add(uint8(ends[0]), good[ends[1]:])
	f.Add(uint8(ends[1]), make([]byte, 18)) // an empty block
	f.Fuzz(func(t *testing.T, at uint8, b []byte) {
		b = append(bytes.Clone(good[:min(int(at), len(good))]), b...)
		want, whole := "", 0
		for i, end := range ends {
			if bytes.HasPrefix(b, good[:end]) {
				want += texts[i]
				whole = end
			}
		}
		out, err := io.ReadAll(s.Conn(&bytesConn{r: bytes.NewReader(b)}, other(Control)))
		if string(out) != want {
			t.Errorf("read %q instead of %q", out, want)
		}
		if (err == nil) != (len(b) == whole) {
			t.Errorf("%d bytes after the good blocks: %v", len(b)-whole, err)
		}
	})
}

// shortConn takes one byte less than it is given, and does not say why.
type shortConn struct{ net.Conn }

func (shortConn) Write(p []byte) (int, error) { return len(p) - 1, nil }

func TestConnShortWrite(t *testing.T) {
	c := (&Session{[]byte("secret")}).Conn(shortConn{}, Control)
	for range 2 { // the error stays
		if n, err := c.Write([]byte("hello")); n != 0 || err != io.ErrShortWrite {
			t.Errorf("wrote %d: %v", n, err)
		}
	}
}

// Without a secret anyone could compute the keys.
func TestZeroSession(t *testing.T) {
	for name, f := range map[string]func(*Session){
		"Key":  func(s *Session) { s.Key("salt", "info") },
		"Conn": func(s *Session) { s.Conn(&bytesConn{}, Control) },
	} {
		func() {
			defer func() {
				if msg, _ := recover().(string); !strings.Contains(msg, "without a secret") {
					t.Errorf("%s: %q", name, msg)
				}
			}()
			f(&Session{})
		}()
	}
}
