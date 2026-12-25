package proc

import (
	"context"
	"errors"
	"os"
	"runtime"
	"slices"
	"testing"
)

// TestListMemory: a list doesn't leave a large buffer behind for each
// process. On macOS it did, 1 MiB each, and a Group makes a list when it is
// ended and when its program ends.
func TestListMemory(t *testing.T) {
	list := func() []Process {
		l, err := List(context.Background())
		if errors.Is(err, ErrUnsupported) {
			t.Skip(err)
		} else if err != nil {
			t.Fatal(err)
		}
		return l
	}
	list() // what is made only once
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	l := list()
	runtime.ReadMemStats(&after)
	const once, each = 8 << 20, 128 << 10 // Windows wants 64 KiB for a path
	if got := after.TotalAlloc - before.TotalAlloc; got > once+each*uint64(len(l)) {
		t.Errorf("a list of %d processes used %d KiB", len(l), got>>10)
	}
	// The processes don't get each other's arguments.
	i := slices.IndexFunc(l, func(p Process) bool { return p.PID == os.Getpid() })
	if i < 0 {
		t.Fatal("this process isn't in the list")
	}
	if !l[i].ArgsTruncated && !slices.Equal(l[i].Args, os.Args) {
		t.Errorf("arguments %q, want %q", l[i].Args, os.Args)
	}
}
