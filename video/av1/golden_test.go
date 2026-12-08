//go:build av1wip

package av1

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestGolden decodes the streams in testdata and compares the SHA-256 of
// the output planes (as written by TestReference) with dav1d's output.
// The streams were made with libaom, rav1e and SVT-AV1 from ffmpeg's
// synthetic sources; testdata/sums.txt holds dav1d's results.
func TestGolden(t *testing.T) {
	f, err := os.Open("testdata/sums.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	n := 0
	for sc.Scan() {
		sum, name, ok := strings.Cut(sc.Text(), " ")
		if !ok {
			continue
		}
		n++
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("testdata", name))
			if err != nil {
				t.Fatal(err)
			}
			var d Decoder
			frames, err := d.Decode(data)
			if err != nil {
				t.Fatal(err)
			}
			h := sha256.New()
			for _, fr := range frames {
				h.Write(appendPlanes(nil, fr))
			}
			if got := hex.EncodeToString(h.Sum(nil)); got != sum {
				t.Errorf("sha256 %s, want %s (%d frames)", got, sum, len(frames))
			}
		})
	}
	if n == 0 {
		t.Fatal("no golden streams")
	}
}

// FuzzDecode feeds mutated streams to the decoder: it must return an error
// or frames, never panic or hang.
func FuzzDecode(f *testing.F) {
	files, _ := filepath.Glob("testdata/*.obu")
	for _, name := range files {
		data, err := os.ReadFile(name)
		if err == nil && len(data) < 8000 {
			f.Add(data)
		}
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		d := Decoder{MaxPixels: 1 << 18}
		d.Decode(data)
	})
}
