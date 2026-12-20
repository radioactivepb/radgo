//go:build unix

package wayland

import (
	"os"
	"syscall"
	"testing"
)

// keymapFD returns a read-only fd for a temporary file holding text.
func keymapFD(t *testing.T, text string) int {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "keymap")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(text); err != nil {
		t.Fatal(err)
	}
	fd, err := syscall.Dup(int(f.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	return fd
}

func TestReadKeymap(t *testing.T) {
	const text = "xkb_keymap {};"
	// Exact size with the trailing NUL.
	got, err := ReadKeymap(keymapFD(t, text+"\x00"), uint32(len(text)+1))
	if err != nil || got != text {
		t.Fatalf("exact size: %q, %v", got, err)
	}
	// A size past the end of the file used to map pages past EOF, and
	// touching them killed the process with SIGBUS (#154). The file is
	// read up to its end instead.
	got, err = ReadKeymap(keymapFD(t, text), 1<<20)
	if err != nil || got != text {
		t.Fatalf("size past EOF: %q, %v", got, err)
	}
	// A size short of the file reads only size bytes.
	got, err = ReadKeymap(keymapFD(t, text), 4)
	if err != nil || got != text[:4] {
		t.Fatalf("short size: %q, %v", got, err)
	}
	// An empty file is an error, not a fault.
	if got, err = ReadKeymap(keymapFD(t, ""), 4096); err == nil {
		t.Fatalf("empty file: %q, no error", got)
	}
	if _, err = ReadKeymap(keymapFD(t, text), 0); err == nil {
		t.Fatal("size 0: no error")
	}
}
