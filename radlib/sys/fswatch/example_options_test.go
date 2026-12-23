package fswatch_test

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/fswatch"
)

// next prints the first event, with the name relative to dir.
func next(w *fswatch.Watcher, dir string) {
	select {
	case ev := <-w.Events:
		rel, _ := filepath.Rel(dir, ev.Name)
		fmt.Println(ev.Op, filepath.ToSlash(rel))
	case err := <-w.Errors:
		fmt.Println(err)
	case <-time.After(5 * time.Second):
		fmt.Println("timeout")
	}
}

// An editor's save writes a temporary file and renames it over the
// target. With Debounce that is one Write for the target.
func ExampleOptions_debounce() {
	dir, _ := os.MkdirTemp("", "watch")
	defer os.RemoveAll(dir)
	note := filepath.Join(dir, "note.md")
	os.WriteFile(note, []byte("v1"), 0o644)

	w, err := fswatch.New(&fswatch.Options{Debounce: 200 * time.Millisecond})
	if err != nil {
		panic(err)
	}
	defer w.Close()
	if err := w.Add(dir); err != nil {
		panic(err)
	}

	// The new version has another size: the polling backend (Windows)
	// misses a change that keeps both size and modification time, and
	// both writes can fall within one tick of the file system clock.
	tmp := filepath.Join(dir, ".note.md.swp")
	os.WriteFile(tmp, []byte("version 2"), 0o644)
	os.Rename(tmp, note)
	next(w, dir)
	// Output: WRITE note.md
}

// Ignore drops the events of version control data, dependencies and
// backup files, and AddRecursive does not watch the ignored directories.
func ExampleWatcher_Ignore() {
	dir, _ := os.MkdirTemp("", "watch")
	defer os.RemoveAll(dir)
	os.MkdirAll(filepath.Join(dir, ".git"), 0o755)

	w, err := fswatch.New(nil)
	if err != nil {
		panic(err)
	}
	defer w.Close()
	if err := w.Ignore(".git", "node_modules", "*~"); err != nil {
		panic(err)
	}
	if err := w.AddRecursive(dir); err != nil {
		panic(err)
	}

	os.WriteFile(filepath.Join(dir, ".git", "index"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(dir, "main.go~"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(dir, "main.go"), []byte("x"), 0o644)
	next(w, dir)
	// Output: CREATE main.go
}

// An application that saves a file it watches marks its own write, so it
// does not reload what it just wrote.
func ExampleWatcher_Suppress() {
	dir, _ := os.MkdirTemp("", "watch")
	defer os.RemoveAll(dir)
	settings := filepath.Join(dir, "settings.json")

	w, err := fswatch.New(nil)
	if err != nil {
		panic(err)
	}
	defer w.Close()
	if err := w.Add(dir); err != nil {
		panic(err)
	}

	w.Suppress(settings, 2*time.Second) // our own save
	os.WriteFile(settings, []byte("{}"), 0o644)
	os.WriteFile(filepath.Join(dir, "other.txt"), []byte("x"), 0o644) // someone else's
	next(w, dir)
	// Output: CREATE other.txt
}
