package kv

import (
	"bytes"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestClosedDB checks that every operation on a closed DB, and on a read
// transaction (with its buckets and cursors) that was open when the DB was
// closed, returns ErrClosed: whether the pages it needs are cached or not.
func TestClosedDB(t *testing.T) {
	db, _ := tmpDB(t, &Options{NoSync: true, PageSize: 512})
	big := bytes.Repeat([]byte("v"), 4000) // overflow pages, never cached
	must(t, db.Update(func(tx *Tx) error {
		b, err := tx.CreateBucket("b")
		if err != nil {
			return err
		}
		if err := b.Put([]byte("small"), []byte("1")); err != nil {
			return err
		}
		return b.Put([]byte("big"), big)
	}))
	tx, err := db.Begin(false)
	must(t, err)
	b, err := tx.Bucket("b")
	must(t, err)
	// Warm the cache: these pages are in memory when the DB closes.
	if _, ok, err := b.Get([]byte("small")); !ok || err != nil {
		t.Fatalf("Get before Close: %v %v", ok, err)
	}
	c := b.Cursor()
	if _, _, ok, err := c.First(); !ok || err != nil {
		t.Fatalf("First before Close: %v %v", ok, err)
	}
	must(t, db.Close())

	check := func(what string, err error) {
		t.Helper()
		if !errors.Is(err, ErrClosed) {
			t.Errorf("%s after Close: %v, want ErrClosed", what, err)
		}
	}
	_, err = db.Begin(false)
	check("Begin(false)", err)
	_, err = db.Begin(true)
	check("Begin(true)", err)
	check("View", db.View(func(*Tx) error { return nil }))
	check("Update", db.Update(func(*Tx) error { return nil }))
	check("Check", db.Check())
	check("Close", db.Close())

	_, err = tx.Bucket("b")
	check("Tx.Bucket", err)
	_, err = tx.Buckets()
	check("Tx.Buckets", err)
	_, err = tx.CreateBucket("c")
	check("Tx.CreateBucket", err)
	_, err = tx.CreateBucketIfNotExists("c")
	check("Tx.CreateBucketIfNotExists", err)
	check("Tx.DeleteBucket", tx.DeleteBucket("b"))
	_, _, err = b.Get([]byte("small"))
	check("Bucket.Get (cached)", err)
	_, _, err = b.Get([]byte("big"))
	check("Bucket.Get (overflow)", err)
	check("Bucket.Put", b.Put([]byte("k"), []byte("v")))
	check("Bucket.Delete", b.Delete([]byte("small")))
	for _, err := range b.Scan(nil, nil) {
		check("Bucket.Scan", err)
		break
	}
	_, _, _, err = c.First()
	check("Cursor.First", err)
	_, _, _, err = c.Last()
	check("Cursor.Last", err)
	_, _, _, err = c.Seek([]byte("a"))
	check("Cursor.Seek", err)
	_, _, _, err = c.Next()
	check("Cursor.Next", err)
	_, _, _, err = c.Prev()
	check("Cursor.Prev", err)
	_, _, _, err = b.Cursor().First()
	check("new Cursor.First", err)
	check("Tx.Commit", tx.Commit())
	check("Tx.Rollback", tx.Rollback())
}

// TestCloseDuringReads closes the DB while read transactions run: each
// operation either succeeds or returns ErrClosed (never another error), and
// there is no data race (run with -race).
func TestCloseDuringReads(t *testing.T) {
	db, _ := tmpDB(t, &Options{NoSync: true, PageSize: 512, CachePages: 4})
	big := bytes.Repeat([]byte("v"), 2000)
	must(t, db.Update(func(tx *Tx) error {
		b, err := tx.CreateBucket("b")
		if err != nil {
			return err
		}
		for i := range 200 {
			if err := b.Put([]byte{byte(i), 'k'}, big[:i*10]); err != nil {
				return err
			}
		}
		return nil
	}))
	var wg sync.WaitGroup
	errs := make(chan error, 16)
	started := make(chan struct{}, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tx, err := db.Begin(false)
			if err != nil {
				errs <- err
				return
			}
			defer tx.Rollback()
			started <- struct{}{}
			for {
				b, err := tx.Bucket("b")
				if err != nil {
					errs <- err
					return
				}
				for _, err := range b.Scan(nil, nil) {
					if err != nil {
						errs <- err
						return
					}
				}
			}
		}()
	}
	for range 8 {
		<-started
	}
	time.Sleep(10 * time.Millisecond)
	must(t, db.Close())
	wg.Wait()
	close(errs)
	for err := range errs {
		if !errors.Is(err, ErrClosed) {
			t.Errorf("read during Close: %v, want ErrClosed", err)
		}
	}
}

// TestCloseWaitsForWriter checks that Close blocks until an open write
// transaction ends, and that the transaction's commit is kept.
func TestCloseWaitsForWriter(t *testing.T) {
	db, path := tmpDB(t, nil)
	tx, err := db.Begin(true)
	must(t, err)
	closed := make(chan error, 1)
	go func() { closed <- db.Close() }()
	time.Sleep(20 * time.Millisecond)
	select {
	case err := <-closed:
		t.Fatalf("Close returned %v while a write transaction was open", err)
	default:
	}
	b, err := tx.CreateBucket("b")
	must(t, err)
	must(t, b.Put([]byte("k"), []byte("v")))
	must(t, tx.Commit())
	must(t, <-closed)
	db, err = Open(path, nil)
	must(t, err)
	defer db.Close()
	must(t, db.View(func(tx *Tx) error {
		b, err := tx.Bucket("b")
		if err != nil {
			return err
		}
		if v, ok, err := b.Get([]byte("k")); string(v) != "v" || !ok || err != nil {
			t.Errorf("committed value: %q %v %v", v, ok, err)
		}
		return nil
	}))
}

func TestErrLockedMessage(t *testing.T) {
	if strings.Contains(ErrLocked.Error(), "another process") {
		t.Errorf("ErrLocked says %q, but a second Open in the same process gets it too", ErrLocked)
	}
}
