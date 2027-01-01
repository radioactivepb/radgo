package mp3

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// TestConformance decodes the ISO conformance streams for Layer III
// (11172-4 and 13818-4) as minimp3 has them, with 16-bit reference output:
// https://github.com/lieff/minimp3, directory vectors (CC0 1.0). They are
// not copied here; RADLIB_MP3_VECTORS is that directory.
//
// The standard calls a decoder fully accurate if the RMS of the difference
// is below 2^-15/sqrt(12) and the largest one at most 2^-14 of full scale.
// The rounding of the reference to 16 bits alone comes to that RMS, so the
// output is rounded in the same way before it is compared.
func TestConformance(t *testing.T) {
	dir := os.Getenv("RADLIB_MP3_VECTORS")
	if dir == "" {
		t.Skip("RADLIB_MP3_VECTORS not set")
	}
	var files []string
	for _, p := range []string{"l3-*.bit", "M2L3*.bit", "ILL2_layer3.bit"} {
		m, _ := filepath.Glob(filepath.Join(dir, p))
		files = append(files, m...)
	}
	tested := 0
	for _, path := range files {
		name := filepath.Base(path)
		file, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(strings.TrimSuffix(path, "bit") + "pcm")
		if err != nil || len(raw) == 0 {
			continue
		}
		r, err := NewReader(bytes.NewReader(file), nil)
		if err != nil {
			t.Logf("%-46s %v", name, err)
			continue
		}
		want := make([]float64, len(raw)/2)
		for i := range want {
			want[i] = float64(int16(binary.LittleEndian.Uint16(raw[2*i:])))
		}
		if name == "l3-he_mode.bit" {
			// The channels change. Give everything in stereo here, and
			// double the mono frames of the reference.
			r.f.Channels = 2
			want = stereoReference(t, file, want)
		}
		got, errs := decodeAll(t, r)
		ch := r.f.Channels
		// The reference leaves out frames that need data from before the
		// start, and has nothing cut.
		best, bestAt := math.Inf(1), 0
		for at := 0; at <= 4*1152*ch && at+1000 < len(got); at += ch {
			sum := 0.0
			n := min(len(want), len(got)-at, 20000)
			for i, w := range want[:n] {
				d := float64(got[at+i])*32768 - w
				sum += d * d
			}
			if sum /= float64(n); sum < best {
				best, bestAt = sum, at
			}
		}
		n := min(len(want), len(got)-bestAt)
		var sum, exact, top, peak float64
		for i, w := range want[:n] {
			v := float64(got[bestAt+i]) * 32768
			exact += (v - w) * (v - w)
			peak = math.Max(peak, math.Abs(v)/32768)
			d := math.Max(-32768, math.Min(32767, math.Round(v))) - w
			sum += d * d
			top = math.Max(top, math.Abs(d))
		}
		rms := math.Sqrt(sum/float64(n)) / 32768
		limit := math.Exp2(-15) / math.Sqrt(12)
		t.Logf("%-46s %7d of %7d from %5d: RMS %.2e (%.0f%% of the limit), max %.0f/2^15, unrounded RMS %.3f/2^15, peak %.2f, %d errors",
			name, n, len(want), bestAt, rms, 100*rms/limit, top, math.Sqrt(exact/float64(n)), peak, errs)
		if strings.Contains(name, "nonstandard") || strings.HasPrefix(name, "ILL") {
			continue
		}
		tested++
		cut := 0 // the last frame of these is not complete
		if name == "l3-compl.bit" || name == "l3-sin1k0db.bit" {
			cut = 1
		}
		if rms >= limit || top > 2 || errs != cut || n != len(want) {
			t.Errorf("%s: not accurate", name)
		}
	}
	if tested != 18 {
		t.Errorf("%d streams, want 18", tested)
	}
}

