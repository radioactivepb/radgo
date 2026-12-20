package kv

import (
	"fmt"
	"os"
	"testing"
)

// A branch that lists one child many times must not make a scan visit it
// fanout^depth times (#248): the cursor checks leaf keys against the
// range their branch gives, so the repeat is corruption.
func TestScanSharedSubtreeRejected(t *testing.T) {
	path := sharedSubtreeDB(t)
	db, err := Open(path, &Options{ReadOnly: true})
	must(t, err)
	defer db.Close()
	n := 0
	var scanErr error
	must(t, db.View(func(tx *Tx) error {
		b, err := tx.Bucket("b")
		if err != nil {
			return err
		}
		for _, err := range b.Scan(nil, nil) {
			if err != nil {
				scanErr = err
				break
			}
			n++
		}
		return nil
	}))
	if scanErr == nil {
		t.Errorf("scan of a shared subtree returned %d entries and no error", n)
	}
	if n > 1 {
		t.Errorf("scan returned %d entries, want at most the one real key", n)
	}
	// Seeking from the end walks backwards through the repeats too.
	must(t, db.View(func(tx *Tx) error {
		b, err := tx.Bucket("b")
		if err != nil {
			return err
		}
		c := b.Cursor()
		_, _, ok, err := c.Last()
		for i := 0; ok && err == nil && i < 10; i++ {
			_, _, ok, err = c.Prev()
		}
		if err == nil {
			t.Error("backward walk of a shared subtree: no error")
		}
		return nil
	}))
}

// sharedSubtreeDB builds a checksum-valid file whose bucket "b" has 4
// levels of branch pages that each list the level below 250 times (level
// 0 is the bucket's one real leaf) and returns its path.
func sharedSubtreeDB(t *testing.T) string {
	db, path := tmpDB(t, &Options{NoSync: true, PageSize: 4096})
	must(t, db.Update(func(tx *Tx) error {
		b, err := tx.CreateBucket("b")
		if err != nil {
			return err
		}
		return b.Put([]byte("k"), []byte("v"))
	}))
	var root pgid
	must(t, db.View(func(tx *Tx) error {
		b, err := tx.Bucket("b")
		root = b.root
		return err
	}))
	high := db.m.high
	must(t, db.Close())

	// Pages high..high+levels-1: branch level i points 300 times at level i-1
	// (level 0 is the bucket's real leaf). Then point the bucket at the top.
	const levels, fanout = 4, 250
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	must(t, err)
	child := root
	for i := 0; i < levels; i++ {
		n := &node{id: high + pgid(i)}
		for j := 0; j < fanout; j++ {
			n.keys = append(n.keys, []byte(fmt.Sprintf("%04d", j)))
			n.kids = append(n.kids, child)
		}
		buf, ok := n.encode(4096)
		if !ok {
			t.Fatal("encode")
		}
		_, err := f.WriteAt(buf, int64(n.id)*4096)
		must(t, err)
		child = n.id
	}
	// Rewrite the catalog leaf (a single entry "b") and the meta page.
	db2, err := open(fileOf(f), false, &Options{NoSync: true})
	must(t, err)
	m := db2.m
	cat := &node{id: m.catalog, leaf: true, keys: [][]byte{[]byte("b")}}
	var v [8]byte
	for i := 0; i < 8; i++ {
		v[i] = byte(uint64(child) >> (8 * i))
	}
	cat.vals = []val{{data: v[:]}}
	buf, _ := cat.encode(4096)
	_, err = f.WriteAt(buf, int64(m.catalog)*4096)
	must(t, err)
	m.high = high + levels
	_, err = f.WriteAt(m.encode(4096), int64(m.txid%2)*4096)
	must(t, err)
	must(t, f.Close())

	return path
}

type osFile struct{ *os.File }

func fileOf(f *os.File) file { return osFile{f} }
