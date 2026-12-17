package kv

import (
	"bytes"
	"fmt"
	"path/filepath"
	"testing"
)

// SYS-3: a branch page that is nearly full takes a new, longer lowest key in place of
// its first key (tx.go putInto: n.keys[0] = key) and returns without the size
// check when the child did not split. The page no longer fits and Commit
// fails with "does not fit its page" (ErrCorrupt) on a healthy database.
func TestIssue373BranchFirstKeyGrows(t *testing.T) {
	const ps = 512
	for fill := 1; fill <= 400; fill++ {
		db, err := Open(filepath.Join(t.TempDir(), fmt.Sprintf("t%d.db", fill)), &Options{PageSize: ps, NoSync: true})
		if err != nil {
			t.Fatal(err)
		}
		// Short keys "m0001"...: all valid, all within the documented limits.
		err = db.Update(func(tx *Tx) error {
			b, err := tx.CreateBucket("b")
			if err != nil {
				return err
			}
			for i := 0; i < fill; i++ {
				if err := b.Put([]byte(fmt.Sprintf("m%04d", i)), bytes.Repeat([]byte{'v'}, 100)); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("fill %d: %v", fill, err)
		}
		// One more Put: a 64-byte key (the documented maximum for 512-byte
		// pages) that sorts before every other key, with a tiny value.
		long := bytes.Repeat([]byte{'a'}, ps/8)
		err = db.Update(func(tx *Tx) error {
			b, err := tx.Bucket("b")
			if err != nil {
				return err
			}
			return b.Put(long, []byte("x"))
		})
		if err != nil {
			t.Fatalf("after %d short keys, Put of a valid %d-byte key that sorts first: %v", fill, len(long), err)
		}
		if err := db.Check(); err != nil {
			t.Fatalf("fill %d: Check: %v", fill, err)
		}
		db.Close()
	}
}