func stereoReference(t *testing.T, file []byte, pcm []float64) (out []float64) {
	for at := 0; at < len(file); {
		h, ok := parseHeader(file[at:])
		if !ok {
			t.Fatalf("no frame at %d", at)
		}
		at += h.size
		if h.mono {
			for _, v := range pcm[:1152] {
				out = append(out, v, v)
			}
			pcm = pcm[1152:]
		} else {
			out = append(out, pcm[:2304]...)
			pcm = pcm[2304:]
		}
	}
	return out
}

// TestFFmpeg compares with FFmpeg's floating-point decoder, on files that
// FFmpeg encodes with LAME and Shine, and on random streams with all
// features. RADLIB_MP3_REF=1 enables it.
func TestFFmpeg(t *testing.T) {
	if os.Getenv("RADLIB_MP3_REF") == "" {
		t.Skip("RADLIB_MP3_REF not set")
	}
	dir := t.TempDir()
	in, out := filepath.Join(dir, "x.mp3"), filepath.Join(dir, "x.f32")
	sound := func(rate, ch int, sec float64) string {
		// Beats make short blocks, the noise differs between the channels.
		return fmt.Sprintf("aevalsrc=exprs=%s:s=%d:d=%g", strings.Join([]string{
			"0.3*sin(2*PI*440*t)+0.4*(random(0)-0.5)*exp(-20*mod(t\\,0.17))",
			"0.3*sin(2*PI*550*t)+0.4*(random(1)-0.5)*exp(-30*mod(t\\,0.23))"}[:ch], "|"), rate, sec)
	}
	codec := "mp3float" // or that of Layer I or II
	decode := func(file []byte) []float32 {
		t.Helper()
		if err := os.WriteFile(in, file, 0o600); err != nil {
			t.Fatal(err)
		}
		run(t, "ffmpeg", "-v", "quiet", "-y", "-c:a", codec, "-i", in, "-f", "f32le", "-c:a", "pcm_f32le", out)
		b, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		pcm := make([]float32, len(b)/4)
		for i := range pcm {
			pcm[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
		}
		return pcm
	}
	// compare allows differences in parts of the loudest sample if that is
	// over 1. more is how many samples FFmpeg leaves out at the end.
	compare := func(name string, file []byte, limit float64, more int) *Reader {
		t.Helper()
		want := decode(file)
		r, err := NewReader(bytes.NewReader(file), nil)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			return nil
		}
		got, errs := decodeAll(t, r)
		if len(got) != len(want)+more || errs != 0 {
			t.Errorf("%s: %d samples, want %d; %d errors", name, len(got), len(want), errs)
		}
		top, peak, at := 0.0, 1.0, 0
		for i := range min(len(got), len(want)) {
			if d := math.Abs(float64(got[i]) - float64(want[i])); d > top {
				top, at = d, i
			}
			peak = max(peak, math.Abs(float64(want[i])))
		}
		t.Logf("%-40s %8d samples, peak %.2f, largest difference %.1e of it", name, len(got), peak, top/peak)
		if top/peak > limit {
			t.Errorf("%s: sample %d of %d is %v, want %v", name, at, len(want), got[at], want[at])
		}
		if r.Length() != int64(len(got)/r.f.Channels) {
			t.Errorf("%s: length %d", name, r.Length())
		}
		return r
	}
	encode := func(rate, ch int, sec float64, args ...string) []byte {
		t.Helper()
		a := append([]string{"-v", "error", "-y", "-f", "lavfi", "-i", sound(rate, ch, sec)}, args...)
		run(t, "ffmpeg", append(a, in)...)
		b, err := os.ReadFile(in)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}

	for _, rate := range []int{8000, 11025, 12000, 16000, 22050, 24000, 32000, 44100, 48000} {
		for _, ch := range []int{1, 2} {
			for _, opt := range [][]string{
				{"-b:a", "64k"}, {"-q:a", "2"}, {"-q:a", "9"}, {"-b:a", "160k", "-joint_stereo", "0"}, {"-abr", "1", "-b:a", "48k"},
			} {
				name := fmt.Sprintf("%d Hz, %d channels, %v", rate, ch, opt)
				file := encode(rate, ch, 2, append([]string{"-c:a", "libmp3lame"}, opt...)...)
				r := compare(name, file, 4e-6, 0)
				if want := int64(2 * rate); r != nil && r.Length() != want {
					t.Errorf("%s: length %d, want that of the source, %d", name, r.Length(), want)
				}
			}
		}
	}
	// FFmpeg rounds large values to integers, hence the higher limit. It
	// takes the illegal intensity positions of MPEG-2 for legal
	// ones, so there is no intensity stereo in these. The conformance
	// streams test45 and test46 have it.
	for version := 1; version <= 3; version++ {
		for rate := range 3 {
			for i := range 6 {
				s := newSynth(uint64(i), version, rate, 100)
				s.mono, s.crc = i%3 == 0, i%2 == 0
				s.noIS = version != 1
				// FFmpeg says that it does not support mixed blocks at 8 kHz.
				s.noMixed = version == 3 && rate == 2
				compare(fmt.Sprintf("random stream, MPEG %d, rate %d, %d", version, rate, i), s.encode(), 1e-5, 0)
			}
		}
	}
	// The header of these says that there is neither delay nor padding, so
	// the last 529 samples come out of the decoder after the last frame.
	for _, rate := range []int{32000, 44100, 48000} {
		compare(fmt.Sprintf("shine, %d Hz", rate), encode(rate, 2, 1, "-c:a", "libshine", "-b:a", "128k"), 4e-6, 2*decoderDelay)
	}

	// Layer II, from FFmpeg's encoder at every bit rate that it takes.
	codec = "mp2float"
	out2 := filepath.Join(dir, "x.mp2")
	files := 0
	for _, rate := range []int{16000, 22050, 24000, 32000, 44100, 48000} {
		for _, ch := range []int{1, 2} {
			kbits := []int{32, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 384}
			if rate < 32000 {
				kbits = []int{8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160}
			}
			for _, kbit := range kbits {
				c := exec.Command("ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i", sound(rate, ch, 1), "-c:a", "mp2", "-b:a", fmt.Sprintf("%dk", kbit), out2)
				if c.Run() != nil {
					continue // not a rate for this number of channels
				}
				b, err := os.ReadFile(out2)
				if err != nil {
					t.Fatal(err)
				}
				compare(fmt.Sprintf("mp2, %d Hz, %d channels, %d kbit/s", rate, ch, kbit), b, 1e-5, 0)
				files++
			}
		}
	}
	if files < 100 {
		t.Errorf("only %d files of Layer II", files)
	}
	// Random streams of both layers, with everything that they can have,
	// their checksums checked by FFmpeg as well. FFmpeg gets them in
	// Matroska, since its reader of bare streams skips the first frames of
	// some of these.
	for layer := 1; layer <= 2; layer++ {
		codec = fmt.Sprintf("mp%dfloat", layer)
		for version := 1; version <= 2; version++ {
			for rate := range 3 {
				for i := range 4 {
					s := newStream12(uint64(100*version+10*rate+i), layer, version, rate, 100)
					s.mono, s.crc = i == 0, i&1 == 1
					s.kbit = goodKbit(s.rng, layer, version, s.mono)
					// In joint stereo of Layer I FFmpeg takes more bits for
					// the checksum than the standard says.
					s.noJoint = layer == 1 && s.crc
					name := fmt.Sprintf("random layer %d, MPEG %d, rate %d, %d", layer, version, rate, i)
					file := s.encode()
					if err := os.WriteFile(in, matroska12(t, s), 0o600); err != nil {
						t.Fatal(err)
					}
					run(t, "ffmpeg", "-v", "error", "-y", "-c:a", codec, "-i", in, "-f", "f32le", "-c:a", "pcm_f32le", out)
					raw, err := os.ReadFile(out)
					if err != nil {
						t.Fatal(err)
					}
					r, err := NewReader(bytes.NewReader(file), nil)
					if err != nil {
						t.Fatal(name, err)
					}
					got, errs := decodeAll(t, r)
					if len(raw) != 4*len(got) || errs != 0 {
						t.Fatalf("%s: %d samples, FFmpeg %d, %d errors", name, len(got), len(raw)/4, errs)
					}
					top, peak := 0.0, 1.0
					for j, v := range got {
						want := float64(math.Float32frombits(binary.LittleEndian.Uint32(raw[4*j:])))
						top, peak = max(top, math.Abs(float64(v)-want)), max(peak, math.Abs(want))
					}
					t.Logf("%-40s %8d samples, peak %.2f, largest difference %.1e of it", name, len(got), peak, top/peak)
					if top > 1e-5*peak {
						t.Errorf("%s: differs by %g", name, top)
					}
					if s.crc {
						run(t, "ffmpeg", "-v", "error", "-xerror", "-err_detect", "crccheck+explode", "-c:a", codec, "-i", in, "-f", "null", "-")
					}
				}
			}
		}
	}
}

