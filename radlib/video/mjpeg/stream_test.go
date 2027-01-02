package mjpeg

import (
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"os"
	"strings"
	"testing"
)

// clip returns the images of a file that has nothing else.
func clip(t testing.TB, name string) [][]byte {
	t.Helper()
	return clipAt(t, "testdata/"+name+".mjpeg")
}

func clipAt(t testing.TB, path string) (packets [][]byte) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for len(data) > 0 {
		n := len(data)
		if i := bytes.Index(data, []byte{0xff, 0xd9, 0xff, 0xd8}); i >= 0 {
			n = i + 2
		}
		packets = append(packets, data[:n:n])
		data = data[n:]
	}
	return packets
}

// sizeOf returns the size of a plane.
func sizeOf(f *Frame, plane int) (w, h int) {
	if plane == 0 {
		return f.Width, f.Height
	}
	if f.Gray {
		return 0, 0
	}
	return (f.Width + f.SubsamplingX) >> f.SubsamplingX, (f.Height + f.SubsamplingY) >> f.SubsamplingY
}

// samples returns the planes of a frame without what is between their rows.
func samples(f *Frame) (planes [3][]byte) {
	for i, p := range f.Planes {
		w, h := sizeOf(f, i)
		for y := range h {
			planes[i] = append(planes[i], p[y*f.Strides[i]:][:w]...)
		}
	}
	return planes
}

func sum(f *Frame) string {
	h := md5.New()
	for _, p := range samples(f) {
		h.Write(p)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// decodeAll decodes packets with Push and releases the frames.
func decodeAll(t testing.TB, d *Decoder, packets [][]byte) (sums []string) {
	t.Helper()
	use := func(frames []*Frame, err error) {
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range frames {
			if f.Tag != int64(len(sums)) {
				t.Fatalf("frame of packet %d, want that of %d", f.Tag, len(sums))
			}
			sums = append(sums, sum(f))
			f.Release()
		}
	}
	for i, p := range packets {
		use(d.Push(p, int64(i)))
	}
	use(d.Drain())
	if len(sums) != len(packets) {
		t.Fatalf("%d frames of %d packets", len(sums), len(packets))
	}
	return sums
}

func one(t testing.TB, d *Decoder, packet []byte) *Frame {
	t.Helper()
	frames, err := d.Decode(packet)
	if err != nil {
		t.Fatal(err)
	}
	if len(frames) != 1 {
		t.Fatalf("%d frames", len(frames))
	}
	return frames[0]
}

// goldenSums are the sums of ffmpeg's frames, by the name of the clip.
func goldenSums(t testing.TB) map[string][]string {
	t.Helper()
	data, err := os.ReadFile("testdata/sums.txt")
	if err != nil {
		t.Fatal(err)
	}
	sums := map[string][]string{}
	for line := range strings.Lines(string(data)) {
		name, s, _ := strings.Cut(strings.TrimSpace(line), " ")
		sums[name] = append(sums[name], s)
	}
	return sums
}
