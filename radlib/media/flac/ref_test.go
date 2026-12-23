package flac

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/media/audio"
)

// TestReferenceDecoder has the flac tool decode the streams of the test
// encoder, so the features the other tests rely on are real FLAC, and
// reads files the tool and ffmpeg encode. RADLIB_FLAC_REF=1 enables it.
func TestReferenceDecoder(t *testing.T) {
	if os.Getenv("RADLIB_FLAC_REF") == "" {
		t.Skip("RADLIB_FLAC_REF not set")
	}
	dir := t.TempDir()
	run := func(name string, args ...string) []byte {
		t.Helper()
		var stderr bytes.Buffer
		c := exec.Command(name, args...)
		c.Stderr = &stderr
		out, err := c.Output()
		if err != nil {
			t.Fatalf("%s %v: %v\n%s", name, args, err, stderr.Bytes())
		}
		return out
	}
	path := filepath.Join(dir, "x.flac")
	for bps := 4; bps <= 32; bps++ {
		for i := range 4 {
			ch := 1 + (bps+i)%8
			if i == 0 {
				ch = 2
			}
			s := newSynth(uint64(1000+bps*4+i), bps, ch, 20000)
			s.variable, s.block = i%2 == 1, 4096
			if err := os.WriteFile(path, s.encode(), 0o600); err != nil {
				t.Fatal(err)
			}
			// Both check the MD5 of the samples too.
			if bps%8 != 0 {
				run("flac", "-t", "-s", path)
				continue
			}
			raw := run("flac", "-d", "-s", "-c", "--force-raw-format", "--endian=little", "--sign=signed", path)
			size := (bps + 7) / 8
			want := s.interleaved()
			if len(raw) != size*len(want) {
				t.Fatalf("%d bits: flac gives %d bytes", bps, len(raw))
			}
			var b [4]byte
			for j, v := range want {
				binary.LittleEndian.PutUint32(b[:], uint32(v))
				if !bytes.Equal(raw[j*size:(j+1)*size], b[:size]) {
					t.Fatalf("%d bits: flac differs at sample %d", bps, j)
				}
			}
		}
	}

	for _, format := range []string{"s16", "s32"} {
		for _, layout := range []string{"mono", "stereo", "5.1", "7.1"} {
			for i, enc := range [][]string{
				{"flac", "-0"}, {"flac", "-8", "-p"}, {"flac", "-8", "-e", "--lax", "-l", "32", "-b", "16384"}, {"flac", "--ogg"},
				{"ffmpeg", "-compression_level", "12"}, {"ffmpeg", "-frame_size", "50"}, {"ffmpeg", "-f", "ogg"}, {"ffmpeg", "-f", "matroska"},
			} {
				name := fmt.Sprintf("%s %s %v", format, layout, enc)
				src := []string{"-v", "error", "-y", "-f", "lavfi", "-i", "anoisesrc=d=1.5:r=48000:c=pink:seed=3", "-af", "aformat=channel_layouts=" + layout}
				if enc[0] == "ffmpeg" {
					run("ffmpeg", append(append(src, "-c:a", "flac", "-sample_fmt", format), append(enc[1:], path)...)...)
				} else {
					wav := filepath.Join(dir, "x.wav")
					run("ffmpeg", append(src, "-bitexact", "-c:a", map[string]string{"s16": "pcm_s16le", "s32": "pcm_s32le"}[format], wav)...)
					run("flac", append(enc[1:], "-s", "-f", "-o", path, wav)...)
				}
				b, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				var r *Reader
				if i == 7 {
					r = openMatroska(t, b)
				} else {
					r = open(t, bytes.NewReader(b), &Options{VerifyMD5: true})
				}
				got, errs := readAll(t, r.ReadInt32, r.Format().Channels)
				if errs != 0 || len(got) != 72000*r.Format().Channels || r.info.md5 == [16]byte{} && enc[0] == "flac" {
					t.Errorf("%s: %d samples, %d errors", name, len(got), errs)
				}
				seekLikeRead(t, name, r, got)
			}
		}
	}
}

// seekLikeRead compares reads after SeekFrame with all, the samples of a
// read from the start.
func seekLikeRead(t *testing.T, name string, r *Reader, all []int32) {
	t.Helper()
	ch := r.Format().Channels
	rng := rand.New(rand.NewPCG(1, uint64(len(all))))
	buf := make([]int32, 64*ch)
	for range 25 {
		pos := rng.IntN(len(all) / ch)
		if err := r.SeekFrame(int64(pos)); err != nil {
			t.Errorf("%s: position %d: %v", name, pos, err)
			return
		}
		n, err := r.ReadInt32(buf)
		if err != nil {
			t.Errorf("%s: position %d: %v", name, pos, err)
			return
		}
		for i, v := range buf[:n] {
			if v != all[pos*ch+i] {
				t.Errorf("%s: position %d: wrong sample %d", name, pos, i)
				return
			}
		}
	}
}

// TestDecoderTestbench reads the FLAC decoder testbench of the IETF CELLAR
// group (https://github.com/ietf-wg-cellar/flac-test-files, CC0, 440 MB,
// not copied here). RADLIB_FLAC_TESTBENCH is its directory. Every file
// has an MD5 of its samples.
func TestDecoderTestbench(t *testing.T) {
	dir := os.Getenv("RADLIB_FLAC_TESTBENCH")
	if dir == "" {
		t.Skip("RADLIB_FLAC_TESTBENCH not set")
	}
	// Files that must fail, by the start of the name.
	want := map[string]error{
		"uncommon/01": ErrUnsupported, // the format changes in mid stream
		"uncommon/02": ErrUnsupported,
		"uncommon/03": ErrUnsupported,
		"uncommon/04": ErrUnsupported,
		"uncommon/10": ErrFormat, // no fLaC and no STREAMINFO
		"uncommon/11": ErrFormat,
		"faulty/03":   ErrUnsupported, // STREAMINFO is wrong
		"faulty/04":   ErrUnsupported,
		"faulty/06":   ErrFormat,
		"faulty/07":   ErrFormat,
		"faulty/08":   audio.ErrDamaged, // blocks of 65,536 samples
		"faulty/11":   nil,              // has no frames where the header ends
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*", "*.flac"))
	if len(files) != 86 {
		t.Fatalf("%d files", len(files))
	}
	for _, path := range files {
		name := filepath.Base(filepath.Dir(path)) + "/" + filepath.Base(path)
		expect, special := want[name[:strings.Index(name, "/")+3]]
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		r, err := NewReader(f, &Options{VerifyMD5: true})
		var all []int32
		if err == nil {
			buf := make([]int32, 1<<16)
			for err == nil {
				var n int
				n, err = r.ReadInt32(buf)
				all = append(all, buf[:n]...)
			}
		}
		if special {
			if expect != nil && !errors.Is(err, expect) {
				t.Errorf("%s: %v, want %v", name, err, expect)
			}
		} else if err.Error() != "EOF" || r.info.md5 == [16]byte{} {
			t.Errorf("%s: %v", name, err)
		} else {
			seekLikeRead(t, name, r, all)
		}
		f.Close()
	}
}
