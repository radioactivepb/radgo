package vp9

import (
	"bufio"
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/media/matroska"
	"git.radon.win/radon/radgo/radlib/video/internal/streamtest"
)

// TestVectors compares the frames of the libvpx project's test vectors with
// their checksums. They are too large to keep here. RADLIB_VP9_VECTORS is a
// folder with them, NAME.webm or NAME.ivf beside NAME.webm.md5; the names are
// in libvpx's test/test_vectors.cc and the files at
// https://storage.googleapis.com/downloads.webmproject.org/test_data/libvpx/.
func TestVectors(t *testing.T) {
	dir := os.Getenv("RADLIB_VP9_VECTORS")
	if dir == "" {
		t.Skip("RADLIB_VP9_VECTORS is not set")
	}
	sums, err := filepath.Glob(filepath.Join(dir, "*.md5"))
	if err != nil || len(sums) == 0 {
		t.Fatalf("no vectors in %s: %v", dir, err)
	}
	for _, sum := range sums {
		path := strings.TrimSuffix(sum, ".md5")
		t.Run(filepath.Base(path), func(t *testing.T) {
			t.Parallel()
			text, err := os.ReadFile(sum)
			if err != nil {
				t.Fatal(err)
			}
			var want []string
			for s := bufio.NewScanner(bytes.NewReader(text)); s.Scan(); {
				if f := strings.Fields(s.Text()); len(f) > 0 {
					want = append(want, f[0])
				}
			}
			n := 0
			check := func(frames []*Frame, err error) {
				if err != nil {
					t.Fatalf("after frame %d: %v", n, err)
				}
				for _, f := range frames {
					if n >= len(want) || frameSum(f) != want[n] {
						t.Fatalf("frame %d (%dx%d) of %d is wrong", n, f.Width, f.Height, len(want))
					}
					n++
					f.Release()
				}
			}
			var d Decoder
			for _, p := range readPackets(t, path) {
				check(d.Push(p, 0))
			}
			check(d.Drain())
			if n != len(want) {
				t.Fatalf("%d frames, want %d", n, len(want))
			}
		})
	}
}

func frameSum(f *Frame) string {
	h := md5.New()
	for _, p := range f.Planes {
		h.Write(p)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// readPackets returns the packets of the video of a WebM or IVF file.
func readPackets(t testing.TB, path string) (packets [][]byte) {
	if filepath.Ext(path) == ".ivf" {
		return streamtest.ReadIVF(t, path)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r, err := matroska.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	for {
		p, err := r.ReadPacket()
		if errors.Is(err, io.EOF) {
			return packets
		}
		if err != nil {
			t.Fatal(err)
		}
		packets = append(packets, bytes.Clone(p.Data))
	}
}
