//go:build linux

package window

import (
	"bytes"
	"io"
	"os"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

// issue264Pipe makes a pipe and returns its read end as a file and its
// write end as the fd a paste target would send.
func issue264Pipe(t *testing.T) (*os.File, int) {
	t.Helper()
	var p [2]int
	if err := syscall.Pipe(p[:]); err != nil {
		t.Fatal(err)
	}
	r := os.NewFile(uintptr(p[0]), "r")
	t.Cleanup(func() { r.Close() })
	return r, p[1]
}

// issue264Stall shortens serveStall for a test.
func issue264Stall(t *testing.T, d time.Duration) {
	old := serveStall
	serveStall = d
	t.Cleanup(func() { serveStall = old })
}

// issue264Idle waits until no transfer is running.
func issue264Idle(t *testing.T) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); len(serveSlots) > 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("%d transfers still running", len(serveSlots))
		}
	}
}

// Paste targets that ask for the clipboard and never read their pipe
// (hung, stopped, or hostile) used to pin a goroutine, an OS thread and
// an fd each, with no end and no bound (#264). Now at most maxServing
// are served at once, the others get an empty paste, and a stalled one
// is dropped after serveStall.
func TestIssue264ServeStalledReaders(t *testing.T) {
	issue264Stall(t, 300*time.Millisecond)
	data := strings.Repeat("x", 1<<20) // more than a pipe holds
	g0 := runtime.NumGoroutine()
	const n = 100
	var readers []*os.File
	start := time.Now()
	for i := 0; i < n; i++ {
		r, w := issue264Pipe(t)
		readers = append(readers, r)
		serve(w, data) // what wl_data_source.send does
	}
	asked := time.Since(start)
	if g := runtime.NumGoroutine() - g0; g > maxServing {
		t.Errorf("%d goroutines serve %d stalled readers, want at most %d", g, n, maxServing)
	}
	issue264Idle(t) // every stalled transfer ends by itself
	for end := time.Now().Add(10 * time.Second); runtime.NumGoroutine() > g0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("%d goroutines left after every transfer ended", runtime.NumGoroutine()-g0)
		}
	}
	// Every write end is closed: the readers that were served hold the
	// start of the data, the ones over the cap nothing, and all see the
	// end. (A write end left open would block ReadAll.)
	served := 0
	for i, r := range readers {
		got, err := io.ReadAll(r)
		if err != nil {
			t.Fatalf("reader %d: %v", i, err)
		}
		if len(got) >= len(data) || string(got) != data[:len(got)] {
			t.Fatalf("reader %d: %d bytes, want a start of the data", i, len(got))
		}
		if len(got) > 0 {
			served++
		}
	}
	// Exactly the cap, unless this machine was so slow that the first
	// transfers ended while the last were still being asked for.
	if served < maxServing || served > maxServing && asked < serveStall/2 {
		t.Errorf("%d readers were served, want the first %d", served, maxServing)
	}

	// The cap is free again: a reader that reads gets everything.
	r, w := issue264Pipe(t)
	serve(w, data)
	if got, err := io.ReadAll(r); err != nil || string(got) != data {
		t.Errorf("after the stalled readers: %d bytes, err %v; want all %d", len(got), err, len(data))
	}
	issue264Idle(t)
}

// A slow reader that keeps reading gets all the data, though the whole
// transfer takes several times serveStall: the deadline moves forward
// with the bytes.
func TestIssue264ServeSlowReader(t *testing.T) {
	issue264Stall(t, 250*time.Millisecond)
	var sb strings.Builder
	for i := 0; sb.Len() < 2<<20; i++ {
		sb.WriteString("line ")
		sb.WriteByte(byte('a' + i%26))
		sb.WriteByte('\n')
	}
	data := sb.String()
	r, w := issue264Pipe(t)
	start := time.Now()
	serve(w, data)
	var got []byte
	buf := make([]byte, 48<<10) // not a multiple of the chunk
	for {
		n, err := r.Read(buf)
		got = append(got, buf[:n]...)
		if err != nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if string(got) != data {
		t.Fatalf("slow reader got %d bytes of %d", len(got), len(data))
	}
	if d := time.Since(start); d < 2*serveStall {
		t.Errorf("the transfer took %v: too fast to show the deadline moving (stall %v)", d, serveStall)
	}
	issue264Idle(t)
}

// The fd is made non-blocking, so a waiting write parks its goroutine in
// the poller instead of holding an OS thread in a system call; empty
// data closes the fd at once.
func TestIssue264ServeNonblocking(t *testing.T) {
	issue264Stall(t, 100*time.Millisecond)
	r, w := issue264Pipe(t)
	dup, err := syscall.Dup(w) // shares w's file status flags
	if err != nil {
		t.Fatal(err)
	}
	serve(w, strings.Repeat("y", 1<<20))
	fl, _, errno := syscall.Syscall(syscall.SYS_FCNTL, uintptr(dup), syscall.F_GETFL, 0)
	syscall.Close(dup)
	if errno != 0 {
		t.Fatal(errno)
	}
	if fl&syscall.O_NONBLOCK == 0 {
		t.Error("serve left the pipe blocking: each stalled write holds an OS thread")
	}
	io.Copy(io.Discard, r)
	issue264Idle(t)

	r, w = issue264Pipe(t)
	serve(w, "")
	if got, err := io.ReadAll(r); err != nil || len(got) != 0 {
		t.Errorf("empty data: read %d bytes, err %v", len(got), err)
	}
	issue264Idle(t)
}

// A reader that keeps taking a little now and then, never stalling for
// serveStall, is still dropped once the transfer has run serveTotal, so
// maxServing such readers cannot hold every slot for good.
func TestIssue264ServeTotalCap(t *testing.T) {
	issue264Stall(t, 200*time.Millisecond)
	old := serveTotal
	serveTotal = 400 * time.Millisecond
	t.Cleanup(func() { serveTotal = old })
	data := strings.Repeat("z", 4<<20)
	r, w := issue264Pipe(t)
	start := time.Now()
	serve(w, data)
	var got int
	buf := make([]byte, 4<<10)
	for {
		n, err := r.Read(buf)
		got += n
		if err != nil {
			break
		}
		if time.Since(start) > 10*time.Second {
			t.Fatal("the transfer was not cut off")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if got >= len(data) {
		t.Fatalf("the slow reader got all %d bytes", got)
	}
	if d := time.Since(start); d < serveTotal {
		t.Errorf("cut off after %v, before serveTotal %v", d, serveTotal)
	}
	issue264Idle(t)
}

// The rich clipboard (SetClipboardData) serves its types through serve
// too, so a paste target that never reads is bounded and dropped as for
// text (#303).
func TestServeBytesStalledReaders(t *testing.T) {
	issue264Stall(t, 200*time.Millisecond)
	data := bytes.Repeat([]byte("x"), 1<<20) // an image: more than a pipe holds
	g0 := runtime.NumGoroutine()
	const n = 100
	for i := 0; i < n; i++ {
		_, w := issue264Pipe(t) // the read end stays open and unread
		serve(w, data)          // what wl_data_source.send does for SetClipboardData
	}
	if g := runtime.NumGoroutine() - g0; g > maxServing {
		t.Errorf("%d goroutines serve %d stalled readers; serve allows %d", g, n, maxServing)
	}
	issue264Idle(t)
	// A reader that reads gets all the bytes.
	r, w := issue264Pipe(t)
	serve(w, data)
	if got, err := io.ReadAll(r); err != nil || !bytes.Equal(got, data) {
		t.Errorf("bytes: %d of %d, err %v", len(got), len(data), err)
	}
	issue264Idle(t)
}
