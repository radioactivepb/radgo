package ssh

import (
	"bytes"
	"crypto/ed25519"
	"encoding/binary"
	"errors"
	"io"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWireRoundTrip(t *testing.T) {
	big1 := new(big.Int).SetBytes([]byte{0x80, 1, 2, 3}) // top bit set: needs a zero byte
	msg := buf(nil).byte(7).bool(true).bool(false).u32(0xdeadbeef).u64(1<<40 + 5).
		bytes([]byte{1, 2, 3}).str("héllo").names([]string{"a", "b,c"[:1]}).names(nil).
		mpint(big1).mpint(new(big.Int))
	r := &rd{b: msg}
	if r.byte() != 7 || !r.bool() || r.bool() {
		t.Error("byte/bool")
	}
	if r.u32() != 0xdeadbeef || r.u64() != 1<<40+5 {
		t.Error("u32/u64")
	}
	if !bytes.Equal(r.bytes(), []byte{1, 2, 3}) || r.str() != "héllo" {
		t.Error("bytes/str")
	}
	if n := r.names(); len(n) != 2 || n[0] != "a" || n[1] != "b" {
		t.Errorf("names %q", n)
	}
	if n := r.names(); n != nil {
		t.Errorf("empty names %q", n)
	}
	if r.mpint().Cmp(big1) != 0 || r.mpint().Sign() != 0 {
		t.Error("mpint")
	}
	if r.err != nil || len(r.b) != 0 {
		t.Errorf("leftover %d bytes, err %v", len(r.b), r.err)
	}
}

func TestWireTruncated(t *testing.T) {
	for name, f := range map[string]func(*rd){
		"byte":  func(r *rd) { r.byte() },
		"bool":  func(r *rd) { r.bool() },
		"u32":   func(r *rd) { r.u32() },
		"u64":   func(r *rd) { r.u64() },
		"bytes": func(r *rd) { r.bytes() },
		"str":   func(r *rd) { r.str() },
		"names": func(r *rd) { r.names() },
		"mpint": func(r *rd) { r.mpint() },
	} {
		r := &rd{b: []byte{0, 0, 0}}
		if name == "byte" || name == "bool" {
			r.b = nil // one byte is enough for these
		}
		f(r)
		if !errors.Is(r.err, errShort) {
			t.Errorf("%s: err %v, want errShort", name, r.err)
		}
	}
	// A length prefix larger than the data, and the first error sticks.
	r := &rd{b: []byte{0, 0, 0, 9, 1}}
	if r.bytes() != nil || r.err == nil {
		t.Error("oversized length accepted")
	}
	first := r.err
	r.u32()
	if r.err != first {
		t.Error("error replaced")
	}
}

func TestMpint(t *testing.T) {
	for _, c := range []struct {
		in   []byte
		want []byte
	}{
		{nil, nil},
		{[]byte{0, 0}, nil},
		{[]byte{0, 0, 5}, []byte{5}},
		{[]byte{0x7f}, []byte{0x7f}},
		{[]byte{0x80}, []byte{0, 0x80}},
		{[]byte{0, 0xff, 1}, []byte{0, 0xff, 1}},
	} {
		if got := mpintFromBytes(c.in); !bytes.Equal(got, c.want) {
			t.Errorf("mpintFromBytes(%x) = %x, want %x", c.in, got, c.want)
		}
	}
	if b := mpintBytes(big.NewInt(0)); b != nil {
		t.Errorf("zero mpint %x", b)
	}
	if b := mpintBytes(big.NewInt(0x80)); !bytes.Equal(b, []byte{0, 0x80}) {
		t.Errorf("0x80 mpint %x", b)
	}
	// A body with the sign bit set is a negative number: rejected.
	r := &rd{b: buf(nil).bytes([]byte{0x80, 0})}
	if v := r.mpint(); r.err == nil || v.Sign() != 0 {
		t.Errorf("negative mpint accepted: %v %v", v, r.err)
	}
}

func TestPickAndContains(t *testing.T) {
	ours := []string{"x", "y", "z"}
	if got := pick(ours, []string{"z", "y"}); got != "y" {
		t.Errorf("pick = %q, want our first match y", got)
	}
	if got := pick(ours, []string{"q"}); got != "" {
		t.Errorf("pick = %q, want none", got)
	}
	if !contains(ours, "z") || contains(ours, "w") || contains(nil, "x") {
		t.Error("contains")
	}
}

func TestErrorStrings(t *testing.T) {
	for _, c := range []struct {
		err  error
		part string
	}{
		{&DisconnectError{Reason: 11, Message: "bye"}, "reason 11): bye"},
		{&KeyUnknownError{Host: "h.test"}, "no host key for h.test"},
		{&KeyMismatchError{Host: "h.test", File: "kh", Line: 4}, "does not match the one in kh:4"},
		{ErrKeyRevoked, "revoked"},
	} {
		if s := c.err.Error(); !strings.HasPrefix(s, "ssh: ") || !strings.Contains(s, c.part) {
			t.Errorf("%T: %q", c.err, s)
		}
	}
}

func cvTestKey(t *testing.T) Signer {
	t.Helper()
	s, err := NewSigner(ed25519.NewKeyFromSeed(bytes.Repeat([]byte{7}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestKeyFormats(t *testing.T) {
	pub := cvTestKey(t).PublicKey()
	blob := pub.Marshal()
	back, err := ParsePublicKey(blob)
	if err != nil || !bytes.Equal(back.Marshal(), blob) || back.Type() != "ssh-ed25519" {
		t.Fatalf("ParsePublicKey: %v %v", back, err)
	}
	line := MarshalAuthorizedKey(pub)
	if !strings.HasPrefix(line, "ssh-ed25519 ") || strings.Contains(line, "\n") {
		t.Errorf("authorized key %q", line)
	}
	if k, err := ParseAuthorizedKey(line + " comment"); err != nil || !bytes.Equal(k.Marshal(), blob) {
		t.Errorf("ParseAuthorizedKey: %v %v", k, err)
	}
	md5 := FingerprintMD5(pub)
	if len(md5) != 32 || strings.Trim(md5, "0123456789abcdef") != "" {
		t.Errorf("FingerprintMD5 %q", md5)
	}
	if md5 != FingerprintMD5(back) || FingerprintSHA256(pub) != FingerprintSHA256(back) {
		t.Error("fingerprints differ between equal keys")
	}
	if _, err := ParsePublicKey(blob[:len(blob)-1]); err == nil {
		t.Error("truncated key blob accepted")
	}
}

// cvKeys returns the key material the ciphers need.
func cvKeys(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i*7 + 3)
	}
	return b
}

func TestPacketCiphers(t *testing.T) {
	type mk func() (w, r packetCipher, err error)
	pair := func(f func() (packetCipher, error)) mk {
		return func() (packetCipher, packetCipher, error) {
			w, err := f()
			if err != nil {
				return nil, nil, err
			}
			r, err := f()
			return w, r, err
		}
	}
	cases := map[string]mk{
		"plain":  func() (packetCipher, packetCipher, error) { return plainCipher{}, plainCipher{}, nil },
		"gcm128": pair(func() (packetCipher, error) { return newGCM(cvKeys(16), cvKeys(12)) }),
		"gcm256": pair(func() (packetCipher, error) { return newGCM(cvKeys(32), cvKeys(12)) }),
		"chacha": pair(func() (packetCipher, error) { return newChaCha(cvKeys(64)) }),
	}
	for name, m := range macs {
		m := m
		cases["ctr+"+name] = pair(func() (packetCipher, error) { return newCTR(cvKeys(16), cvKeys(16), cvKeys(m.n), m) })
	}
	for name, mkpair := range cases {
		w, r, err := mkpair()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var wire bytes.Buffer
		payloads := [][]byte{{94}, bytes.Repeat([]byte{0xab}, 31), bytes.Repeat([]byte{1}, 1000)}
		for i, p := range payloads {
			if err := w.writePacket(uint32(i), &wire, p); err != nil {
				t.Fatalf("%s: write %d: %v", name, i, err)
			}
		}
		for i, p := range payloads {
			got, err := r.readPacket(uint32(i), &wire)
			if err != nil || !bytes.Equal(got, p) {
				t.Fatalf("%s: packet %d: got %d bytes, err %v", name, i, len(got), err)
			}
		}
		if _, err := r.readPacket(4, &wire); err != io.EOF {
			t.Errorf("%s: read past the end: %v", name, err)
		}
	}
}

func TestPacketCipherTamper(t *testing.T) {
	for _, name := range []string{"gcm", "chacha", "ctr", "ctr-etm"} {
		mkc := func() packetCipher {
			var c packetCipher
			var err error
			switch name {
			case "gcm":
				c, err = newGCM(cvKeys(16), cvKeys(12))
			case "chacha":
				c, err = newChaCha(cvKeys(64))
			case "ctr":
				c, err = newCTR(cvKeys(16), cvKeys(16), cvKeys(32), macs["hmac-sha2-256"])
			case "ctr-etm":
				c, err = newCTR(cvKeys(16), cvKeys(16), cvKeys(32), macs["hmac-sha2-256-etm@openssh.com"])
			}
			if err != nil {
				t.Fatal(err)
			}
			return c
		}
		var wire bytes.Buffer
		if err := mkc().writePacket(0, &wire, bytes.Repeat([]byte{9}, 40)); err != nil {
			t.Fatal(err)
		}
		good := wire.Bytes()
		// Flip a bit in the tag, and in the body (past the length field).
		for _, pos := range []int{len(good) - 1, len(good) / 2} {
			bad := append([]byte(nil), good...)
			bad[pos] ^= 1
			if _, err := mkc().readPacket(0, bytes.NewReader(bad)); err == nil {
				t.Errorf("%s: flipped byte %d accepted", name, pos)
			}
		}
		// A wrong sequence number must fail for the ciphers that bind it.
		if name != "gcm" {
			if _, err := mkc().readPacket(1, bytes.NewReader(good)); err == nil {
				t.Errorf("%s: wrong sequence number accepted", name)
			}
		}
		// Truncated at every length: an error, never a panic.
		for n := 0; n < len(good); n++ {
			if _, err := mkc().readPacket(0, bytes.NewReader(good[:n])); err == nil {
				t.Errorf("%s: %d of %d bytes accepted", name, n, len(good))
			}
		}
	}
}

func TestPacketLengthLimits(t *testing.T) {
	big := binary.BigEndian.AppendUint32(nil, maxPacket+1)
	big = append(big, make([]byte, 64)...)
	short := binary.BigEndian.AppendUint32(nil, 2)
	short = append(short, make([]byte, 64)...)
	gcm, _ := newGCM(cvKeys(16), cvKeys(12))
	ctr, _ := newCTR(cvKeys(16), cvKeys(16), cvKeys(32), macs["hmac-sha2-256-etm@openssh.com"])
	for name, c := range map[string]packetCipher{"plain": plainCipher{}, "gcm": gcm, "ctr-etm": ctr} {
		for _, in := range [][]byte{big, short} {
			if _, err := c.readPacket(0, bytes.NewReader(in)); err == nil {
				t.Errorf("%s: bad length %x accepted", name, in[:4])
			}
		}
	}
	// Padding longer than the packet.
	p := binary.BigEndian.AppendUint32(nil, 8)
	p = append(p, 200, 0, 0, 0, 0, 0, 0, 0)
	if _, err := (plainCipher{}).readPacket(0, bytes.NewReader(p)); err == nil {
		t.Error("padding longer than the packet accepted")
	}
}

func TestPadLen(t *testing.T) {
	for _, block := range []int{8, 16} {
		for n := 0; n < 100; n++ {
			p := padLen(n, block)
			if p < 4 || (n+p)%block != 0 {
				t.Errorf("padLen(%d, %d) = %d", n, block, p)
			}
		}
	}
}

func TestDeriveKey(t *testing.T) {
	h := macs["hmac-sha2-256"].h
	K, H, sid := cvKeys(32), cvKeys(32), cvKeys(32)
	a := deriveKey(h, K, H, 'A', sid, 16)
	if len(a) != 16 {
		t.Fatalf("len %d", len(a))
	}
	long := deriveKey(h, K, H, 'A', sid, 100) // longer than one hash: extended (RFC 4253 7.2)
	if len(long) != 100 || !bytes.Equal(long[:16], a) {
		t.Errorf("extended key: len %d, prefix equal %v", len(long), bytes.Equal(long[:16], a))
	}
	if bytes.Equal(deriveKey(h, K, H, 'B', sid, 16), a) {
		t.Error("different letters give the same key")
	}
}

// cvAgent serves one connection of a minimal ssh-agent: it lists signer's
// key and signs with it.
func cvAgent(t *testing.T, signer Signer, refuse bool) string {
	t.Helper()
	// Not t.TempDir: its path holds the test name and can pass the
	// 104-byte limit of a socket path (macOS). The directory is removed
	// when the test ends, also when it fails, and a failed removal fails
	// the test instead of leaving the directory behind silently (#172).
	dir, err := os.MkdirTemp("", "ag")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Errorf("removing the agent directory: %v", err)
		}
	})
	sock := filepath.Join(dir, "a")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Skipf("unix sockets unavailable: %v", err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		for {
			var lb [4]byte
			if _, err := io.ReadFull(c, lb[:]); err != nil {
				return
			}
			req := make([]byte, binary.BigEndian.Uint32(lb[:]))
			if _, err := io.ReadFull(c, req); err != nil {
				return
			}
			var resp []byte
			switch {
			case refuse:
				resp = []byte{5} // SSH_AGENT_FAILURE
			case req[0] == 11:
				resp = buf{12}.u32(1).bytes(signer.PublicKey().Marshal()).str("comment")
			case req[0] == 13:
				r := &rd{b: req[1:]}
				r.bytes()
				sig, _ := signer.Sign(r.bytes(), "")
				resp = buf{14}.bytes(sig)
			}
			out := binary.BigEndian.AppendUint32(nil, uint32(len(resp)))
			if _, err := c.Write(append(out, resp...)); err != nil {
				return
			}
		}
	}()
	return sock
}

