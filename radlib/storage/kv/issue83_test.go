package kv

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// TestIssue83GrowthUnderReader: commits made while a read transaction is
// open grow the file by the pages they replace, not by a copy of the free
// list each. With a long free list that growth was exponential: 400
// one-key commits took this file from 5 MB past 1 GB.
func TestIssue83GrowthUnderReader(t *testing.T) {
	db, path := tmpDB(t, &Options{PageSize: 512, NoSync: true})
	put := func(k string, v []byte) {
		t.Helper()
		must(t, db.Update(func(tx *Tx) error {
			b, err := tx.CreateBucketIfNotExists("b")
			if err != nil {
				return err
			}
			if v == nil {
				return b.Delete([]byte(k))
			}
			return b.Put([]byte(k), v)
		}))
	}
	// A long free list: 5 MB written, then deleted.
	put("big", make([]byte, 5<<20))
	put("big", nil)
	put("x", []byte("before"))

	tx, err := db.Begin(false)
	must(t, err)
	var want bytes.Buffer
	_, err = tx.WriteTo(&want)
	must(t, err)
	start := db.Stats()
	const commits = 400
	for i := 0; i < commits; i++ {
		put("x", []byte(fmt.Sprint(i)))
		if i%50 == 0 {
			must(t, db.Check())
		}
	}
	s := db.Stats()
	if grown := s.Pages - start.Pages; grown > 10*commits {
		t.Errorf("%d commits beside a reader grew the file by %d pages (%d to %d)", commits, grown, start.Pages, s.Pages)
	}
	// The reader's own snapshot, its free list included, is untouched.
	var got bytes.Buffer
	if _, err := tx.WriteTo(&got); err != nil {
		t.Fatalf("WriteTo of the old snapshot: %v", err)
	}
	if !bytes.Equal(got.Bytes(), want.Bytes()) {
		t.Error("the old snapshot's copy changed")
	}
	// A crash now loses no page: the persisted free list names the replaced lists'
	// pages, as a copy of the file, opened with no readers, shows.
	raw, err := os.ReadFile(path)
	must(t, err)
	crashed := filepath.Join(t.TempDir(), "crashed.db")
	must(t, os.WriteFile(crashed, raw, 0o600))
	cdb, err := Open(crashed, &Options{NoSync: true})
	must(t, err)
	if len(db.flOld) == 0 {
		t.Error("no replaced free list is kept beside the reader")
	}
	must(t, cdb.Check())
	must(t, cdb.Close())

	must(t, tx.Rollback())
	put("x", []byte("after"))
	if n := len(db.flOld); n > 1 {
		t.Errorf("%d replaced free lists kept with no readers", n)
	}
	must(t, db.Check())
	must(t, db.Close())

	// Reopened, every page is accounted for.
	db, err = Open(filepath.Clean(path), &Options{NoSync: true})
	must(t, err)
	defer db.Close()
	must(t, db.Check())
}
