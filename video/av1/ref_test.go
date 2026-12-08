//go:build av1wip

package av1

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestReference decodes every *.obu in $RADLIB_AV1_DIR and compares the
// frames with the matching *.yuv written by dav1d (planar, 8-bit samples
// as bytes, higher bit depths as little-endian 16-bit).
func TestReference(t *testing.T) {
	dir := os.Getenv("RADLIB_AV1_DIR")
	if dir == "" {
		t.Skip("RADLIB_AV1_DIR not set")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.obu"))
	for _, f := range files {
		name := filepath.Base(f)
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			want, err := os.ReadFile(strings.TrimSuffix(f, ".obu") + ".yuv")
			if err != nil {
				t.Skip("no .yuv")
			}
			var d Decoder
			frames, err := d.Decode(data)
			if err != nil {
				t.Fatal(err)
			}
			var got []byte
			for _, fr := range frames {
				got = appendPlanes(got, fr)
			}
			if len(got) != len(want) {
				t.Fatalf("got %d bytes in %d frames, want %d", len(got), len(frames), len(want))
			}
			if i := firstDiff(got, want); i >= 0 {
				t.Fatalf("mismatch: %s", describe(frames, i))
			}
		})
	}
}

func appendPlanes(b []byte, f *Frame) []byte {
	add := func(p []uint16) {
		for _, v := range p {
			if f.BitDepth == 8 {
				b = append(b, byte(v))
			} else {
				b = append(b, byte(v), byte(v>>8))
			}
		}
	}
	add(f.Y)
	if !f.Monochrome {
		add(f.U)
		add(f.V)
	}
	return b
}

func firstDiff(a, b []byte) int {
	for i := range a {
		if a[i] != b[i] {
			return i
		}
	}
	return -1
}

func describe(frames []*Frame, off int) string {
	for n, f := range frames {
		bps := 1
		if f.BitDepth > 8 {
			bps = 2
		}
		sizes := []int{len(f.Y), len(f.U), len(f.V)}
		strides := []int{f.YStride, f.CStride, f.CStride}
		for p := 0; p < 3; p++ {
			s := sizes[p] * bps
			if off < s {
				i := off / bps
				return "frame " + itoa(n) + " plane " + itoa(p) + " x " + itoa(i%strides[p]) + " y " + itoa(i/strides[p])
			}
			off -= s
		}
	}
	return "?"
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	s := ""
	neg := i < 0
	if neg {
		i = -i
	}
	for i > 0 {
		s = string(rune('0'+i%10)) + s
		i /= 10
	}
	if neg {
		s = "-" + s
	}
	return s
}
