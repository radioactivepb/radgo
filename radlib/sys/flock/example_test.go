package flock_test

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/flock"
)

// Wait up to five seconds for another process to finish with the data
// folder.
func ExampleLockContext() {
	dir, _ := os.MkdirTemp("", "flock-example")
	defer os.RemoveAll(dir)

	f, err := os.OpenFile(filepath.Join(dir, "data.lock"), os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close() // also releases the lock

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := flock.LockContext(ctx, f, flock.Exclusive); err != nil {
		log.Fatal(err)
	}
	fmt.Println("writing")
	// Output: writing
}

// Readers share a lock; a writer must wait until they are done.
func ExampleTryLock() {
	dir, _ := os.MkdirTemp("", "flock-example")
	defer os.RemoveAll(dir)
	name := filepath.Join(dir, "cache.lock")

	reader, _ := os.OpenFile(name, os.O_RDWR|os.O_CREATE, 0o644)
	defer reader.Close()
	writer, _ := os.OpenFile(name, os.O_RDWR|os.O_CREATE, 0o644)
	defer writer.Close()

	if err := flock.TryLock(reader, flock.Shared); err != nil {
		log.Fatal(err)
	}
	err := flock.TryLock(writer, flock.Exclusive)
	fmt.Println(errors.Is(err, flock.ErrLocked))

	flock.Unlock(reader)
	fmt.Println(flock.TryLock(writer, flock.Exclusive))
	// Output:
	// true
	// <nil>
}
