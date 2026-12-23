//go:build unix && !darwin

package sound

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// refusingServers starts n servers that do not let the program in, some
// with an error and some by hanging up, and puts them before the others in
// PULSE_SERVER.
func refusingServers(t *testing.T, n int, others string) {
	t.Helper()
	var addrs []string
	for i := range n {
		if i%2 == 0 {
			bad := startFakePulse(t)
			bad.mu.Lock()
			bad.authError = true
			bad.mu.Unlock()
			addrs = append(addrs, os.Getenv("PULSE_SERVER"))
			continue
		}
		path := filepath.Join(t.TempDir(), "s")
		l, err := net.Listen("unix", path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { l.Close() })
		go func() {
			for {
				c, err := l.Accept()
				if err != nil {
					return
				}
				c.Read(make([]byte, 1))
				c.Close()
			}
		}()
		addrs = append(addrs, "unix:"+path)
	}
	t.Setenv("PULSE_SERVER", strings.Join(append(addrs, others), " "))
}

// A stream on the first server that lets the program in does not hear of
// the servers before it.
func TestPulseFallbackStream(t *testing.T) {
	for n := 1; n <= 2; n++ {
		startFakePulse(t)
		refusingServers(t, n, os.Getenv("PULSE_SERVER"))
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		s, err := Open(ctx, stereo, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		if _, err := s.Write(make([]float32, 2*480)); err != nil {
			t.Errorf("after %d servers that refused: %v", n, err)
		}
	}
}

func TestPulseFallbackWatch(t *testing.T) {
	old := rewatchWait
	rewatchWait = 20 * time.Millisecond
	defer func() { rewatchWait = old }()
	for n := 1; n <= 3; n++ {
		startFakePulse(t)
		refusingServers(t, n, os.Getenv("PULSE_SERVER"))
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		defer cancel()
		var sizes []int
		done := make(chan error, 1)
		go func() { done <- WatchDevices(ctx, func(d []Device) { sizes = append(sizes, len(d)) }) }()
		select {
		case err := <-done:
			if !errors.Is(err, context.DeadlineExceeded) || len(sizes) != 1 {
				t.Errorf("after %d servers that refused: lists of %v devices, %v", n, sizes, err)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("after %d servers that refused, WatchDevices does not end with ctx", n)
		}
	}
}

// With no server that lets the program in, WatchDevices says so.
func TestPulseAllRefuseWatch(t *testing.T) {
	refusingServers(t, 3, "")
	done := make(chan error, 1)
	go func() { done <- WatchDevices(context.Background(), func([]Device) {}) }()
	select {
	case err := <-done:
		if !errors.Is(err, ErrNoDevice) {
			t.Errorf("WatchDevices: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("WatchDevices does not return")
	}
}
