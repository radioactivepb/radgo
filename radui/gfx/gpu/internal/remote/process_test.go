//go:build linux || windows || (darwin && arm64)

package remote

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Another file in the program's place is noticed even if its size and time
// are the same, also if nothing has compared the two before.
func TestSameProgram(t *testing.T) {
	name := filepath.Join(t.TempDir(), "app.exe")
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(name, []byte(text), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	stat := func() os.FileInfo {
		t.Helper()
		fi, err := os.Stat(name)
		if err != nil {
			t.Fatal(err)
		}
		return fi
	}
	write("first")
	was := identify(name)
	if was == nil || !sameProgram(was, stat()) {
		t.Fatal("the program isn't the same as itself")
	}

	was = identify(name)
	if err := os.Rename(name, name+".old"); err != nil {
		t.Fatal(err)
	}
	write("other")
	if err := os.Chtimes(name, time.Time{}, was.ModTime()); err != nil {
		t.Fatal(err)
	}
	now := stat()
	if now.Size() != was.Size() || !now.ModTime().Equal(was.ModTime()) {
		t.Fatal("the files differ in size or time: the test shows nothing")
	}
	if sameProgram(was, now) {
		t.Error("another program counts as the app's")
	}
	if identify(name+".none") != nil {
		t.Error("a file that isn't there has an identity")
	}
}
