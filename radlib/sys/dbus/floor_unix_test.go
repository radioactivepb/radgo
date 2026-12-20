//go:build unix

package dbus

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"syscall"
	"testing"
	"time"
)

// socketPair returns two connected Unix stream sockets that pass
// descriptors.
func socketPair(t *testing.T) (a, b *net.UnixConn) {
	t.Helper()
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Skip("socketpair:", err)
	}
	conn := func(fd int) *net.UnixConn {
		f := os.NewFile(uintptr(fd), "socketpair")
		defer f.Close()
		c, err := net.FileConn(f)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		return c.(*net.UnixConn)
	}
	return conn(fds[0]), conn(fds[1])
}

// TestMaxMessageFloor is the #109 review's should-fix (comment 2495):
// with a MaxMessage below the 4 KiB read buffer, a message whose header
// fields were over it, and which carried no descriptors, was skipped by
// closing every queued descriptor; the next, legitimate message's had
// arrived in the same read and was closed with them. MaxMessage now
// counts as at least 4096, which no message that fits in one read can
// be over.
func TestMaxMessageFloor(t *testing.T) {
	// An unknown header field (code 0x50) holding a string of n bytes:
	// fields of n+9 bytes that Read ignores.
	padField := func(n int) []byte {
		b := []byte{0x50, 1, 's', 0}
		b = binary.LittleEndian.AppendUint32(b, uint32(n))
		b = append(b, make([]byte, n)...)
		for i := 8; i < len(b); i++ {
			b[i] = 'x'
		}
		return append(b, 0)
	}
	// UNIX_FDS (9, u) = 1.
	withFD := []byte{9, 1, 'u', 0, 1, 0, 0, 0}
	for _, tc := range []struct {
		name   string
		max    int
		fields int  // pad bytes in the first message's fields
		skip   bool // the first message is over the (floored) limit
	}{
		{"max 16", 16, 100, false},
		{"max 100", 100, 200, false},
		{"max 4095", 4095, 4087, false}, // fields 4096 bytes, at the floor
		{"max 16, over the floor", 16, 4088, true},
		{"max 4096, over", 4096, 8000, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ra, wa := socketPair(t)
			q := &fdQueue{}
			c := &Conn{conn: ra, r: bufio.NewReader(newFDReader(ra, q)), fds: q, MaxMessage: tc.max}
			defer c.Close()
			pr, pw, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer pr.Close()
			// The first message carries no descriptors, the second one.
			first := message(binary.LittleEndian, Signal, 1, padField(tc.fields), nil)
			second := message(binary.LittleEndian, Signal, 2, withFD, nil)
			if _, err := wa.Write(first); err != nil {
				t.Fatal(err)
			}
			if err := writeWithFDs(wa, second, []int{int(pw.Fd())}); err != nil {
				t.Fatal(err)
			}
			pw.Close()
			ra.SetDeadline(time.Now().Add(10 * time.Second))

			m, err := c.Read()
			var e *TooLargeError
			if tc.skip {
				if !errors.As(err, &e) {
					t.Fatalf("first: %v, %v; want a TooLargeError", m, err)
				}
			} else if err != nil && !errors.As(err, &e) || err == nil && m.Serial != 1 {
				t.Fatalf("first: %v, %v", m, err)
			} else if err != nil {
				// Go on: the second message must keep its descriptor.
				t.Errorf("first: %v; want it read, as MaxMessage counts as 4096", err)
			}
			m, err = c.Read()
			if err != nil || m.Serial != 2 {
				t.Fatalf("second: %v, %v", m, err)
			}
			if len(m.Files) != 1 {
				t.Fatalf("second message has %d files, want 1", len(m.Files))
			}
			// The descriptor is the pipe's write end, still open.
			f := m.Files[0]
			if _, err := f.Write([]byte("ok")); err != nil {
				t.Fatalf("write to the passed descriptor: %v", err)
			}
			f.Close()
			if b, _ := io.ReadAll(pr); string(b) != "ok" {
				t.Fatalf("read %q through the passed descriptor", b)
			}
		})
	}
}
