package kv

import (
	"bytes"
	"fmt"
)

// Check verifies the whole file: every page's checksum, key order, that
// each page is used exactly once (by a tree, an overflow chain, the free
// list, or the free list's own pages) and that no page is lost. It blocks
// writers while it runs.
func (db *DB) Check() error {
	db.writer.Lock()
	defer db.writer.Unlock()
	tx, err := db.Begin(false)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	used := map[pgid]string{}
	claim := func(id pgid, what string) error {
		if id < 2 || id >= tx.m.high {
			return fmt.Errorf("kv: %s uses page %d outside the database", what, id)
		}
		if prev, dup := used[id]; dup {
			return fmt.Errorf("kv: page %d is used by both %s and %s", id, prev, what)
		}
		used[id] = what
		return nil
	}
	var walk func(id pgid, what string, lo, hi []byte, depth int) error
	walk = func(id pgid, what string, lo, hi []byte, depth int) error {
		if id == 0 {
			return nil
		}
		if depth > maxDepth {
			return fmt.Errorf("kv: %s: tree is deeper than %d levels", what, maxDepth)
		}
		if err := claim(id, what); err != nil {
			return err
		}
		n, err := tx.node(id)
		if err != nil {
			return err
		}
		if n.leaf {
			for i, k := range n.keys {
				if hi != nil && bytes.Compare(k, hi) >= 0 {
					return fmt.Errorf("kv: %s: page %d key beyond its range", what, id)
				}
				if lo != nil && bytes.Compare(k, lo) < 0 {
					return fmt.Errorf("kv: %s: page %d key below its range", what, id)
				}
				if v := n.vals[i]; v.ovf != 0 {
					ids, err := tx.chain(v)
					if err != nil {
						return err
					}
					for _, o := range ids {
						if err := claim(o, what+" overflow"); err != nil {
							return err
						}
					}
					if _, err := tx.readVal(v); err != nil {
						return err
					}
				}
			}
			if len(n.keys) == 0 {
				return fmt.Errorf("kv: %s: empty leaf page %d", what, id)
			}
			return nil
		}
		if len(n.keys) == 0 {
			return fmt.Errorf("kv: %s: empty branch page %d", what, id)
		}
		for i, kid := range n.kids {
			l, h := lo, hi
			if i > 0 {
				l = n.keys[i]
			}
			if i+1 < len(n.keys) {
				h = n.keys[i+1]
			}
			if err := walk(kid, what, l, h, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(tx.catalog, "catalog", nil, nil, 0); err != nil {
		return err
	}
	c := &Cursor{tx: tx, root: tx.catalog}
	for k, v, ok, err := c.First(); ok || err != nil; k, v, ok, err = c.Next() {
		if err != nil {
			return err
		}
		root, _, err := decodeCatalog(string(k), v)
		if err != nil {
			return err
		}
		if err := walk(root, "bucket "+string(k), nil, nil, 0); err != nil {
			return err
		}
		// A full forward and backward pass must agree.
		b := &Bucket{tx: tx, name: string(k), root: root}
		var fwd, back int
		bc := b.Cursor()
		for _, _, ok, err := bc.First(); ok || err != nil; _, _, ok, err = bc.Next() {
			if err != nil {
				return err
			}
			fwd++
		}
		for _, _, ok, err := bc.Last(); ok || err != nil; _, _, ok, err = bc.Prev() {
			if err != nil {
				return err
			}
			back++
		}
		if fwd != back {
			return fmt.Errorf("kv: bucket %q: %d keys forward, %d backward", k, fwd, back)
		}
	}
	m := tx.m
	db.mu.Lock()
	defer db.mu.Unlock()
	for _, p := range db.flPages {
		if err := claim(p, "the free list pages"); err != nil {
			return err
		}
	}
	for _, p := range db.free {
		if err := claim(p, "the free list"); err != nil {
			return err
		}
	}
	for t, ps := range db.pending {
		for _, p := range ps {
			if err := claim(p, fmt.Sprintf("pending of transaction %d", t)); err != nil {
				return err
			}
		}
	}
	for t, ps := range db.flOld {
		for _, p := range ps {
			if err := claim(p, fmt.Sprintf("the free list pages of snapshot %d", t)); err != nil {
				return err
			}
		}
	}
	for id := pgid(2); id < m.high; id++ {
		if _, ok := used[id]; !ok {
			return fmt.Errorf("kv: page %d is not used by anything", id)
		}
	}
	return nil
}

func le64(b []byte) uint64 {
	var v uint64
	for i := 7; i >= 0; i-- {
		v = v<<8 | uint64(b[i])
	}
	return v
}
