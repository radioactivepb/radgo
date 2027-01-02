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

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/aiff"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/avi"
	"git.radon.win/radon/radgo/radlib/media/caf"
	"git.radon.win/radon/radgo/radlib/media/matroska"
	"git.radon.win/radon/radgo/radlib/media/mp4"
	"git.radon.win/radon/radgo/radlib/media/wav"
)

type intDecoder interface {
	audio.Decoder
	audio.IntSource
}

// openCompressed opens a file of testdata/adpcm by the kind of its name.
func openCompressed(t testing.TB, name string, r io.Reader) (intDecoder, error) {
	t.Helper()
	var d media.Demuxer
	var err error
	switch name[bytes.LastIndexByte([]byte(name), '.')+1:] {
	case "wav":
		return wav.NewReader(r, nil)
	case "aifc":
		return aiff.NewReader(r, nil)
	case "avi":
		d, err = avi.NewReader(r)
	case "mov":
		d, err = mp4.NewReader(r)
	case "mkv":
		d, err = matroska.NewReader(r)
	case "caf":
		d, err = caf.NewReader(r)
	default:
		t.Fatal("unknown kind", name)
	}
	if err != nil {
		return nil, err
	}
	return wav.NewTrackReader(d, 0, nil)
}

func allInt(t testing.TB, r audio.IntSource, channels int) []int32 {
	t.Helper()
	var out []int32
	buf := make([]int32, 77*channels)
	for {
		n, err := r.ReadInt32(buf)
		out = append(out, buf[:n]...)
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

// TestCompressed compares ADPCM and A-law in every container with what
// testdata/adpcm-gen.sh says decoded them, whole, from a slow input and
// after seeks.
func TestCompressed(t *testing.T) {
	for _, name := range []string{
		"ima.wav", "ima.avi", "ima.mov", "ima.mkv",
		"ms.wav", "ms.avi", "ms.mov", "ms.mkv",
		"qt.mov", "qt.caf", "qt.aifc", "alaw.avi",
	} {
		t.Run(name, func(t *testing.T) {
			file, err := os.ReadFile("testdata/adpcm/" + name)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile("testdata/adpcm/" + name[:bytes.IndexByte([]byte(name), '.')] + ".s16")
			if err != nil {
				t.Fatal(err)
			}
			want := make([]int32, len(raw)/2)
			for i := range want {
				want[i] = int32(int16(binary.LittleEndian.Uint16(raw[2*i:])))
			}
			r, err := openCompressed(t, name, bytes.NewReader(file))
			if err != nil {
				t.Fatal(err)
			}
			ch := r.Format().Channels
			if f := r.Format(); f.SampleRate != 8000 || ch != 2 || f.BitsPerSample != 16 {
				t.Fatal(f)
			}
			got := allInt(t, r, ch)
			if !slices.Equal(got, want) {
				at := 0
				for at < min(len(got), len(want)) && got[at] == want[at] {
					at++
				}
				t.Fatalf("%d samples, want %d; first difference at %d", len(got), len(want), at)
			}
			// A container may give the length without the padding of the
			// last block.
			if n := r.Length(); n != -1 && (n > int64(len(want)/ch) || n < 1200) {
				t.Errorf("Length %d of %d frames", n, len(want)/ch)
			}
			for _, frame := range []int{len(want) / ch / 2, 1, 249, 250, 505, 63, 64, 65, len(want)/ch - 3, 0} {
				if err := r.SeekFrame(int64(frame)); err != nil {
					t.Fatal("seek", frame, err)
				}
				buf := make([]int32, 100*ch)
				n, err := r.ReadInt32(buf)
				for n < len(buf) && err == nil {
					var m int
					m, err = r.ReadInt32(buf[n:])
					n += m
				}
				if part := want[frame*ch:]; !slices.Equal(buf[:n], part[:min(len(part), len(buf))]) {
					t.Fatalf("seek %d gives %d other samples, %v", frame, n, err)
				}
			}

			// A byte at a time, and without Seek. Containers with their
			// index at the end cannot be read so.
			if name[0] == 'q' && name != "qt.aifc" {
				return
			}
			slow, err := openCompressed(t, name, iotest.OneByteReader(bytes.NewReader(file)))
			if errors.Is(err, io.EOF) || err != nil && name[len(name)-3:] == "mov" {
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := allInt(t, slow, ch); !slices.Equal(got, want) {
				t.Fatalf("a byte at a time: %d samples, want %d", len(got), len(want))
			}
			if err := slow.SeekFrame(0); !errors.Is(err, audio.ErrNotSeekable) {
				t.Error("SeekFrame without Seek:", err)
			}
		})
	}
}

// FuzzCompressed damages files of ADPCM.
func FuzzCompressed(f *testing.F) {
	names := []string{"ima.wav", "ms.wav", "qt.aifc", "ms.avi", "ima.mov", "ms.mkv"}
	for i, name := range names {
		b, err := os.ReadFile("testdata/adpcm/" + name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(uint8(i), b)
	}
	f.Fuzz(func(t *testing.T, kind uint8, b []byte) {
		r, err := openCompressed(t, names[int(kind)%len(names)], bytes.NewReader(b))
		if err != nil {
			return
		}
		buf := make([]float32, max(1<<12, r.Format().Channels))
		for range 1000 {
			if _, err := r.ReadFloat32(buf); err != nil && !errors.Is(err, audio.ErrDamaged) {
				break
			}
		}
		if err := r.SeekFrame(int64(len(b))); err == nil {
			r.ReadFloat32(buf)
		}
		r.SeekFrame(1)
		r.ReadFloat32(buf)
	})
}