func TestAgent(t *testing.T) {
	signer := cvTestKey(t)
	a, err := DialAgent(cvAgent(t, signer, false))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	signers, err := a.Signers()
	if err != nil || len(signers) != 1 {
		t.Fatalf("Signers: %v, %d", err, len(signers))
	}
	if !bytes.Equal(signers[0].PublicKey().Marshal(), signer.PublicKey().Marshal()) {
		t.Error("agent key differs")
	}
	sig, err := signers[0].Sign([]byte("data"), "ssh-ed25519")
	if err != nil {
		t.Fatal(err)
	}
	if err := signer.PublicKey().Verify([]byte("data"), sig); err != nil {
		t.Errorf("agent signature does not verify: %v", err)
	}
	if signer.PublicKey().Verify([]byte("other"), sig) == nil {
		t.Error("signature verified for other data")
	}
}

func TestAgentRefusesAndErrors(t *testing.T) {
	a, err := DialAgent(cvAgent(t, cvTestKey(t), true))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if _, err := a.Signers(); err == nil {
		t.Error("failure reply accepted as a key list")
	}
	s := &agentSigner{a: a, pub: cvTestKey(t).PublicKey()}
	for _, algo := range []string{"rsa-sha2-256", "rsa-sha2-512", ""} {
		if _, err := s.Sign([]byte("x"), algo); err == nil {
			t.Errorf("algo %q: refusal accepted as a signature", algo)
		}
	}
	if _, err := DialAgent(filepath.Join(t.TempDir(), "none")); err == nil {
		t.Error("dialed a missing socket")
	}
	a.Close()
	if _, err := a.Signers(); err == nil {
		t.Error("closed agent answered")
	}
}
