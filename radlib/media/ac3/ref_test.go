package ac3

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func ffmpeg(t testing.TB, args ...string) []byte {
	t.Helper()
	cmd := exec.Command("ffmpeg", append([]string{"-hide_banner", "-loglevel", "error", "-nostdin", "-y"}, args...)...)
	cmd.Stderr = os.Stderr
	b, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func floats(b []byte) []float32 {
	x := make([]float32, len(b)/4)
	for i := range x {
		x[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
	}
	return x
}

func snr(got, want []float32) float64 {
	var s, e float64
	for i := range min(len(got), len(want)) {
		s += float64(want[i]) * float64(want[i])
		e += float64(want[i]-got[i]) * float64(want[i]-got[i])
	}
	return 10 * math.Log10(s/max(e, 1e-30))
}

// readAll reads the rest of a file.
func readAll(t testing.TB, r *Reader) []float32 {
	t.Helper()
	var got []float32
	buf := make([]float32, 8192*r.Format().Channels)
	for {
		n, err := r.ReadFloat32(buf)
		got = append(got, buf[:n]...)
		if errors.Is(err, io.EOF) {
			return got
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

// quiet returns a file of frames in which no value is noise, since every
// decoder has its own.
func quiet(t testing.TB, b []byte) []byte {
	t.Helper()
	out := bytes.Clone(b)
	d := newDecoder(true)
	if _, err := d.probe(b); err != nil {
		t.Fatal(err)
	}
	s := &stream{frame: frame{m: &d.m}}
	d.streams = append(d.streams, s)
	at := 0
	s.dithersAt = func(pos int) {
		if !s.dithers {
			t.Fatal("noise that can't be turned off")
		}
		for i := range s.full {
			out[at+(pos+i)/8] &^= 0x80 >> ((pos + i) % 8)
		}
	}
	for at < len(b) {
		h, err := parseHeader(b[at:])
		if err != nil {
			t.Fatal(err)
		}
		if err := d.parse(0, b[at:], &h); err != nil {
			t.Fatal(err)
		}
		f := out[at : at+h.size]
		seal(f)
		at += h.size
	}
	return out
}

// TestQuiet is for testdata/gen.sh.
func TestQuiet(t *testing.T) {
	names := strings.Fields(os.Getenv("RADLIB_AC3_QUIET"))
	if len(names) == 0 {
		t.Skip("RADLIB_AC3_QUIET is not set")
	}
	for _, name := range names {
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, quiet(t, b), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// seal puts the right checksum at the end of a frame.
func seal(f []byte) {
	n := len(f) - 2
	binary.BigEndian.PutUint16(f[n:], checksum(f[2:n]))
}

// compare decodes a file with FFmpeg too and says how far apart the two are.
func compare(t *testing.T, name string, half, full bool) float64 {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewReader(bytes.NewReader(b), &Options{FullRange: full})
	if err != nil {
		t.Fatal(err)
	}
	got := readAll(t, r)
	args := []string{"-i", name}
	if full {
		args = append([]string{"-drc_scale", "0"}, args...)
	}
	if r.Format().Channels == 1 {
		args = append(args, "-af", "pan=mono|c0=c0")
	}
	want := floats(ffmpeg(t, append(args, "-f", "f32le", "-")...))
	if n := r.Length(); len(got) == 0 || n >= 0 && int64(len(got)) != n*int64(r.Format().Channels) {
		t.Errorf("%d values, length %d", len(got), n)
	}
	if len(got) != len(want) {
		t.Logf("%d values, FFmpeg has %d", len(got), len(want))
	}
	if half && len(got) == len(want) {
		got, want = got[len(got)/2:], want[len(got)/2:]
	}
	return snr(got, want)
}

// TestFiles compares the files of the folder RADLIB_AC3_FILES with FFmpeg's
// decoder.
func TestFiles(t *testing.T) {
	names, _ := filepath.Glob(filepath.Join(os.Getenv("RADLIB_AC3_FILES"), "*"))
	if os.Getenv("RADLIB_AC3_FILES") == "" {
		t.Skip("RADLIB_AC3_FILES is not set")
	}
	for _, name := range names {
		t.Run(filepath.Base(name), func(t *testing.T) {
			t.Logf("%.1f dB", compare(t, name, false, false))
		})
	}
}
