package kv

import (
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"testing"
)

// v21Entry builds a catalog entry the way kv 0.3 writes one for a bucket
// that has used NextSequence (#499): the root page and then the sequence,
// both little-endian uint64, 16 bytes in all.
func v21Entry(root pgid, seq uint64) []byte {
	b := binary.LittleEndian.AppendUint64(nil, uint64(root))
	return binary.LittleEndian.AppendUint64(b, seq)
}

// rawCatalog returns the stored catalog entry for name.
func rawCatalog(t *testing.T, db *DB, name string) []byte {
	t.Helper()
	var out []byte
	must(t, db.View(func(tx *Tx) error {
		v, ok, err := tx.get(tx.catalog, []byte(name))
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("no catalog entry %q", name)
		}
		b, err := tx.readVal(v)
		out = append([]byte(nil), b...)
		return err
	}))
	return out
}

// TestIssue538SequenceCatalogEntry: a file written by kv 0.3, with buckets
// whose catalog entry carries a sequence, opens, lists, checks and deletes
// in 0.2.x, and a 0.2.x write keeps the sequence for 0.3.
func TestIssue538SequenceCatalogEntry(t *testing.T) {
	db, path := tmpDB(t, nil)
	must(t, db.Update(func(tx *Tx) error {
		for _, n := range []string{"ids", "gone", "plain"} {
			b, err := tx.CreateBucket(n)
			if err != nil {
				return err
			}
			for i := range 50 {
				if err := b.Put(fmt.Appendf(nil, "%s%03d", n, i), []byte("v")); err != nil {
					return err
				}
			}
		}
		return nil
	}))
	// Rewrite two entries in the 0.3 form, as 0.3 would after NextSequence.
	must(t, db.Update(func(tx *Tx) error {
		for n, seq := range map[string]uint64{"ids": 42, "gone": 7} {
			root, _, _, err := tx.catalogGet(n)
			if err != nil {
				return err
			}
			if err := tx.put(&tx.catalog, []byte(n), v21Entry(root, seq)); err != nil {
				return err
			}
		}
		return nil
	}))
	must(t, db.Close())

	db, err := Open(path, &Options{NoSync: true})
	must(t, err)
	defer db.Close()
	must(t, db.Check())

	must(t, db.View(func(tx *Tx) error {
		names, err := tx.Buckets()
		if err != nil {
			return err
		}
		if want := []string{"gone", "ids", "plain"}; !slices.Equal(names, want) {
			return fmt.Errorf("Buckets = %q, want %q", names, want)
		}
		b, err := tx.Bucket("ids")
		if err != nil {
			return fmt.Errorf("Bucket(ids): %w", err)
		}
		if b.seq != 42 {
			return fmt.Errorf("seq = %d, want 42", b.seq)
		}
		v, ok, err := b.Get([]byte("ids007"))
		if err != nil || !ok || string(v) != "v" {
			return fmt.Errorf("Get = %q %v %v", v, ok, err)
		}
		return nil
	}))

	// A 0.2.x write to the bucket rewrites its entry and keeps the sequence;
	// DeleteBucket works on a 16-byte entry; an untouched 8-byte entry is
	// still written in the 8-byte form.
	must(t, db.Update(func(tx *Tx) error {
		for _, n := range []string{"ids", "plain"} {
			b, err := tx.Bucket(n)
			if err != nil {
				return err
			}
			if err := b.Put([]byte("new"), []byte("x")); err != nil {
				return err
			}
		}
		return tx.DeleteBucket("gone")
	}))
	must(t, db.Check())
	e := rawCatalog(t, db, "ids")
	if len(e) != 16 || le64(e[8:]) != 42 {
		t.Fatalf("ids entry after rewrite = %x, want 16 bytes with sequence 42", e)
	}
	if e := rawCatalog(t, db, "plain"); len(e) != 8 {
		t.Fatalf("plain entry = %x, want 8 bytes", e)
	}
	must(t, db.View(func(tx *Tx) error {
		if _, err := tx.Bucket("gone"); err != ErrBucketNotFound {
			return fmt.Errorf("Bucket(gone) after delete: %v", err)
		}
		b, err := tx.Bucket("ids")
		if err != nil {
			return err
		}
		root, _, _, err := tx.catalogGet("ids")
		if err != nil {
			return err
		}
		if b.root != root || b.seq != 42 {
			return fmt.Errorf("ids root/seq = %d/%d", b.root, b.seq)
		}
		if _, ok, err := b.Get([]byte("new")); !ok || err != nil {
			return fmt.Errorf("Get(new) = %v %v", ok, err)
		}
		return nil
	}))

	// Recreating a deleted bucket starts with no sequence, as in 0.3.
	must(t, db.Update(func(tx *Tx) error {
		_, err := tx.CreateBucket("gone")
		return err
	}))
	if e := rawCatalog(t, db, "gone"); len(e) != 8 {
		t.Fatalf("recreated entry = %x, want 8 bytes", e)
	}
}

// TestIssue538BadCatalogLength: lengths other than 8 and 16 stay corrupt.
func TestIssue538BadCatalogLength(t *testing.T) {
	for _, n := range []int{0, 7, 9, 12, 15, 17, 24} {
		_, _, err := decodeCatalog("x", make([]byte, n))
		var ce *CorruptError
		if !errors.As(err, &ce) {
			t.Errorf("len %d: err = %v, want CorruptError", n, err)
		}
	}
	root, seq, err := decodeCatalog("x", v21Entry(9, 1<<40))
	if err != nil || root != 9 || seq != 1<<40 {
		t.Fatalf("decode = %d %d %v", root, seq, err)
	}
	if got := encodeCatalog(9, 1<<40); !slices.Equal(got, v21Entry(9, 1<<40)) {
		t.Fatalf("encode = %x", got)
	}
	if got := encodeCatalog(9, 0); len(got) != 8 || le64(got) != 9 {
		t.Fatalf("encode no seq = %x", got)
	}
}
