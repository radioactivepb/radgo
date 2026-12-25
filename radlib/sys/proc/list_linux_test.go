package proc

import (
	"context"
	"os"
	"syscall"
	"testing"
)

// A list that could not read a process must not pass for a complete one.
func TestProcListReadFailure(t *testing.T) {
	var old syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &old); err != nil {
		t.Fatal(err)
	}
	sysInfo() // its files are read once; not the ones under test
	f, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	free := uint64(f.Fd())
	f.Close()
	// One spare descriptor: for /proc, none for a process in it.
	low := old
	low.Cur = free + 1
	if err := syscall.Setrlimit(syscall.RLIMIT_NOFILE, &low); err != nil {
		t.Fatal(err)
	}
	list, err := List(context.Background())
	if rerr := syscall.Setrlimit(syscall.RLIMIT_NOFILE, &old); rerr != nil {
		t.Fatal(rerr)
	}
	if err == nil {
		t.Errorf("List gave %d processes and no error", len(list))
	}
}
