package kv

import (
	"errors"
	"fmt"
	"sync"
	"testing"
)

// flakyFile keeps every write, as the page cache does (a failed fsync does
// not take back the writes before it), fails the Sync calls it is told to,
// and drops every write once cut is set (a power cut).
type flakyFile struct {
	mu       sync.Mutex
	data     []byte
	syncN    int
	failSync map[int]bool
	cut      bool
}

var errEIO = errors.New("EIO")

func (f *flakyFile) WriteAt(p []byte, off int64) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.cut {
		return 0, errors.New("power cut")
	}
	f.data = apply(f.data, off, p)
	return len(p), nil
}

func (f *flakyFile) ReadAt(p []byte, off int64) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return (&memFile{cur: f.data}).ReadAt(p, off)
}

func (f *flakyFile) Sync() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.syncN++
	if f.failSync[f.syncN] {
		return errEIO
	}
	return nil
}

func (f *flakyFile) Truncate(int64) error { return nil }
func (f *flakyFile) Close() error         { return nil }

// TestSyncFailureAfterMeta: when the sync after the meta page write fails,
// the commit may be on disk, so its pages must not be reused. The DB refuses
// writes until reopened, and the reopened file is one whole version.
func TestSyncFailureAfterMeta(t *testing.T) {
	f := &flakyFile{failSync: map[int]bool{}}
	db, err := open(f, true, &Options{PageSize: 512})
	if err != nil {
		t.Fatal(err)
	}
	val := func(p string, i int) []byte { return []byte(fmt.Sprintf("%s-%04d-%0100d", p, i, i)) }
	key := func(i int) []byte { return []byte(fmt.Sprintf("k%04d", i)) }
	if err := db.Update(func(tx *Tx) error {
		b, err := tx.CreateBucket("b")
		if err != nil {
			return err
		}
		for i := 0; i < 200; i++ {
			if err := b.Put(key(i), val("one", i)); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Commit 2 rewrites every value; the sync after its meta write fails.
	f.failSync[f.syncN+2] = true
	err = db.Update(func(tx *Tx) error {
		b, err := tx.Bucket("b")
		if err != nil {
			return err
		}
		for i := 0; i < 200; i++ {
			if err := b.Put(key(i), val("two", i)); err != nil {
				return err
			}
		}
		return nil
	})
	if !errors.Is(err, errEIO) {
		t.Fatalf("commit 2: %v, want EIO", err)
	}

	// A further write must be refused: it would reuse commit 2's pages.
	// (Before the fix it ran, and a power cut before its meta write left
	// commit 2's meta over overwritten pages.)
	err = db.Update(func(tx *Tx) error {
		b, err := tx.Bucket("b")
		if err != nil {
			return err
		}
		for i := 0; i < 200; i += 3 {
			if err := b.Delete(key(i)); err != nil {
				return err
			}
		}
		for i := 0; i < 50; i++ {
			if err := b.Put([]byte(fmt.Sprintf("z%04d", i)), val("three", i)); err != nil {
				return err
			}
		}
		f.failSync[f.syncN+1] = true // power cut at the data sync
		return nil
	})
	if !errors.Is(err, errEIO) {
		t.Errorf("write after failed commit: %v, want the commit's error", err)
	}
	if !errors.Is(err, ErrNeedsReopen) {
		t.Errorf("failed commit error %v does not wrap ErrNeedsReopen", err)
	}
	if tx, err := db.Begin(true); err == nil {
		tx.Rollback()
		t.Error("Begin(true) after failed commit succeeded")
	} else if !errors.Is(err, ErrNeedsReopen) {
		t.Errorf("Begin(true) after failed commit: %v does not wrap ErrNeedsReopen", err)
	}
	// Reads still work and see the state before commit 2.
	if err := db.View(func(tx *Tx) error {
		b, err := tx.Bucket("b")
		if err != nil {
			return err
		}
		v, ok, err := b.Get(key(7))
		if err != nil || !ok || string(v) != string(val("one", 7)) {
			return fmt.Errorf("get: %q %v %v", v, ok, err)
		}
		return nil
	}); err != nil {
		t.Errorf("read after failed commit: %v", err)
	}
	f.cut = true
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	db2, err := open(newMemFile(append([]byte(nil), f.data...)), false, &Options{})
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if err := db2.Check(); err != nil {
		t.Errorf("Check after reopen: %v", err)
	}
	err = db2.View(func(tx *Tx) error {
		b, err := tx.Bucket("b")
		if err != nil {
			return err
		}
		gens := map[string]int{}
		for i := 0; i < 200; i++ {
			v, ok, err := b.Get(key(i))
			if err != nil {
				return fmt.Errorf("get %d: %w", i, err)
			}
			if !ok {
				gens["missing"]++
				continue
			}
			g := string(v)
			if i := indexByte(v, '-'); i >= 0 {
				g = g[:i]
			}
			gens[g]++
		}
		if len(gens) != 1 {
			return fmt.Errorf("mixture of commits: %v", gens)
		}
		return nil
	})
	if err != nil {
		t.Errorf("read after reopen: %v", err)
	}
}

func indexByte(b []byte, c byte) int {
	for i, x := range b {
		if x == c {
			return i
		}
	}
	return -1
}
