package g72x

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"testing"
	"testing/iotest"
)

// codes returns n bytes that look like nothing, which take the decoders to
// all their limits.
func codes(n int) []byte {
	b := make([]byte, n)
	x := uint32(1)
	for i := range b {
		x = x*1103515245 + 12345
		b[i] = byte(x >> 16)
	}
	return b
}

func decode(t *testing.T, r io.Reader) []byte {
	t.Helper()
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The samples are those of the C code that the decoders are translations of:
// Steve Underwood's for G.722, which FFmpeg's decoder agrees with, and Sun's
// for G.726, whose 16 kbit/s Sun does not have.
func TestAgainstC(t *testing.T) {
	in := codes(60000)
	for _, c := range []struct {
		bits int
		pack Packing
		sum  string
	}{
		{0, LowFirst, "545663b1068779248d38becaa2a0a73d4535fb48a8260d5ea97afde9c515c1b7"},
		{3, LowFirst, "642971248391944337147f855429c7f0a35b1f576ce4e8496c6ca6ee2e70c3a5"},
		{3, HighFirst, "570dc276e79265220c26518ad6b6fe6c2f6dd2692d8019e65d607053a98f3ea8"},
		{4, LowFirst, "73d7105b52b01d28b114bbab18b3578852489365cbba81dc33f7c27fa24b49c4"},
		{4, HighFirst, "616fd2fb2d41a07479189f54643b8d7c87dad233da998f446dc728d2dcf21606"},
		{5, LowFirst, "9d8dfbadb59e26b427958fb676a5541a74a5bcdee6a9afe283daa653790922e8"},
		{5, HighFirst, "03315eac3f5030f70957af5c1a6af6217c458d372569d01a2a313c79abe43d6f"},
	} {
		s, ok := New(bytes.NewReader(in), c.bits, c.pack, -1)
		if !ok {
			t.Fatal(c.bits)
		}
		got := decode(t, s)
		if want := Frames(c.bits, int64(len(in))); int64(len(got)) != 2*want {
			t.Error(c.bits, c.pack, "gave", len(got)/2, "samples, want", want)
		}
		if sum := sha256.Sum256(got); hex.EncodeToString(sum[:]) != c.sum {
			t.Errorf("%d bits, high first %v: wrong samples", c.bits, c.pack)
		}
		// However the input comes in.
		s, _ = New(iotest.OneByteReader(bytes.NewReader(in)), c.bits, c.pack, int64(len(in)))
		if !bytes.Equal(decode(t, s), got) {
			t.Error(c.bits, c.pack, "differs when the input comes a byte at a time")
		}
	}
}

// A seek gives what reading through gives, wherever it goes, also when so
// many places were passed that they have been thinned out.
func TestSeek(t *testing.T) {
	for _, bits := range []int{0, 2, 3, 4, 5} {
		size := 100_000
		if bits == 0 || bits == 2 {
			size = (maxMarks + 100) * markEvery * max(bits, 1)
		}
		in := codes(size)
		r := bytes.NewReader(in)
		s, _ := New(r, bits, HighFirst, int64(size))
		frames := Frames(bits, int64(size))
		whole, _ := New(bytes.NewReader(in), bits, HighFirst, -1)
		all := decode(t, whole)
		read := func(at int64) {
			t.Helper()
			off := s.Rewind(at, int64(size))
			if _, err := r.Seek(off, io.SeekStart); err != nil {
				t.Fatal(err)
			}
			want := all[2*at : min(2*at+1000, int64(len(all)))]
			got := make([]byte, len(want))
			if _, err := io.ReadFull(s, got); err != nil || !bytes.Equal(got, want) {
				t.Fatal(bits, "bits, seek to", at, "of", frames, "gave other samples", err)
			}
		}
		// Forwards first, past everything read so far.
		for _, at := range []int64{frames / 2, frames - 300, 0, 1, 8191, 8192, 8193, frames / 3, frames - 1, frames, 4097, frames / 2} {
			read(at)
		}
		if len(s.marks) > maxMarks {
			t.Error("kept", len(s.marks), "places")
		}
	}
}

func TestNew(t *testing.T) {
	for _, bits := range []int{-1, 1, 6, 8} {
		if _, ok := New(nil, bits, LowFirst, 0); ok {
			t.Error("took codes of", bits, "bits")
		}
	}
	if n := Frames(4, 1<<60); n != -1 {
		t.Error("Frames of a size whose bits cannot be counted is", n)
	}
	if n := Frames(0, 1<<62); n != -1 {
		t.Error("Frames of a size that cannot be is", n)
	}
}

func BenchmarkG722(b *testing.B) { bench(b, 0) }
func BenchmarkG726(b *testing.B) { bench(b, 4) }

func bench(b *testing.B, bits int) {
	in := codes(1 << 16)
	b.SetBytes(int64(len(in)))
	for b.Loop() {
		s, _ := New(bytes.NewReader(in), bits, LowFirst, -1)
		if _, err := io.Copy(io.Discard, s); err != nil {
			b.Fatal(err)
		}
	}
}
