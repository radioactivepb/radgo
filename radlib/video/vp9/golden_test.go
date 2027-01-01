package vp9

import (
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/video/internal/codec"
	"git.radon.win/radon/radgo/radlib/video/internal/streamtest"
)

func init() { codec.DebugPanics = true }

// TestGolden decodes the clips in testdata and those of internal/vp9 and
// compares all samples with those of vpxdec, libvpx's decoder, whose
// checksums are in testdata/sums.txt. testdata/make.sh made both.
func TestGolden(t *testing.T) {
	sums, err := os.ReadFile("testdata/sums.txt")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(sums)), "\n") {
		sum, name, _ := strings.Cut(line, " ")
		path := filepath.Join("testdata", name)
		for _, threads := range []int{1, 2, 7} {
			t.Run(fmt.Sprintf("%s/%d", filepath.Base(name), threads), func(t *testing.T) {
				packets := streamtest.ReadIVF(t, path)
				h := md5.New()
				n := 0
				add := func(frames []*Frame, err error) {
					if err != nil {
						t.Fatalf("after %d frames: %v", n, err)
					}
					for _, f := range frames {
						for _, p := range f.Planes {
							h.Write(p)
						}
						f.Release()
						n++
					}
				}
				check := func(how string) {
					if got := hex.EncodeToString(h.Sum(nil)); got != sum {
						t.Errorf("%s: md5 %s, want %s (%d frames)", how, got, sum, n)
					}
					h.Reset()
					n = 0
				}
				d := Decoder{Threads: threads}
				for _, p := range packets {
					add(d.Push(p, 0))
				}
				add(d.Drain())
				check("Push")
				for _, p := range packets {
					add(d.Decode(p))
				}
				check("Decode")
			})
		}
	}
}

// FuzzDecode feeds changed streams to the decoder: it must return an error or
// frames, never panic or hang.
func FuzzDecode(f *testing.F) {
	for _, dir := range []string{"testdata", "../internal/vp9/testdata"} {
		files, _ := filepath.Glob(filepath.Join(dir, "*.ivf"))
		for _, name := range files {
			if data, err := os.ReadFile(name); err == nil && len(data) < 15000 {
				f.Add(data)
			}
		}
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		packets, err := streamtest.IVF(data)
		if err != nil {
			return
		}
		d := Decoder{MaxPixels: 1 << 18, Threads: 1 + len(data)%3}
		for i, p := range packets {
			frames, _ := d.Push(p, int64(i))
			for _, f := range frames {
				f.Release()
			}
		}
		for {
			if _, err := d.Drain(); err == nil {
				break
			}
		}
	})
}

// BenchmarkPush decodes a clip for playback: a committed one, or the IVF file
// that RADLIB_VP9_CLIP names. RADLIB_VP9_THREADS is Decoder.Threads.
func BenchmarkPush(b *testing.B) {
	name := os.Getenv("RADLIB_VP9_CLIP")
	if name == "" {
		name = "testdata/tiles.ivf"
	}
	threads := 0
	fmt.Sscan(os.Getenv("RADLIB_VP9_THREADS"), &threads)
	packets := streamtest.ReadIVF(b, name)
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
