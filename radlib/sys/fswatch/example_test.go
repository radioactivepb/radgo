package fswatch_test

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/fswatch"
)

func Example() {
	dir, _ := os.MkdirTemp("", "watch")
	defer os.RemoveAll(dir)

	w, err := fswatch.New(nil)
	if err != nil {
		panic(err)
	}
	defer w.Close()
	if err := w.AddRecursive(dir); err != nil {
		panic(err)
	}

	os.WriteFile(filepath.Join(dir, "note.md"), []byte("hi"), 0o644)
	select {
	case ev := <-w.Events:
		fmt.Println(filepath.Base(ev.Name), ev.Op&fswatch.Create != 0)
	case err := <-w.Errors:
		fmt.Println(err)
	case <-time.After(5 * time.Second):
		fmt.Println("timeout")
	}
	// Output: note.md true
}
