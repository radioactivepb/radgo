package fswatch

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// SYS-2: AddRecursive of a symbolic link to a folder returns nil and watches nothing.
func TestIssue372AddRecursiveSymlinkRoot(t *testing.T) {
	base := t.TempDir()
	realDir := filepath.Join(base, "real")
	os.MkdirAll(filepath.Join(realDir, "sub"), 0o755)
	link := filepath.Join(base, "link")
	if err := os.Symlink(realDir, link); err != nil {
		t.Skip(err)
	}
	for name, o := range map[string]*Options{"native": nil, "poll": {PollInterval: 15 * time.Millisecond}} {
		t.Run(name, func(t *testing.T) {
			w, err := New(o)
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			// Add follows the link (the doc says a symlink and its target are both watchable).
			if err := w.AddRecursive(link); err != nil {
				t.Fatalf("AddRecursive: %v", err)
			}
			os.WriteFile(filepath.Join(link, "top.txt"), []byte("x"), 0o644)
			os.WriteFile(filepath.Join(link, "sub", "deep.txt"), []byte("x"), 0o644)
			select {
			case ev := <-w.Events:
				t.Logf("got %v", ev)
			case <-time.After(1500 * time.Millisecond):
				t.Errorf("AddRecursive(%q) returned nil but no event arrived for files created under it", link)
			}
		})
	}
}

// #372 review: Remove of a symbolic-link root stops the watches below it.
func TestIssue372RemoveSymlinkRoot(t *testing.T) {
	base := t.TempDir()
	realDir := filepath.Join(base, "real")
	os.MkdirAll(filepath.Join(realDir, "sub"), 0o755)
	link := filepath.Join(base, "link")
	if err := os.Symlink(realDir, link); err != nil {
		t.Skip(err)
	}
	for name, o := range map[string]*Options{"native": nil, "poll": {PollInterval: 15 * time.Millisecond}} {
		t.Run(name, func(t *testing.T) {
			w, err := New(o)
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			if err := w.AddRecursive(link); err != nil {
				t.Fatalf("AddRecursive: %v", err)
			}
			if err := w.Remove(link); err != nil {
				t.Fatalf("Remove: %v", err)
			}
			time.Sleep(50 * time.Millisecond)
			for len(w.Events) > 0 {
				<-w.Events
			}
			os.WriteFile(filepath.Join(realDir, "sub", "after.txt"), []byte("x"), 0o644)
			select {
			case ev := <-w.Events:
				t.Errorf("event after Remove(%q): %v", link, ev)
			case <-time.After(300 * time.Millisecond):
			}
		})
	}
}
