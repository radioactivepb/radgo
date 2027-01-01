package mpeg4

import (
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/video/internal/streamtest"
)

// randomStreams is the number of streams of randomStream in testdata/sums.txt.
const randomStreams = 150

// writers are the encoders that have rules of their own, with the number of
// streams of each there.
var writers = []string{
	"DivX400b100", "DivX500b413", "DivX501b413", "DivX503b1393p", "DivX503b1814",
	"XviD0001", "XviD0012", "XviD0050", "FFmpeg0.4.6b4669", "FFmpeg0.4.9b4670", "Lavc60.1.100",
}

const streamsOfWriter = 12

// streams returns the streams of the tests by name: the clips in testdata and
// random ones.
func streams(t testing.TB) (names []string, data map[string][]byte) {
	files, err := filepath.Glob("testdata/*.m4v")
	if err != nil {
		t.Fatal(err)
	}
	data = map[string][]byte{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, filepath.Base(f))
		data[filepath.Base(f)] = b
	}
	for i := range randomStreams {
		name := fmt.Sprintf("random%d", i)
		names = append(names, name)
		data[name] = randomStream(int64(i))
	}
	for _, w := range writers {
		for i := range streamsOfWriter {
			name := fmt.Sprintf("random-%s-%d", w, i)
			names = append(names, name)
			data[name] = randomStreamOf(int64(i), streamKind{userData: w})
		}
	}
	return names, data
}

// digest returns one checksum for those of the frames.
func digest(sums []string) string {
	h := md5.Sum([]byte(strings.Join(sums, "\n")))
	return hex.EncodeToString(h[:])
}

// TestGolden compares all samples of the frames with those of FFmpeg's
// decoder, whose checksums are in testdata/sums.txt.
func TestGolden(t *testing.T) {
	file, err := os.ReadFile("testdata/sums.txt")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(file)), "\n") {
		name, sum, _ := strings.Cut(line, " ")
		want[name] = sum
	}
	names, data := streams(t)
	for i, name := range names {
		packets := split(data[name])
		threads := []int{1, 2, 7}
		if strings.HasPrefix(name, "random") {
			threads = threads[i%3:][:1]
		}
		for _, n := range threads {
			sums, damaged := decodeAll(t, &Decoder{Threads: n}, packets)
			if got := digest(sums); got != want[name] || damaged > 0 {
				t.Errorf("%s with %d threads: %s, want %s (%d frames, %d damaged)", name, n, got, want[name], len(sums), damaged)
			}
		}
	}
}

// TestReference makes FFmpeg decode the streams and compares its frames with
// those here. RADLIB_MPEG4_UPDATE=1 writes testdata/sums.txt from them.
func TestReference(t *testing.T) {
	update := os.Getenv("RADLIB_MPEG4_UPDATE") != ""
	if !update && os.Getenv("RADLIB_MPEG4_REF") == "" {
		t.Skip("RADLIB_MPEG4_REF is not set")
	}
	streamtest.HaveFFmpeg(t)
	names, data := streams(t)
	path := filepath.Join(t.TempDir(), "stream.m4v")
	var file strings.Builder
	for _, name := range names {
		if err := os.WriteFile(path, data[name], 0o644); err != nil {
			t.Fatal(err)
		}
		// This transform, no vector code, as some of that is less exact, and one
		// thread, as with more some vectors of interlaced B pictures are lost.
		out, err := exec.Command("ffmpeg", "-v", "error", "-threads", "1", "-cpuflags", "0", "-ec", "0", "-idct", "simple", "-flags", "bitexact",
			"-f", "m4v", "-i", path, "-fps_mode", "passthrough", "-f", "framemd5", "-").Output()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var want []string
		for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			if !strings.HasPrefix(line, "#") {
				want = append(want, strings.TrimSpace(line[strings.LastIndex(line, ",")+1:]))
			}
		}
		got, _ := decodeAll(t, &Decoder{}, split(data[name]))
		if len(got) != len(want) {
			t.Errorf("%s: %d frames, want %d", name, len(got), len(want))
			continue
		}
		for i := range got {
			if got[i] != want[i] {
				t.Errorf("%s: frame %d differs", name, i)
				break
			}
		}
		fmt.Fprintln(&file, name, digest(want))
	}
	if update {
		if err := os.WriteFile("testdata/sums.txt", []byte(file.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// BenchmarkPush decodes a clip for playback: a committed one, or the
// elementary stream that RADLIB_MPEG4_CLIP names. RADLIB_MPEG4_THREADS is
// Decoder.Threads.
func BenchmarkPush(b *testing.B) {
	name := os.Getenv("RADLIB_MPEG4_CLIP")
	if name == "" {
		name = "testdata/quarter.m4v"
	}
	threads := 0
	fmt.Sscan(os.Getenv("RADLIB_MPEG4_THREADS"), &threads)
	data, err := os.ReadFile(name)
	if err != nil {
		b.Fatal(err)
	}
	packets := split(data)
	frames := 0
	b.ResetTimer()
	for range b.N {
		d := Decoder{Threads: threads}
		take := func(fs []*Frame, err error) {
			if err != nil {
				b.Fatal(err)
			}
			frames += len(fs)
			for _, f := range fs {
				f.Release()
			}
		}
		for _, p := range packets {
			take(d.Push(p, 0))
		}
		take(d.Drain())
	}
	b.ReportMetric(float64(frames)/b.Elapsed().Seconds(), "frames/s")
}