// TestFFmpegContainers reads Layer II from containers that FFmpeg writes,
// and compares with the bare stream. RADLIB_MP3_REF=1 enables it.
func TestFFmpegContainers(t *testing.T) {
	if os.Getenv("RADLIB_MP3_REF") == "" {
		t.Skip("RADLIB_MP3_REF not set")
	}
	dir := t.TempDir()
	for _, rate := range []string{"48000", "22050"} {
		bare := filepath.Join(dir, rate+".mp2")
		run(t, "ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=d=3:r="+rate, "-ac", "2", "-c:a", "mp2", bare)
		b, err := os.ReadFile(bare)
		if err != nil {
			t.Fatal(err)
		}
		want, _ := decodeAll(t, open(t, bytes.NewReader(b)))
		for i, ext := range []string{"mka", "mp4"} {
			path := filepath.Join(dir, rate+"."+ext)
			run(t, "ffmpeg", "-v", "error", "-i", bare, "-c:a", "copy", path)
			file, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			r := containers[i].reader(t, bytes.NewReader(file))
			got, damaged := decodeAll(t, r)
			if damaged != 0 {
				t.Errorf("%s at %s: %d errors", ext, rate, damaged)
			}
			same(t, ext, got, want)
			for _, pos := range []int64{40000, 0, 1153, 12345} {
				checkSeek(t, r, got, pos)
			}
		}
	}
}

