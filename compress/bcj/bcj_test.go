package bcj

import (
	"bytes"
	"io"
	"math/rand"
	"os"
	"testing"
	"testing/iotest"
)

// Every converter must invert itself, through the streaming reader and
// writer, for any chunking. (Conformance with xz is tested in compress/xz.)
func TestRoundTrip(t *testing.T) {
	data, err := os.ReadFile("/proc/self/exe")
	if err != nil || len(data) < 1<<16 {
		rng := rand.New(rand.NewSource(1))
		data = make([]byte, 1<<18)
		rng.Read(data)
	}
	data = data[:min(len(data), 1<<20)]
	for _, k := range []Kind{X86, PowerPC, IA64, ARM, ARMThumb, SPARC, ARM64, RISCV} {
		var buf bytes.Buffer
		w, err := NewWriter(&buf, k, 0)
		if err != nil {
			t.Fatal(err)
		}
		for p := data; len(p) > 0; {
			n := min(len(p), 1+len(p)%7919)
			w.Write(p[:n])
			p = p[n:]
		}
		w.Close()
		if buf.Len() != len(data) {
			t.Fatalf("%v: length %d", k, buf.Len())
		}
		if k == X86 && bytes.Equal(buf.Bytes(), data) {
			t.Fatalf("x86 filter changed nothing")
		}
		r, _ := NewReader(iotest.HalfReader(&buf), k, 0)
		got, err := io.ReadAll(r)
		if err != nil || !bytes.Equal(got, data) {
			t.Fatalf("%v: round trip failed: %v", k, err)
		}
	}
}

func TestDelta(t *testing.T) {
	data := []byte("0123456789abcdefghijklmnopqrstuvwxyz")
	for dist := 1; dist <= 256; dist += 51 {
		e, _ := NewDelta(dist)
		buf := append([]byte{}, data...)
		e.Encode(buf[:10])
		e.Encode(buf[10:])
		d, _ := NewDelta(dist)
		d.Decode(buf)
		if !bytes.Equal(buf, data) {
			t.Fatalf("dist %d", dist)
		}
	}
}
