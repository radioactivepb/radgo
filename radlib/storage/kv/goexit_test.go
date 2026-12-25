package kv

import (
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// TestUpdateGoexit: a function that ends its goroutine, as t.Fatal does, does
// not leave the write transaction open. Close and the next Update waited for
// it for ever.
func TestUpdateGoexit(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "x.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	ended := make(chan bool)
	go func() {
		defer close(ended)
		db.Update(func(tx *Tx) error {
			if _, err := tx.CreateBucket("b"); err != nil {
				t.Error(err)
			}
			runtime.Goexit()
			return nil
		})
	}()
	<-ended
	next := make(chan error, 1)
	go func() {
		next <- db.Update(func(tx *Tx) error {
			_, err := tx.CreateBucket("b") // it was rolled back
			return err
		})
	}()
	select {
	case err := <-next:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Update waits for a transaction that nobody can end")
	}
	if err := db.Close(); err != nil {
		t.Error(err)
	}
}