// TestOtherFiles opens every regular file in the folders of
// RADLIB_MP3_SCAN, a list like PATH, and logs those that are taken for MPEG
// audio or for one that is refused. A .wav file must not be.
func TestOtherFiles(t *testing.T) {
	dirs := os.Getenv("RADLIB_MP3_SCAN")
	if dirs == "" {
		t.Skip("RADLIB_MP3_SCAN not set")
	}
	paths := make(chan string)
	var files, waves, layers, taken atomic.Int64
	var wg sync.WaitGroup
	for range runtime.GOMAXPROCS(0) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for path := range paths {
				f, err := os.Open(path)
				if err != nil {
					continue
				}
				_, err = NewReader(f, nil)
				f.Close()
				files.Add(1)
				wav := strings.EqualFold(filepath.Ext(path), ".wav")
				if wav {
					waves.Add(1)
				}
				switch {
				case errors.Is(err, ErrFormat):
					continue
				case errors.Is(err, ErrUnsupported):
					layers.Add(1)
				case err == nil:
					taken.Add(1)
				}
				if t.Logf("%s: %v", path, err); wav {
					t.Errorf("%s is a WAVE file", path)
				}
			}
		}()
	}
	for _, dir := range filepath.SplitList(dirs) {
		filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err == nil && d.Type().IsRegular() {
				paths <- path
			}
			return nil
		})
	}
	close(paths)
	wg.Wait()
	t.Logf("%d files, %d of them .wav: %d taken for MPEG audio, %d refused as unsupported", files.Load(), waves.Load(), taken.Load(), layers.Load())
}

func run(t *testing.T, name string, args ...string) {
	t.Helper()
	var stderr bytes.Buffer
	c := exec.Command(name, args...)
	c.Stderr = &stderr
	if err := c.Run(); err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, stderr.Bytes())
	}
}
