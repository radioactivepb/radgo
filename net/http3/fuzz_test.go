package http3

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"testing"

	"git.radon.win/radon/radlib-go/v2/net/qpack"
	"git.radon.win/radon/radlib-go/v2/net/quic"
)

// refFrame splits one frame off b with quic.ReadVarint, independently of
// readFrame's bufio path. ok is false when b holds no complete frame.
func refFrame(b []byte) (typ uint64, payload, rest []byte, ok bool) {
	typ, n, err := quic.ReadVarint(b)
	if err != nil {
		return 0, nil, nil, false
	}
	l, m, err := quic.ReadVarint(b[n:])
	if err != nil || l > uint64(len(b[n+m:])) {
		return 0, nil, nil, false
	}
	p := b[n+m:]
	return typ, p[:l], p[l:], true
}

// declaredOver reports whether the frame at the start of b declares a
// payload longer than max (readFrame refuses it before reading it).
func declaredOver(b []byte, max uint64) bool {
	_, n, err := quic.ReadVarint(b)
	if err != nil {
		return false
	}
	l, _, err := quic.ReadVarint(b[n:])
	return err == nil && l > max
}

func fuzzSeeds(f *testing.F) {
	settings := appendFrame(nil, frameSettings, []byte{0x01, 0x00, 0x07, 0x00, 0x06, 0x80, 0x10, 0x00, 0x00})
	head := appendFrame(nil, frameHeaders, qpack.AppendFieldSection(nil, []HeaderField{{Name: ":status", Value: "200"}}))
	trailer := appendFrame(nil, frameHeaders, qpack.AppendFieldSection(nil, []HeaderField{{Name: "x-sum", Value: "9"}}))
	data := appendFrame(nil, frameData, []byte("hello"))
	grease := appendFrame(nil, 0x21, []byte("grease"))
	f.Add(settings)
	f.Add(append(append([]byte(nil), settings...), appendFrame(nil, frameGoAway, []byte{0x04})...))
	f.Add(append(append(append([]byte(nil), head...), data...), trailer...))
	f.Add(append(append(append([]byte(nil), data...), grease...), data...))
	f.Add(appendFrame(nil, frameData, nil))
	f.Add([]byte{0x00, 0x7f})
	f.Add([]byte{0x00, 0xc0, 0, 0, 0, 0, 0, 0, 5, 'a'})
	f.Add([]byte{0x40})
}

// FuzzReadFrame reads frames off a stream as the control and request
// stream loops do and checks each against an independent parse of the
// same bytes: same type and payload, the size limit enforced, and a clean
// io.EOF only on a frame boundary.
func FuzzReadFrame(f *testing.F) {
	fuzzSeeds(f)
	f.Fuzz(func(t *testing.T, b []byte) {
		for _, max := range []uint64{1 << 16, maxFieldSection} {
			br := bufio.NewReaderSize(bytes.NewReader(b), 16)
			rest := b
			for {
				typ, p, err := readFrame(br, max)
				rt, rp, rr, ok := refFrame(rest)
				if err != nil {
					switch {
					case err == io.EOF:
						if len(rest) != 0 {
							t.Fatalf("io.EOF with %d bytes left", len(rest))
						}
					case ok && uint64(len(rp)) <= max:
						t.Fatalf("frame %x %x rejected: %v", rt, rp, err)
					case !ok && !errors.Is(err, io.ErrUnexpectedEOF) && !declaredOver(rest, max):
						t.Fatalf("truncated frame: %v, want io.ErrUnexpectedEOF", err)
					}
					break
				}
				if !ok || typ != rt || !bytes.Equal(p, rp) {
					t.Fatalf("readFrame = %x %x, reference %x %x %v", typ, p, rt, rp, ok)
				}
				if uint64(len(p)) > max {
					t.Fatalf("%d-byte frame past the %d limit", len(p), max)
				}
				rest = rr
			}
		}
	})
}

// FuzzBody reads a response body (the frames after the response HEADERS).
// Read must return exactly the DATA payloads in order, take trailers from
// a HEADERS frame, skip unknown frame types and never hand out more than
// it was asked for.
func FuzzBody(f *testing.F) {
	fuzzSeeds(f)
	f.Fuzz(func(t *testing.T, b []byte) {
		stopped := false
		body := &Body{br: bufio.NewReaderSize(bytes.NewReader(b), 16), stop: func() bool { stopped = true; return true }}
		var got []byte
		buf := make([]byte, 7)
		var err error
		for i := 0; ; i++ {
			if i > len(b)+2 {
				t.Fatalf("Read made no progress after %d calls", i)
			}
			var n int
			n, err = body.Read(buf)
			if n < 0 || n > len(buf) {
				t.Fatalf("Read returned %d", n)
			}
			got = append(got, buf[:n]...)
			if err != nil {
				break
			}
		}
		if n, err2 := body.Read(buf); n != 0 || err2 != err {
			t.Fatalf("Read after %v: %d, %v", err, n, err2)
		}
		// The reference: walk the frames directly.
		var want []byte
		rest := b
		for len(rest) > 0 {
			typ, p, rr, ok := refFrame(rest)
			if !ok {
				if err == io.EOF {
					t.Fatalf("io.EOF on a truncated frame")
				}
				// A truncated DATA frame may deliver what arrived.
				if typ, n, e := quic.ReadVarint(rest); e == nil && typ == frameData {
					if _, m, e := quic.ReadVarint(rest[n:]); e == nil {
						want = append(want, rest[n+m:]...)
					}
				}
				break
			}
			switch typ {
			case frameData:
				want = append(want, p...)
			case frameHeaders:
				if _, derr := qpack.DecodeFieldSection(p, maxFieldSection); derr != nil {
					if err == io.EOF {
						t.Fatalf("io.EOF past a bad trailer section")
					}
					return
				}
			case 0x03, 0x04, 0x07, 0x0d, 0x02, 0x06, 0x08, 0x09, 0x05:
				if err == io.EOF {
					t.Fatalf("io.EOF past frame type %#x", typ)
				}
				if !bytes.Equal(got, want) {
					t.Fatalf("body %q, want %q", got, want)
				}
				return
			}
			rest = rr
		}
		if !bytes.HasPrefix(want, got) {
			t.Fatalf("body %q is not a prefix of %q", got, want)
		}
		if err == io.EOF {
			if !bytes.Equal(got, want) {
				t.Fatalf("body %q, want %q", got, want)
			}
			if !stopped {
				t.Fatal("io.EOF without stopping the cancel hook")
			}
		}
	})
}
