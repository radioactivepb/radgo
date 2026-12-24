//go:build windows

package crash

import (
	"path/filepath"
	"testing"
	"time"
)

// Another copy of the program looks at the run's file just as it is
// closed: Close waits for it and leaves nothing.
func TestCloseWhileClaimed(t *testing.T) {
	dir := t.TempDir()
	r, err := newRecorder("", &Options{Dir: dir, LogLines: -1}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, r.id+crashExt)
	r.f.Close() // as remove does first; the handle is now the other copy's
	f, err := claim(path)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(100 * time.Millisecond)
		f.Close()
	}()
	if err := removeRun(dir, r.id); err != nil {
		t.Error(err)
	}
	if names := files(t, dir); len(names) != 0 {
		t.Errorf("left: %v", names)
	}
}
