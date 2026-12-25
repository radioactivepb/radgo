package kv

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"sort"
)

// Tx is a transaction. A read transaction sees the database as it was when
// it began. A write transaction sees its own changes; nothing is visible to
// others, or durable, until Commit. A Tx and the Buckets and Cursors made
// from it must not be shared between goroutines.
type Tx struct {
	db       *DB
	writable bool
	done     bool
	m        meta
	catalog  pgid

	dirty   map[pgid]*node
	raw     map[pgid][]byte
	avail   []pgid
	reuse   []pgid
	freed   []pgid
	high    pgid
	buckets map[string]*Bucket
}

// Begin starts a transaction. A write transaction waits for the previous one
// to finish. Close it with Commit or Rollback. After a commit failed at its
// meta page (see Commit), Begin(true) returns that commit's error until the
// database is reopened.
func (db *DB) Begin(writable bool) (*Tx, error) {
	if writable {
		if db.readOnly {
			return nil, ErrReadOnly
		}
		db.writer.Lock()
	}
	db.mu.Lock()
	if db.closed.Load() {
		db.mu.Unlock()
		if writable {
			db.writer.Unlock()
		}
		return nil, ErrClosed
	}
	if writable && db.failed != nil {
		err := db.failed
		db.mu.Unlock()
		db.writer.Unlock()
		return nil, err
	}
	tx := &Tx{db: db, writable: writable, m: db.m, buckets: map[string]*Bucket{}}
	tx.catalog, tx.high = db.m.catalog, db.m.high
	if writable {
		db.release()
		tx.avail = append([]pgid(nil), db.free...)
		tx.dirty = map[pgid]*node{}
		tx.raw = map[pgid][]byte{}
	} else {
		db.readers[tx.m.txid]++
	}
	db.mu.Unlock()
	return tx, nil
}

// View runs fn in a read transaction.
func (db *DB) View(fn func(*Tx) error) error {
	tx, err := db.Begin(false)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	return fn(tx)
}

