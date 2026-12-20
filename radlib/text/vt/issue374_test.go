//go:build unix

package vt

import (
	"os"
	"path/filepath"
	"testing"
)

// SYS-4: kitty graphics t=s (shared memory) resolves symlinks before it
// reads, and then deletes the RESOLVED path once the bytes decode as an
// image. Raw RGB (f=24) accepts any bytes, so a symlink in /dev/shm (a
// world-writable directory) makes terminal output delete any file the user
// owns. kitty itself shm_unlinks the name, never the target.
func TestIssue374ShmSymlinkDeletesTarget(t *testing.T) {
	shm := t.TempDir()
	old := shmDir
	shmDir = shm
	defer func() { shmDir = old }()

	victim := filepath.Join(t.TempDir(), "important.txt")
	if err := os.WriteFile(victim, []byte("my notes"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, filepath.Join(shm, "img")); err != nil {
		t.Skip(err)
	}
	s, rep := newGfxScreen(20, 10)
	s.SetFileMedia(true)
	s.Write([]byte("\x1b_Ga=T,f=24,s=1,v=1,i=7,t=s;" + b64("img") + "\x1b\\"))
	t.Logf("reply %q", *rep)
	if _, err := os.Stat(victim); err != nil {
		t.Fatalf("the symlink's target outside the shm directory was deleted: %v", err)
	}
}
