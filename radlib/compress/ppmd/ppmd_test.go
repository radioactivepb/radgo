package ppmd

import (
	"bytes"
	"io"
	"math/rand"
	"os"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/ppmdopt"
	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// testdata/o8m64k.ppmd is the packed stream of a 7-Zip 23.01 archive made
// with -m0=PPMd:o=8:mem=64k from testdata/in.txt. The small memory makes
// the model restart many times.
func TestDecode7Zip(t *testing.T) {
	want, err := os.ReadFile("testdata/in.txt")
	if err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile("testdata/o8m64k.ppmd")
	if err != nil {
		t.Fatal(err)
	}
	got, err := Decode(src, 8, 64<<10, int64(len(want)))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("output differs")
	}
	// The encoder reproduces 7-Zip's stream exactly.
	enc, props, err := Encode(want, &WriterOptions{Order: 8, MemSize: 64 << 10})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(enc, src) {
		t.Fatalf("encoder output differs from 7-Zip's (%d vs %d bytes)", len(enc), len(src))
	}
	if !bytes.Equal(props, []byte{8, 0, 0, 1, 0}) {
		t.Fatalf("props %x", props)
	}
	// Truncation is an error, not short output.
	if _, err := Decode(src[:len(src)-3], 8, 64<<10, int64(len(want))); err == nil {
		t.Fatal("truncated stream accepted")
	}
}

func testInputs() map[string][]byte {
	nRandom, nSkew := 100000, 200000
	if testutil.RaceEnabled {
		// PPMd costs about 8 µs a byte under -race whatever the order,
		// and TestRoundTrip and TestSmallMemoryI took 140 s there at
		// full size (#143). These sizes still overflow the small models
		// many times over.
		nRandom, nSkew = 30000, 60000
	}
	rng := rand.New(rand.NewSource(1))
	random := make([]byte, nRandom)
	rng.Read(random)
	text, _ := os.ReadFile("testdata/in.txt")
	skew := make([]byte, nSkew)
	for i := range skew {
		skew[i] = byte(rng.ExpFloat64() * 8)
	}
	return map[string][]byte{
		"empty":  nil,
		"one":    {'x'},
		"zeros":  make([]byte, 300000),
		"random": random,
		"text":   text,
		"skew":   skew,
		"mixed":  append(append(append([]byte{}, text...), random...), text...),
	}
}

func TestRoundTrip(t *testing.T) {
	for name, src := range testInputs() {
		for _, o := range []WriterOptions{
			{Order: 2, MemSize: MinMemSize},
			{Order: 4, MemSize: 1 << 16},
			{Order: 6, MemSize: 1 << 20},
			{Order: 16, MemSize: 1 << 18},
			{Order: 64, MemSize: 1 << 22},
			{Level: 1},
			{Order: 6, MemSize: 1 << 16, EndMarker: true},
		} {
			enc, props, err := Encode(src, &o)
			if err != nil {
				t.Fatal(err)
			}
			size := int64(len(src))
			if o.EndMarker {
				size = -1
			}
			z, err := NewReaderProps(bytes.NewReader(enc), props, size)
			if err != nil {
				t.Fatalf("%s %+v: %v", name, o, err)
			}
			got, err := io.ReadAll(z)
			if err != nil {
				t.Fatalf("%s %+v: %v", name, o, err)
			}
			if !bytes.Equal(got, src) {
				t.Fatalf("%s %+v: mismatch", name, o)
			}
		}
	}
}

func TestProps(t *testing.T) {
	for _, o := range []WriterOptions{{Order: 1}, {Order: 65}, {MemSize: 100}, {Level: 10}} {
		if _, err := NewWriter(io.Discard, &o); err == nil {
			t.Errorf("%+v accepted", o)
		}
	}
	if _, err := NewReaderProps(bytes.NewReader(nil), []byte{6, 0, 0, 0}, 1); err == nil {
		t.Error("short props accepted")
	}
	if _, err := NewReaderProps(bytes.NewReader([]byte{1, 0, 0, 0, 0}), []byte{6, 0, 0, 1, 0}, 1); err == nil {
		t.Error("nonzero first byte accepted")
	}
}

func FuzzDecode(f *testing.F) {
	src, _ := os.ReadFile("testdata/o8m64k.ppmd")
	f.Add(src[:2000], uint8(8), uint16(64))
	enc, _, _ := Encode([]byte("hello hello hello world"), &WriterOptions{Order: 3, MemSize: 4096, EndMarker: true})
	f.Add(enc, uint8(3), uint16(4))
	f.Fuzz(func(t *testing.T, src []byte, order uint8, memK uint16) {
		mem := uint32(memK%256+2) << 10
		z, err := NewReader(bytes.NewReader(src), int(order%63)+2, mem, -1)
		if err != nil {
			return
		}
		io.Copy(io.Discard, io.LimitReader(z, 1<<20))
	})
}

func FuzzRoundTrip(f *testing.F) {
	f.Add([]byte("abracadabra abracadabra"), uint8(4), uint16(2))
	f.Fuzz(func(t *testing.T, src []byte, order uint8, memK uint16) {
		mem := uint32(memK%64+2) << 10
		o := WriterOptions{Order: int(order%63) + 2, MemSize: mem}
		enc, _, err := Encode(src, &o)
		if err != nil {
			t.Fatal(err)
		}
		got, err := Decode(enc, o.Order, mem, int64(len(src)))
		if err != nil || !bytes.Equal(got, src) {
			t.Fatalf("round trip failed: %v", err)
		}
	})
}

// internal/ppmdopt carries its own copy of the bounds.
func TestOptionBoundsMatchPPMDOpt(t *testing.T) {
	if ppmdopt.MinOrder != MinOrder || ppmdopt.MaxOrder != MaxOrder || ppmdopt.MinMemSize != MinMemSize || ppmdopt.MaxMemSize != MaxMemSize {
		t.Error("ppmdopt bounds differ from the exported constants")
	}
}
