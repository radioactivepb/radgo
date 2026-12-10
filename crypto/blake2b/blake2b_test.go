package blake2b

import (
	"bytes"
	"encoding/hex"
	"hash"
	"os/exec"
	"strings"
	"testing"
)

func TestRFC7693(t *testing.T) {
	// RFC 7693 Appendix A: BLAKE2b-512("abc").
	want := "ba80a53f981c4d0d6a2797b69f12f6e94c212f14685ac4b74b12bb6fdbffa2d1" +
		"7d87c5392aab792dc252d5de4533cc9518d38aa8dbf1925ab92386edd4009923"
	got := Sum512([]byte("abc"))
	if hex.EncodeToString(got[:]) != want {
		t.Fatalf("got %x", got)
	}
	empty := Sum512(nil)
	if hex.EncodeToString(empty[:8]) != "786a02f742015903" {
		t.Fatalf("empty: %x", empty)
	}
}

func TestPython(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("no python3")
	}
	script := `
import hashlib,sys
for n in [0,1,63,64,127,128,129,255,256,257,1000,4096]:
    m = bytes((i*7+3)&255 for i in range(n))
    for size in (1,20,32,48,64):
        for key in (b"", b"k", bytes(range(64))):
            print(n, size, key.hex(), hashlib.blake2b(m, digest_size=size, key=key).hexdigest())
`
	out, err := exec.Command(py, "-c", script).Output()
	if err != nil {
		t.Skip(err)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	for _, l := range lines {
		var n, size int
		var keyHex, want string
		f := strings.Fields(l)
		if len(f) == 3 { // empty key prints nothing
			f = []string{f[0], f[1], "", f[2]}
		}
		n, size = atoi(f[0]), atoi(f[1])
		keyHex, want = f[2], f[3]
		key, _ := hex.DecodeString(keyHex)
		m := make([]byte, n)
		for i := range m {
			m[i] = byte(i*7 + 3)
		}
		h, err := New(size, key)
		if err != nil {
			t.Fatal(err)
		}
		// write in uneven pieces
		for i := 0; i < len(m); {
			j := min(len(m), i+1+i%131)
			h.Write(m[i:j])
			i = j
		}
		if got := hex.EncodeToString(h.Sum(nil)); got != want {
			t.Fatalf("n=%d size=%d key=%q: got %s want %s", n, size, keyHex, got, want)
		}
	}
	if len(lines) < 100 {
		t.Fatal("too few vectors")
	}
}

func atoi(s string) int {
	n := 0
	for _, c := range s {
		n = n*10 + int(c-'0')
	}
	return n
}

func TestSumMatchesHash(t *testing.T) {
	m := bytes.Repeat([]byte("radlib"), 100)
	s := Sum256(m)
	h, err := New256(nil)
	if err != nil {
		t.Fatal(err)
	}
	h.Write(m)
	if !bytes.Equal(h.Sum(nil), s[:]) {
		t.Fatal("Sum256 differs from New256")
	}
	h.Reset()
	h.Write(m)
	if !bytes.Equal(h.Sum(nil), s[:]) {
		t.Fatal("Reset")
	}
	if _, err := New(65, nil); err == nil {
		t.Fatal("size 65 accepted")
	}
	if _, err := New(32, make([]byte, 65)); err == nil {
		t.Fatal("long key accepted")
	}
}

func TestNew256New512Keyed(t *testing.T) {
	m := []byte("message")
	key := []byte("secret key")
	for _, c := range []struct {
		name string
		new  func([]byte) (hash.Hash, error)
		size int
	}{{"New256", New256, Size256}, {"New512", New512, Size}} {
		for _, k := range [][]byte{nil, {}, key, make([]byte, MaxKey)} {
			h, err := c.new(k)
			if err != nil {
				t.Fatalf("%s(%d-byte key): %v", c.name, len(k), err)
			}
			ref, _ := New(c.size, k)
			h.Write(m)
			ref.Write(m)
			if h.Size() != c.size || !bytes.Equal(h.Sum(nil), ref.Sum(nil)) {
				t.Fatalf("%s(%d-byte key) differs from New(%d, key)", c.name, len(k), c.size)
			}
		}
		if h, err := c.new(make([]byte, MaxKey+1)); err == nil || h != nil {
			t.Fatalf("%s accepted a %d-byte key", c.name, MaxKey+1)
		}
	}
	h, _ := New512(nil)
	h.Write(m)
	if s := Sum512(m); !bytes.Equal(h.Sum(nil), s[:]) {
		t.Fatal("New512(nil) differs from Sum512")
	}
}
