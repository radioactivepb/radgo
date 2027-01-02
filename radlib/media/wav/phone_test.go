package wav_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"slices"
	"testing"
	"testing/iotest"

	"git.radon.win/radon/radgo/radlib/media/aiff"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/wav"
)

type phoneReader interface {
	audio.Decoder
	audio.IntSource
}

func openPhone(name string, r io.Reader) (phoneReader, error) {
	if name == "g722.aifc" {
		return aiff.NewReader(r, nil)
	}
	return wav.NewReader(r, nil)
}

// TestTelephone reads G.722 and G.726 as testdata/phone/gen.py made them and
// compares with what the C code decodes from them (g726-2.s16, of which there
// is no other decoder to ask, is this package's own), whole, from a slow
// input and after seeks.
func TestTelephone(t *testing.T) {
	for _, c := range []struct {
		name, samples string
		rate          int
	}{
		{"g722.wav", "g722", 16000},
		{"g722.aifc", "g722", 16000},
		{"g726-2.wav", "g726-2", 8000},
		{"g726-3.wav", "g726-3", 8000},
		{"g726-4.wav", "g726-4", 8000},
		{"g726-5.wav", "g726-5", 8000},
		{"g721.wav", "g721", 8000},
	} {
		t.Run(c.name, func(t *testing.T) {
			file, err := os.ReadFile("testdata/phone/" + c.name)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile("testdata/phone/" + c.samples + ".s16")
			if err != nil {
				t.Fatal(err)
			}
			want := make([]int32, len(raw)/2)
			for i := range want {
				want[i] = int32(int16(binary.LittleEndian.Uint16(raw[2*i:])))
			}
			for _, input := range []io.Reader{bytes.NewReader(file), iotest.OneByteReader(bytes.NewReader(file))} {
				r, err := openPhone(c.name, input)
				if err != nil {
					t.Fatal(err)
				}
				if f := r.Format(); f.SampleRate != c.rate || f.Channels != 1 || f.BitsPerSample != 16 {
					t.Fatal(f)
				}
				if got := allInt(t, r, 1); !slices.Equal(got, want) {
					t.Fatalf("%d samples, want %d, or other ones", len(got), len(want))
				}
			}
			r, err := openPhone(c.name, bytes.NewReader(file))
			if err != nil {
				t.Fatal(err)
			}
			if n := r.Length(); n != int64(len(want)) {
				t.Errorf("Length %d, want %d", n, len(want))
			}
			for _, at := range []int{len(want) / 2, 1, 7, 8, 9, len(want) - 3, 0, len(want), len(want) + 5, 999} {
				if err := r.SeekFrame(int64(at)); err != nil {
					t.Fatal("seek", at, err)
				}
				rest := want[min(at, len(want)):]
				got := make([]int32, min(100, len(rest)))
				for n := 0; n < len(got); {
					k, err := r.ReadInt32(got[n:])
					if err != nil {
						t.Fatal("seek", at, err)
					}
					n += k
				}
				if !slices.Equal(got, rest[:len(got)]) {
					t.Fatal("other samples after a seek to", at)
				}
				if len(rest) == 0 {
					if _, err := r.ReadInt32(make([]int32, 1)); err != io.EOF {
						t.Error("after a seek past the end:", err)
					}
				}
			}
			if _, err := openPhone(c.name, bytes.NewReader(file[:20])); err == nil {
				t.Error("opened 20 bytes")
			}
		})
	}
}

// Two channels of G.72x, and codes of sizes that G.726 does not have.
func TestTelephoneRefused(t *testing.T) {
	file, err := os.ReadFile("testdata/phone/g726-4.wav")
	if err != nil {
		t.Fatal(err)
	}
	fmtAt := bytes.Index(file, []byte("fmt ")) + 8
	for _, c := range []struct {
		name  string
		at    int
		value uint16
	}{{"two channels", 2, 2}, {"6 bits", 14, 6}, {"1 bit", 14, 1}, {"Antex's G.723", 0, 0x14}} {
		b := bytes.Clone(file)
		binary.LittleEndian.PutUint16(b[fmtAt+c.at:], c.value)
		if _, err := wav.NewReader(bytes.NewReader(b), nil); !errors.Is(err, wav.ErrUnsupported) {
			t.Error(c.name, err)
		}
	}
	// Without a size of the codes the rate of the bytes says it.
	b := bytes.Clone(file)
	binary.LittleEndian.PutUint16(b[fmtAt+14:], 0)
	r, err := wav.NewReader(bytes.NewReader(b), nil)
	if err != nil {
		t.Fatal(err)
	}
	if n := r.Length(); n != 2000 {
		t.Error("Length", n)
	}
}

// FuzzTelephone: whatever the bytes of a file of G.72x are, reading and
// seeking end.
func FuzzTelephone(f *testing.F) {
	for _, name := range []string{"g722.wav", "g722.aifc", "g726-2.wav", "g726-3.wav", "g726-5.wav", "g721.wav"} {
		file, err := os.ReadFile("testdata/phone/" + name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(file, name == "g722.aifc", int64(700))
	}
	f.Fuzz(func(t *testing.T, b []byte, aifc bool, seek int64) {
		name := "x.wav"
		if aifc {
			name = "g722.aifc"
		}
		r, err := openPhone(name, bytes.NewReader(b))
		if err != nil {
			return
		}
		ch := r.Format().Channels
		read := func() {
			buf := make([]float32, 512*ch)
			total := 0
			for range 2000 {
				n, err := r.ReadFloat32(buf)
				if n%ch != 0 || err != nil && n != 0 {
					t.Fatal("a read gave", n, err)
				}
				if total += n; err != nil || total > 1<<20 {
					return
				}
			}
		}
		read()
		if err := r.SeekFrame(max(seek, 0)); err == nil {
			read()
		}
	})
}
