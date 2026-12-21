//go:build unix

package elevate

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

// TestServeStalledReader: a caller that keeps the channel open but stops
// reading cannot keep the helper alive: the write times out and Serve
// ends (SR0 I6).
func TestServeStalledReader(t *testing.T) {
	old := writeTimeout
	writeTimeout = 200 * time.Millisecond
	defer func() { writeTimeout = old }()
	inR, inW := io.Pipe()
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer outR.Close()
	defer outW.Close()
	s := &Server{MaxMessage: 1 << 20, Commands: map[string]Handler{
		"huge": func(ctx context.Context, r *Request) (any, error) { return strings.Repeat("x", 512<<10), nil },
	}}
	served := make(chan error, 1)
	go func() { served <- s.serve(context.Background(), inR, outW, Caller{}, func(int) {}) }()
	if _, err := readFrame(outR, 1<<20); err != nil { // hello; then stop reading
		t.Fatal(err)
	}
	if err := writeFrame(inW, &frame{Kind: kindCall, ID: 1, Cmd: "huge"}, 1<<20); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-served:
		if err == nil {
			t.Error("serve returned nil for a stalled reader")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("serve blocked on a caller that does not read")
	}
	inW.Close()
}
