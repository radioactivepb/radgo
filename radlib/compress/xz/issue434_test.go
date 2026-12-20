package xz

import (
	"bytes"
	"io"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/v2/compress/bcj"
)

// Issue #434: Reader.Read looped while the block reader returned (0, nil),
// which lzma.Reader does for an empty buffer, so Read(nil) never came
// back. It now returns (0, nil), as the other compress readers do, and
// the stream reads on unchanged afterwards.
func TestIssue434ReadEmptyBuffer(t *testing.T) {
	data := bytes.Repeat([]byte("hello world "), 1000)
	for _, opt := range []*WriterOptions{nil, {BCJ: bcj.X86}, {Delta: 4}} {
		b, err := Encode(data, opt)
		if err != nil {
			t.Fatal(err)
		}
		r, err := NewReader(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		var out []byte
		read := func(p []byte) (n int, err error) {
			done := make(chan struct{})
			go func() { n, err = r.Read(p); close(done) }()
			select {
			case <-done:
				return n, err
			case <-time.After(10 * time.Second):
				t.Fatalf("%+v: Read with a %d-byte buffer never returns", opt, len(p))
				return 0, nil
			}
		}
		for i := 0; ; i++ {
			// An empty read before the first block, between reads and
			// at the end.
			if n, err := read(nil); n != 0 || err != nil {
				t.Fatalf("%+v: empty Read %d = %d, %v", opt, i, n, err)
			}
			if n, err := read([]byte{}); n != 0 || err != nil {
				t.Fatalf("%+v: empty Read %d = %d, %v", opt, i, n, err)
			}
			buf := make([]byte, 1000)
			n, err := read(buf)
			out = append(out, buf[:n]...)
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		if !bytes.Equal(out, data) {
			t.Fatalf("%+v: read %d bytes, want %d", opt, len(out), len(data))
		}
		// After the end an empty read reports the end too.
		if n, err := read(nil); n != 0 || err != io.EOF {
			t.Fatalf("%+v: empty Read at the end = %d, %v", opt, n, err)
		}
	}
}