// Update runs fn in a write transaction and commits it if fn returns nil.
// It rolls back if fn returns an error, panics or ends its goroutine (as
// testing.T.Fatal does).
func (db *DB) Update(fn func(*Tx) error) error {
	tx, err := db.Begin(true)
	if err != nil {
		return err
	}
	defer func() {
		if !tx.done {
			tx.Rollback()
		}
	}()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// ID returns the transaction's snapshot number: the number of the last
// transaction committed before it began. A write transaction commits as
// ID()+1.
func (tx *Tx) ID() uint64 { return tx.m.txid }

// Writable reports whether the transaction can modify the database.
func (tx *Tx) Writable() bool { return tx.writable }

// Rollback ends the transaction, discarding its changes. It returns
// ErrClosed if the transaction has already ended or the DB is closed (the
// transaction ends either way).
func (tx *Tx) Rollback() error {
	if tx.done {
		return ErrClosed
	}
	tx.finish()
	if tx.db.closed.Load() {
		return ErrClosed
	}
	return nil
}

func (tx *Tx) finish() {
	tx.done = true
	db := tx.db
	if tx.writable {
		tx.dirty, tx.raw = nil, nil
		db.writer.Unlock()
		return
	}
	db.mu.Lock()
	if db.readers[tx.m.txid]--; db.readers[tx.m.txid] <= 0 {
		delete(db.readers, tx.m.txid)
	}
	db.mu.Unlock()
}

// alloc returns an unused page id.
func (tx *Tx) alloc() pgid {
	var id pgid
	switch {
	case len(tx.reuse) > 0:
		id = tx.reuse[len(tx.reuse)-1]
		tx.reuse = tx.reuse[:len(tx.reuse)-1]
	case len(tx.avail) > 0:
		id = tx.avail[0]
		tx.avail = tx.avail[1:]
	default:
		id = tx.high
		tx.high++
	}
	tx.db.forget(id)
	return id
}

// free releases a page. One made by this transaction is reusable at once;
// an older one stays untouched until no reader can see it.
func (tx *Tx) free(id pgid) {
	if _, ok := tx.dirty[id]; ok {
		delete(tx.dirty, id)
		tx.reuse = append(tx.reuse, id)
		return
	}
	if _, ok := tx.raw[id]; ok {
		delete(tx.raw, id)
		tx.reuse = append(tx.reuse, id)
		return
	}
	tx.freed = append(tx.freed, id)
}

func (tx *Tx) node(id pgid) (*node, error) {
	if n, ok := tx.dirty[id]; ok {
		return n, nil
	}
	if n := tx.db.cached(id); n != nil {
		return n, nil
	}
	raw, err := tx.db.readPage(id, tx.high)
	if err != nil {
		return nil, err
	}
	n, err := decodeNode(id, raw)
	if err != nil {
		return nil, err
	}
	tx.db.remember(n)
	return n, nil
}

// writable returns a modifiable version of n, copying it to a new page the
// first time the transaction touches it.
func (tx *Tx) mutable(n *node) *node {
	if tx.dirty[n.id] == n {
		return n
	}
	c := &node{leaf: n.leaf, keys: append([][]byte(nil), n.keys...)}
	if n.leaf {
		c.vals = append([]val(nil), n.vals...)
	} else {
		c.kids = append([]pgid(nil), n.kids...)
	}
	tx.free(n.id)
	c.id = tx.alloc()
	tx.dirty[c.id] = c
	return c
}

func (tx *Tx) newNode(leaf bool) *node {
	n := &node{leaf: leaf, id: tx.alloc()}
	tx.dirty[n.id] = n
	return n
}

func (tx *Tx) ps() int { return tx.db.ps }

func (tx *Tx) maxKey() int    { return tx.ps() / 8 }
func (tx *Tx) maxInline() int { return tx.ps() / 4 }

// childIndex picks the child of a branch node that holds key.
func childIndex(n *node, key []byte) int {
	i := sort.Search(len(n.keys)-1, func(i int) bool { return bytes.Compare(n.keys[i+1], key) > 0 })
	return i
}

func leafIndex(n *node, key []byte) (int, bool) {
	i := sort.Search(len(n.keys), func(i int) bool { return bytes.Compare(n.keys[i], key) >= 0 })
	return i, i < len(n.keys) && bytes.Equal(n.keys[i], key)
}

// get looks key up in the tree at root.
func (tx *Tx) get(root pgid, key []byte) (val, bool, error) {
	id := root
	for depth := 0; id != 0; depth++ {
		if depth > maxDepth {
			return val{}, false, corruptf("tree is deeper than %d levels", maxDepth)
		}
		n, err := tx.node(id)
		if err != nil {
			return val{}, false, err
		}
		if n.leaf {
			i, ok := leafIndex(n, key)
			if !ok {
				return val{}, false, nil
			}
			return n.vals[i], true, nil
		}
		if len(n.keys) == 0 {
			return val{}, false, corruptf("page %d: empty branch", n.id)
		}
		id = n.kids[childIndex(n, key)]
	}
	return val{}, false, nil
}

// page returns a raw page: an overflow page of this transaction or one from
// the file.
func (tx *Tx) page(id pgid) ([]byte, error) {
	if b, ok := tx.raw[id]; ok {
		return b, nil
	}
	return tx.db.readPage(id, tx.high)
}

// readVal returns a copy of the value.
func (tx *Tx) readVal(v val) ([]byte, error) {
	if v.ovf == 0 {
		return append([]byte{}, v.data...), nil
	}
	out := make([]byte, 0, min(v.n, 1<<20))
	id := v.ovf
	for pages := uint64(0); uint64(len(out)) < v.n; pages++ {
		if pages > uint64(tx.high) {
			return nil, corruptf("overflow chain loops")
		}
		raw, err := tx.page(id)
		if err != nil {
			return nil, err
		}
		if raw[4] != ptOverflow {
			return nil, corruptf("page %d is not an overflow page", id)
		}
		used := uint64(binary.LittleEndian.Uint16(raw[6:]))
		if used == 0 || hdrSize+used > uint64(len(raw)) || used > v.n-uint64(len(out)) {
			return nil, corruptf("overflow page %d holds %d bytes", id, used)
		}
		out = append(out, raw[hdrSize:hdrSize+used]...)
		id = pgid(binary.LittleEndian.Uint64(raw[8:]))
		if uint64(len(out)) < v.n && id < 2 {
			return nil, corruptf("overflow chain ends early")
		}
	}
	return out, nil
}

// chain lists the pages of an overflow value.
func (tx *Tx) chain(v val) ([]pgid, error) {
	var ids []pgid
	id := v.ovf
	for got := uint64(0); got < v.n; {
		if uint64(len(ids)) > uint64(tx.high) {
			return nil, corruptf("overflow chain loops")
		}
		raw, err := tx.page(id)
		if err != nil {
			return nil, err
		}
		used := uint64(binary.LittleEndian.Uint16(raw[6:]))
		if raw[4] != ptOverflow || used == 0 {
			return nil, corruptf("page %d is not an overflow page", id)
		}
		ids = append(ids, id)
		got += used
		id = pgid(binary.LittleEndian.Uint64(raw[8:]))
		if got < v.n && id < 2 {
			return nil, corruptf("overflow chain ends early")
		}
	}
	return ids, nil
}

func (tx *Tx) freeVal(v val) error {
	if v.ovf == 0 {
		return nil
	}
	ids, err := tx.chain(v)
	if err != nil {
		return err
	}
	for _, id := range ids {
		tx.free(id)
	}
	return nil
}

// makeVal stores a value inline or in a new overflow chain.
func (tx *Tx) makeVal(value []byte) val {
	if len(value) <= tx.maxInline() {
		return val{data: append([]byte{}, value...)}
	}
	chunk := tx.ps() - hdrSize
	var ids []pgid
	for off := 0; off < len(value); off += chunk {
		ids = append(ids, tx.alloc())
	}
	for i, id := range ids {
		lo := i * chunk
		hi := min(lo+chunk, len(value))
		buf := make([]byte, tx.ps())
		buf[4] = ptOverflow
		binary.LittleEndian.PutUint16(buf[6:], uint16(hi-lo))
		if i+1 < len(ids) {
			binary.LittleEndian.PutUint64(buf[8:], uint64(ids[i+1]))
		}
		copy(buf[hdrSize:], value[lo:hi])
		seal(buf)
		tx.raw[id] = buf
	}
	return val{ovf: ids[0], n: uint64(len(value))}
}

// split divides an oversized node, returning the new right sibling and its
// first key.
func (tx *Tx) split(n *node) (*node, []byte, error) {
	cnt := len(n.keys)
	if cnt < 2 {
		return nil, nil, fmt.Errorf("kv: cannot split a page of %d cells", cnt)
	}
	total := n.size()
	best, bestMax, left := 1, 1<<30, hdrSize
	for k := 1; k < cnt; k++ {
		left += n.cellSize(k - 1)
		right := total - left + hdrSize
		m := max(left, right)
		if m < bestMax {
			best, bestMax = k, m
		}
	}
	if bestMax > tx.ps() {
		return nil, nil, fmt.Errorf("kv: cannot split a page evenly (%d bytes)", bestMax)
	}
	r := tx.newNode(n.leaf)
	r.keys = append([][]byte(nil), n.keys[best:]...)
	if n.leaf {
		r.vals = append([]val(nil), n.vals[best:]...)
		n.vals = n.vals[:best:best]
	} else {
		r.kids = append([]pgid(nil), n.kids[best:]...)
		n.kids = n.kids[:best:best]
	}
	n.keys = n.keys[:best:best]
	return r, r.keys[0], nil
}

// put sets key in the tree at *root.
func (tx *Tx) put(root *pgid, key []byte, value []byte) error {
	v := tx.makeVal(value)
	key = append([]byte{}, key...)
	if *root == 0 {
		n := tx.newNode(true)
		n.keys, n.vals = [][]byte{key}, []val{v}
		*root = n.id
		return nil
	}
	r, err := tx.node(*root)
	if err != nil {
		return err
	}
	r = tx.mutable(r)
	*root = r.id
	right, sep, err := tx.putInto(r, key, v, 0)
	if err != nil {
		return err
	}
	if right != nil {
		nr := tx.newNode(false)
		nr.keys = [][]byte{r.keys[0], sep}
		nr.kids = []pgid{r.id, right.id}
		*root = nr.id
	}
	return nil
}

func (tx *Tx) putInto(n *node, key []byte, v val, depth int) (*node, []byte, error) {
	if depth > maxDepth {
		return nil, nil, corruptf("tree is deeper than %d levels", maxDepth)
	}
	if n.leaf {
		i, ok := leafIndex(n, key)
		if ok {
			if err := tx.freeVal(n.vals[i]); err != nil {
				return nil, nil, err
			}
			n.vals[i] = v
		} else {
			n.keys = append(n.keys, nil)
			copy(n.keys[i+1:], n.keys[i:])
			n.keys[i] = key
			n.vals = append(n.vals, val{})
			copy(n.vals[i+1:], n.vals[i:])
			n.vals[i] = v
		}
	} else {
		if len(n.keys) == 0 {
			return nil, nil, corruptf("page %d: empty branch", n.id)
		}
		ci := childIndex(n, key)
		if ci == 0 && bytes.Compare(key, n.keys[0]) < 0 {
			n.keys[0] = key // keys[0] is a lower bound of the whole subtree
		}
		c, err := tx.node(n.kids[ci])
		if err != nil {
			return nil, nil, err
		}
		c = tx.mutable(c)
		n.kids[ci] = c.id
		right, sep, err := tx.putInto(c, key, v, depth+1)
		if err != nil {
			return nil, nil, err
		}
		// With no split below, n may still have grown: a longer key may
		// have replaced keys[0] above (#373), so fall through to the size
		// check.
		if right != nil {
			n.keys = append(n.keys, nil)
			copy(n.keys[ci+2:], n.keys[ci+1:])
			n.keys[ci+1] = sep
			n.kids = append(n.kids, 0)
			copy(n.kids[ci+2:], n.kids[ci+1:])
			n.kids[ci+1] = right.id
		}
	}
	if n.size() <= tx.ps() {
		return nil, nil, nil
	}
	return tx.split(n)
}

// del removes key from the tree at *root and reports whether it was there.
func (tx *Tx) del(root *pgid, key []byte) (bool, error) {
	if _, ok, err := tx.get(*root, key); err != nil || !ok {
		return false, err
	}
	r, err := tx.node(*root)
	if err != nil {
		return false, err
	}
	r = tx.mutable(r)
	*root = r.id
	if err := tx.delFrom(r, key, 0); err != nil {
		return false, err
	}
	// Shrink the tree from the top.
	for {
		switch {
		case r.leaf && len(r.keys) == 0, !r.leaf && len(r.keys) == 0:
			tx.free(r.id)
			*root = 0
			return true, nil
		case !r.leaf && len(r.keys) == 1:
			tx.free(r.id)
			*root = r.kids[0]
			c, err := tx.node(r.kids[0])
			if err != nil {
				return false, err
			}
			r = c
		default:
			return true, nil
		}
	}
}

func (tx *Tx) delFrom(n *node, key []byte, depth int) error {
	if depth > maxDepth {
		return corruptf("tree is deeper than %d levels", maxDepth)
	}
	if n.leaf {
		i, ok := leafIndex(n, key)
		if !ok {
			return nil
		}
		if err := tx.freeVal(n.vals[i]); err != nil {
			return err
		}
		n.keys = append(n.keys[:i], n.keys[i+1:]...)
		n.vals = append(n.vals[:i], n.vals[i+1:]...)
		return nil
	}
	ci := childIndex(n, key)
	c, err := tx.node(n.kids[ci])
	if err != nil {
		return err
	}
	c = tx.mutable(c)
	n.kids[ci] = c.id
	if err := tx.delFrom(c, key, depth+1); err != nil {
		return err
	}
	return tx.rebalance(n, ci, c)
}

// rebalance repairs child ci of n after a deletion: an empty child is
// dropped, a small one is merged with a neighbour when the two fit a page.
func (tx *Tx) rebalance(n *node, ci int, c *node) error {
	remove := func(i int) {
		n.keys = append(n.keys[:i], n.keys[i+1:]...)
		n.kids = append(n.kids[:i], n.kids[i+1:]...)
	}
	if len(c.keys) == 0 {
		tx.free(c.id)
		remove(ci)
		return nil
	}
	if c.size() >= tx.ps()/4 || len(n.keys) < 2 {
		return nil
	}
	if ci > 0 {
		l, err := tx.node(n.kids[ci-1])
		if err != nil {
			return err
		}
		if l.leaf == c.leaf && l.size()+c.size()-hdrSize <= tx.ps() && mergeable(l, c) {
			l = tx.mutable(l)
			n.kids[ci-1] = l.id
			appendNode(l, c)
			tx.free(c.id)
			remove(ci)
			return nil
		}
	}
	if ci+1 < len(n.keys) {
		r, err := tx.node(n.kids[ci+1])
		if err != nil {
			return err
		}
		if r.leaf == c.leaf && r.size()+c.size()-hdrSize <= tx.ps() && mergeable(c, r) {
			appendNode(c, r)
			tx.free(r.id)
			remove(ci + 1)
		}
	}
	return nil
}

// mergeable checks that the keys of a and b stay in order when joined.
func mergeable(a, b *node) bool {
	return len(a.keys) == 0 || len(b.keys) == 0 || bytes.Compare(a.keys[len(a.keys)-1], b.keys[0]) < 0
}

func appendNode(dst, src *node) {
	dst.keys = append(dst.keys, src.keys...)
	if dst.leaf {
		dst.vals = append(dst.vals, src.vals...)
	} else {
		dst.kids = append(dst.kids, src.kids...)
	}
}

// freeTree releases every page of the tree at root.
func (tx *Tx) freeTree(id pgid, depth int) error {
	if id == 0 {
		return nil
	}
	if depth > maxDepth {
		return corruptf("tree is deeper than %d levels", maxDepth)
	}
	n, err := tx.node(id)
	if err != nil {
		return err
	}
	if n.leaf {
		for _, v := range n.vals {
			if err := tx.freeVal(v); err != nil {
				return err
			}
		}
	} else {
		for _, k := range n.kids {
			if err := tx.freeTree(k, depth+1); err != nil {
				return err
			}
		}
	}
	tx.free(id)
	return nil
}
