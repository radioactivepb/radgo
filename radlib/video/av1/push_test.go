package av1

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// temporalUnits cuts a stream at its temporal delimiters.
func temporalUnits(data []byte) [][]byte {
	var units [][]byte
	start := 0
	for at := 0; at < len(data); {
		typ, hdr := data[at]>>3&15, 1+int(data[at]>>2&1)
		size, n, err := leb128(data[at+hdr:])
		if err != nil {
			break
		}
		if typ == obuTemporalDelimiter && at > start {
			units = append(units, data[start:at])
			start = at
		}
		at += hdr + n + int(size)
	}
	return append(units, data[start:])
}

// TestPush: Push gives the frames that Decode gives, in their order, however
// many goroutines work.
func TestPush(t *testing.T) {
	files, _ := filepath.Glob("testdata/*.obu")
	if dir := os.Getenv("RADLIB_AV1_DIR"); dir != "" {
		more, _ := filepath.Glob(filepath.Join(dir, "*.obu"))
		files = append(files, more...)
	}
	for _, name := range files {
		t.Run(filepath.Base(name), func(t *testing.T) {
			t.Parallel()
			data, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			units := temporalUnits(data)
			var want []*Frame
			tags := []int64{}
			one := Decoder{Threads: 1}
			for i, u := range units {
				fs, err := one.Decode(u)
				if err != nil {
					t.Fatal(err)
				}
				want = append(want, fs...)
				for range fs {
					tags = append(tags, int64(i))
				}
			}
			for _, threads := range []int{1, 5} {
				d := Decoder{Threads: threads}
				got := 0
				check := func(fs []*Frame, err error) {
					if err != nil {
						t.Fatal(err)
					}
					for _, f := range fs {
						w := want[got]
						var p []byte
						for _, b := range f.Planes {
							p = append(p, b...)
						}
						if f.Tag != tags[got] || f.Width != w.Width || f.Height != w.Height || !bytes.Equal(p, appendPlanes(nil, w)) {
							t.Fatalf("%d threads: frame %d (tag %d) is another than that of Decode", threads, got, f.Tag)
						}
						f.Release()
						got++
					}
				}
				for i, u := range units {
					check(d.Push(u, int64(i)))
				}
				check(d.Drain())
				if got != len(want) {
					t.Fatalf("%d threads: %d frames, want %d", threads, got, len(want))
				}
			}
		})
	}
}

// TestPushFailing: the frames that a damaged packet shows don't stay in memory
// when every call fails.
func TestPushFailing(t *testing.T) {
	data, err := os.ReadFile("testdata/still-aom.obu")
	if err != nil {
		t.Fatal(err)
	}
	var d Decoder
	shown := 0
	for range 50 {
		frames, err := d.Push(append(bytes.Clone(data), 0x80), 0) // with a forbidden bit at the end
		if err == nil {
			t.Fatal("no error")
		}
		shown += len(frames)
		if len(d.outputs) > maxWork {
			t.Fatalf("%d frames are kept", len(d.outputs))
		}
	}
	frames, err := d.Drain()
	if shown += len(frames); err != nil || shown != 50 {
		t.Fatalf("%d frames, want 50: %v", shown, err)
	}
}
