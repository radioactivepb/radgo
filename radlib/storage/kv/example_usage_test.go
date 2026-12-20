package kv_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"git.radon.win/radon/radgo/radlib/storage/kv"
)

func ExampleOpen() {
	dir, _ := os.MkdirTemp("", "kv")
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "app.db")

	db, err := kv.Open(path, nil)
	if err != nil {
		panic(err)
	}
	defer db.Close()

	// A second Open of the same file fails at once while the first is open.
	_, err = kv.Open(path, nil)
	fmt.Println(errors.Is(err, kv.ErrLocked))
	// Output:
	// true
}
