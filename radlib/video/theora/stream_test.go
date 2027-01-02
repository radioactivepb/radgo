package theora

import (
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"git.radon.win/radon/radgo/radlib/media/ogg"
	"git.radon.win/radon/radgo/radlib/video/internal/codec"
)

func init() { codec.DebugPanics = true }

// stream is a stream of the tests: its headers as tracks have them, and the
// packets of its frames.
type stream struct {
	private []byte
	packets [][]byte
}

func (s stream) decoder(t testing.TB, threads int) *Decoder {
	t.Helper()
	d := &Decoder{Threads: threads}
	if err := d.SetHeaders(s.private); err != nil {
		t.Fatal(err)
	}
	return d
}

func clip(t testing.TB, name string) stream {
	t.Helper()
	return clipAt(t, filepath.Join("testdata", name))
}

func clipAt(t testing.TB, path string) stream {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	r, err := ogg.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	s := stream{private: r.Tracks()[0].CodecPrivate}
	for {
		p, err := r.ReadPacket()
		if err == io.EOF {
			return s
		}
		if err != nil {
			t.Fatal(err)
		}
		s.packets = append(s.packets, p.Data)
	}
}

// sum returns the checksum of the samples that are to be seen, as ffmpeg's
// framemd5.
func sum(f *Frame) string {
	h := md5.New()
	for i, p := range f.Planes {
		w, rows := f.Width, f.Height
		if i > 0 {
			w, rows = (w+f.SubsamplingX)>>f.SubsamplingX, (rows+f.SubsamplingY)>>f.SubsamplingY
		}
		for y := range rows {
			h.Write(p[y*f.Strides[i]:][:w])
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// decodeAll decodes packets with Push and returns the sum of each frame. It
// fails if the frames aren't those of the packets in their order.
func decodeAll(t testing.TB, d *Decoder, packets [][]byte) (sums []string, damaged int) {
	t.Helper()
	use := func(frames []*Frame, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range frames {
			if f.Tag != int64(len(sums)) {
				t.Fatalf("frame %d has tag %d", len(sums), f.Tag)
			}
			if f.Damaged {
				damaged++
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
	return sums, damaged
}

// streams returns the streams of the golden tests by name.
func streams(t testing.TB) (names []string, all map[string]stream) {
	all = map[string]stream{}
	files, err := filepath.Glob("testdata/*.ogv")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		name := filepath.Base(f)
		names, all[name] = append(names, name), clip(t, name)
	}
	for i := range 120 {
		if i == 77 {
			// A sample there is beyond 16 bits before it is rounded, and
			// libtheora's vector code rounds after cutting it off, unlike
			// the specification.
			continue
		}
		name := fmt.Sprintf("random%d", i)
		names, all[name] = append(names, name), randomStream(int64(i), false)
	}
	names, all["random-large"] = append(names, "random-large"), randomStream(0, true)
	return names, all
}
