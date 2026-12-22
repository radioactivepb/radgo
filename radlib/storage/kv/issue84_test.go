package kv

import (
	"fmt"
	"math/rand"
	"testing"
)

// dieAtSync is a memFile whose process dies at the sync numbered at. With
// clean set, the sync fails instead and the writes before it count as
// done though they never reached the disk, as on Linux.
type dieAtSync struct {
	*memFile
	at    int
	clean bool
}

func (f *dieAtSync) Sync() error {
	if f.memFile.syncs+1 == f.at {
		if f.clean {
			f.pend = nil
		}
		return errCrash
	}
	return f.memFile.Sync()
}

// TestOpenSyncsAdoptedMeta: a process dies between writing its meta page
// and the sync after it, so the page is only in the system's cache. The
// next Open adopts it, and the power fails during that DB's first commit.
// The disk must hold one whole version, not the old meta page over pages
// the commit had already reused (#84).
func TestOpenSyncsAdoptedMeta(t *testing.T) {
	t.Run("died", func(t *testing.T) { testAdoptedMeta(t, false) })
	t.Run("failed sync", func(t *testing.T) { testAdoptedMeta(t, true) })
}

func testAdoptedMeta(t *testing.T, clean bool) {
	const keys = 60
	fill := func(db *DB, gen int) error {
		return db.Update(func(tx *Tx) error {
			b, err := tx.CreateBucketIfNotExists("b")
			if err != nil {
				return err
			}
			for i := 0; i < keys; i++ {
				if err := b.Put([]byte(fmt.Sprintf("k%04d", i)), []byte(fmt.Sprintf("%d-%0100d", gen, i))); err != nil {
					return err
				}
			}
			return nil
		})
	}
	r := rand.New(rand.NewSource(84 + crashSeed()))
	for cut := 0; cut < 60; cut++ {
		f := newMemFile(nil)
		dying := &dieAtSync{memFile: f, clean: clean}
		db, err := open(dying, true, &Options{PageSize: 512})
		if err != nil {
			t.Fatal(err)
		}
		for gen := 1; gen <= 4; gen++ {
			if err := fill(db, gen); err != nil {
				t.Fatal(err)
			}
		}

		// A commit syncs its pages, then its meta page. Die at the second.
		dying.at = f.syncs + 2
		if err := fill(db, 5); err == nil {
			t.Fatal("the commit did not stop")
		}
		if !clean && len(f.pend) != 1 {
			t.Fatalf("%d writes not synced, want only the meta page", len(f.pend))
		}

		// The process is gone, its cached write is not.
		db, err = open(f, false, &Options{})
		if err != nil {
			t.Fatal(err)
		}
		f.budget = cut
		done := fill(db, 6) == nil
		for try := 0; try < 20; try++ {
			img, err := open(newMemFile(f.crashImage(r)), false, &Options{})
			if err != nil {
				t.Fatalf("cut after %d operations: %v", cut, err)
			}
			if err := img.View(func(tx *Tx) error {
				b, err := tx.Bucket("b")
				if err != nil {
					return err
				}
				var gen byte
				for i := 0; i < keys; i++ {
					v, ok, err := b.Get([]byte(fmt.Sprintf("k%04d", i)))
					if err != nil || !ok {
						return fmt.Errorf("key %d: found %v, %v", i, ok, err)
					}
					if i == 0 {
						gen = v[0]
					}
					if len(v) != 102 || v[0] != gen || gen < '5' {
						return fmt.Errorf("key %d holds %q, key 0 is of commit %c", i, v, gen)
					}
				}
				return nil
			}); err != nil {
				t.Fatalf("cut after %d operations: %v", cut, err)
			}
		}
		if done {
			return
		}
	}
}
