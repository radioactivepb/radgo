//go:build unix

package ibus

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// An address file that is a FIFO with no writer would block a plain
// open for ever; readLimited refuses it at once (#47 comment 6532 N3).
func TestReadLimitedRefusesFIFO(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skip(err)
	}
	done := make(chan error, 1)
	go func() { _, err := readLimited(fifo); done <- err }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("readLimited read a FIFO")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("readLimited blocked on a FIFO")
	}
	file := filepath.Join(dir, "file")
	os.WriteFile(file, []byte("IBUS_ADDRESS=unix:path=/x\n"), 0o600)
	if b, err := readLimited(file); err != nil || parseAddressFile(b) != "unix:path=/x" {
		t.Fatalf("regular file: %q, %v", b, err)
	}
}
