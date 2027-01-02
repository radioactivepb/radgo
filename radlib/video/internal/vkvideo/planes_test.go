//go:build linux && (amd64 || arm64)

package vkvideo

import (
	"bytes"
	"crypto/md5"
	"fmt"
	"os"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/video"
	"git.radon.win/radon/radgo/radlib/video/internal/hwpic/hwtest"
)

// The physical test kit runs without ffmpeg. Keep separate luma and
// interleaved chroma checksums for the three clips in #800 and #801.
const planesPath = "testdata/planes.txt"

var planeClips = []string{"../av1hdr/testdata/sframe.ivf", "testdata/cards/big-av1.mp4", sharedClips + "vp9-10.mp4"}

func TestPlaneSums(t *testing.T) {
	var out bytes.Buffer
	for _, path := range planeClips {
		var data bytes.Buffer
		c := hwtest.Load(t, path, &data, follow)
		w, h := int(c.Pics[0].W), int(c.Pics[0].H)
		format := video.NV12
		if c.Pics[0].Bits == 10 {
			format = video.P010
		}
		f, err := video.NewFrame(format, w, h)
		if err != nil {
			t.Fatal(err)
		}
		for i, sum := range c.Sums {
			for j := range 2 {
				plane := f.Planes[j]
				if n, err := data.Read(plane); err != nil || n != len(plane) {
					t.Fatalf("%s: short plane %d at %d", path, j, i)
				}
			}
			if hwtest.Sum(t, f) != sum {
				t.Fatalf("%s: unexpected frame layout at %d", path, i)
			}
			fmt.Fprintln(&out, c.Name, i, sum[:8], planeSum(f, 0, false), planeSum(f, 1, false))
		}
		if data.Len() != 0 {
			t.Fatalf("%s: unused samples", path)
		}
	}
	if *update {
		if err := os.WriteFile(planesPath, out.Bytes(), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if b, err := os.ReadFile(planesPath); err != nil || !bytes.Equal(b, out.Bytes()) {
		t.Errorf("%s differs from ffmpeg (%v)", planesPath, err)
	}
}

// P010 holds ten significant bits in the high end of each word. Keep
// the raw comparison authoritative, but distinguish differences confined
// to the six padding bits when diagnosing a driver.
func planeSum(f *video.Frame, i int, maskPadding bool) string {
	h := md5.New()
	width, rows := f.Format.PlaneSize(i, f.Width, f.Height)
	var scratch []byte
	if maskPadding && f.Format == video.P010 {
		scratch = make([]byte, width)
	}
	for y := range rows {
		row := f.Planes[i][y*f.Stride[i]:][:width]
		if scratch != nil {
			copy(scratch, row)
			for j := 0; j < width; j += 2 {
				scratch[j] &= 0xc0
			}
			row = scratch
		}
		h.Write(row)
	}
	return fmt.Sprintf("%x", h.Sum(nil)[:4])
}

// Only called on a mismatch, after frameSum loaded and checked the frame.
func reportPlanes(t *testing.T, c *clip, n int, f *video.Frame) {
	if f.Format != video.NV12 && f.Format != video.P010 {
		return
	}
	b, err := os.ReadFile(planesPath)
	if err != nil {
		t.Log(err)
		return
	}
	prefix := fmt.Sprintf("%s %d %s ", c.Name, n, c.Sums[n])
	for line := range strings.Lines(string(b)) {
		rest, ok := strings.CutPrefix(line, prefix)
		if !ok {
			continue
		}
		want := strings.Fields(rest)
		if len(want) != 2 {
			t.Errorf("invalid plane reference for %s", prefix)
			return
		}
		for i, name := range []string{"luma", "chroma"} {
			got := planeSum(f, i, false)
			t.Logf("%s: match=%t got %s want %s", name, got == want[i], got, want[i])
			if got != want[i] && f.Format == video.P010 {
				t.Logf("%s: ten significant bits match=%t", name, planeSum(f, i, true) == want[i])
			}
		}
		return
	}
}

func TestPlanePadding(t *testing.T) {
	for _, format := range []video.Format{video.NV12, video.P010} {
		f, err := video.NewFrame(format, 5, 3)
		if err != nil {
			t.Fatal(err)
		}
		for i := range 2 {
			width, rows := format.PlaneSize(i, f.Width, f.Height)
			want := planeSum(f, i, false)
			f.Stride[i] = width + 8
			f.Planes[i] = make([]byte, rows*f.Stride[i])
			f.Planes[i][width] = 255
			if planeSum(f, i, false) != want {
				t.Fatal("stride padding changed the checksum")
			}
			last := (rows - 1) * f.Stride[i]
			f.Planes[i][last] = 63
			if planeSum(f, i, false) == want || (planeSum(f, i, true) == want) != (format == video.P010) {
				t.Fatalf("%v plane %d: low bits", format, i)
			}
			if f.Planes[i][last] != 63 {
				t.Fatal("changed frame data")
			}
			f.Planes[i][last] = 64
			if planeSum(f, i, true) == want {
				t.Fatalf("%v plane %d: ignored significant bits", format, i)
			}
		}
	}
}
