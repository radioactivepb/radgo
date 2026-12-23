package kv

import (
	"bytes"
	"encoding/binary"
	"errors"
	"iter"
	"math"
	"sort"
)

// Bucket is a named, ordered map from byte-string keys to byte-string
// values.
type Bucket struct {
	tx      *Tx
	name    string
	root    pgid
	seq     uint64 // last value NextSequence returned
	dirty   bool
	deleted bool
}

// check reports whether the transaction can still be used: not ended, and
// its DB not closed. A write transaction never sees a closed DB, since Close
// waits for it.
func (tx *Tx) check() error {
	if tx.done || tx.db.closed.Load() {
		return ErrClosed
	}
	return nil
}

func (tx *Tx) catalogGet(name string) (pgid, uint64, bool, error) {
	v, ok, err := tx.get(tx.catalog, []byte(name))
	if err != nil || !ok {
		return 0, 0, false, err
	}
	b, err := tx.readVal(v)
	if err != nil {
		return 0, 0, false, err
	}
	root, seq, err := decodeCatalog(name, b)
	return root, seq, err == nil, err
}

// A catalog entry is the bucket's root page, followed by its sequence when
// that is not zero: 8 or 16 bytes, so that a file whose buckets never used
// NextSequence stays readable by versions before it.
func decodeCatalog(name string, b []byte) (pgid, uint64, error) {
	switch len(b) {
	case 8:
		return pgid(le64(b)), 0, nil
	case 16:
		return pgid(le64(b)), le64(b[8:]), nil
	}
	return 0, 0, corruptf("catalog entry %q is %d bytes", name, len(b))
}

func encodeCatalog(root pgid, seq uint64) []byte {
	b := make([]byte, 8, 16)
	binary.LittleEndian.PutUint64(b, uint64(root))
	if seq != 0 {
		b = binary.LittleEndian.AppendUint64(b, seq)
	}
	return b
}

// Bucket returns the named bucket, or ErrBucketNotFound.
func (tx *Tx) Bucket(name string) (*Bucket, error) {
	if err := tx.check(); err != nil {
		return nil, err
	}
	if b, ok := tx.buckets[name]; ok && !b.deleted {
		return b, nil
	}
	root, seq, ok, err := tx.catalogGet(name)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrBucketNotFound
	}
	b := &Bucket{tx: tx, name: name, root: root, seq: seq}
	tx.buckets[name] = b
	return b, nil
}

// CreateBucket makes a new, empty bucket.
func (tx *Tx) CreateBucket(name string) (*Bucket, error) {
	if err := tx.check(); err != nil {
		return nil, err
	}
	if !tx.writable {
		return nil, ErrReadOnly
	}
	if name == "" || len(name) > maxBucket || len(name) > tx.maxKey() {
		return nil, ErrBucketName
	}
	if _, err := tx.Bucket(name); err == nil {
		return nil, ErrBucketExists
	} else if err != ErrBucketNotFound {
		return nil, err
	}
	b := &Bucket{tx: tx, name: name, dirty: true}
	tx.buckets[name] = b
	return b, nil
}

// CreateBucketIfNotExists returns the bucket, creating it if needed.
func (tx *Tx) CreateBucketIfNotExists(name string) (*Bucket, error) {
	b, err := tx.CreateBucket(name)
	if err == ErrBucketExists {
		return tx.Bucket(name)
	}
	return b, err
}

// DeleteBucket removes a bucket and everything in it.
func (tx *Tx) DeleteBucket(name string) error {
	if err := tx.check(); err != nil {
		return err
	}
	if !tx.writable {
		return ErrReadOnly
	}
	b, err := tx.Bucket(name)
	if err != nil {
		return err
	}
	if err := tx.freeTree(b.root, 0); err != nil {
		return err
	}
	b.deleted = true
	delete(tx.buckets, name)
	if _, err := tx.del(&tx.catalog, []byte(name)); err != nil {
		return err
	}
	return nil
}

// Buckets lists the bucket names in order.
func (tx *Tx) Buckets() ([]string, error) {
	if err := tx.check(); err != nil {
		return nil, err
	}
	names := map[string]bool{}
	c := &Cursor{tx: tx, root: tx.catalog}
	for k, _, ok, err := c.First(); ok || err != nil; k, _, ok, err = c.Next() {
		if err != nil {
			return nil, err
		}
		names[string(k)] = true
	}
	for n, b := range tx.buckets {
		if b.deleted {
			delete(names, n)
		} else {
			names[n] = true
		}
	}
	out := make([]string, 0, len(names))
	for n := range names {
		out = append(out, n)
	}
	sort.Strings(out)
	return out, nil
}

func (b *Bucket) live() error {
	if err := b.tx.check(); err != nil {
		return err
	}
	if b.deleted {
		return ErrBucketNotFound
	}
	return nil
}

// Get returns a copy of the value for key.
func (b *Bucket) Get(key []byte) ([]byte, bool, error) {
	if err := b.live(); err != nil {
		return nil, false, err
	}
	v, ok, err := b.tx.get(b.root, key)
	if err != nil || !ok {
		return nil, false, err
	}
	data, err := b.tx.readVal(v)
	return data, err == nil, err
}

// Put sets key to value. Keys may be up to a page size / 8 long (512 bytes
// by default); values up to 2 GiB.
func (b *Bucket) Put(key, value []byte) error {
	if err := b.live(); err != nil {
		return err
	}
	if !b.tx.writable {
		return ErrReadOnly
	}
	if len(key) == 0 {
		return ErrKeyEmpty
	}
	if len(key) > b.tx.maxKey() {
		return ErrKeyTooLarge
	}
	if uint64(len(value)) > 1<<31 {
		return ErrValueTooLarge
	}
	b.dirty = true
	return b.tx.put(&b.root, key, value)
}

// Delete removes key. It is not an error if the key is absent.
func (b *Bucket) Delete(key []byte) error {
	if err := b.live(); err != nil {
		return err
	}
	if !b.tx.writable {
		return ErrReadOnly
	}
	ok, err := b.tx.del(&b.root, key)
	if ok {
		b.dirty = true
	}
	return err
}

// NextSequence returns the bucket's next sequence number: 1 the first time,
// then 2, 3 and so on, for use as an auto-increment id. It needs a write
// transaction; the number is kept with the bucket when the transaction
// commits, so a rolled-back transaction gives its numbers out again.
// Deleting the bucket resets the sequence.
func (b *Bucket) NextSequence() (uint64, error) {
	if err := b.live(); err != nil {
		return 0, err
	}
	if !b.tx.writable {
		return 0, ErrReadOnly
	}
	if b.seq == math.MaxUint64 {
		return 0, errors.New("kv: bucket sequence is exhausted")
	}
	b.seq++
	b.dirty = true
	return b.seq, nil
}

// Sequence returns the last number NextSequence returned for the bucket, or
// 0 if it was never called.
func (b *Bucket) Sequence() uint64 { return b.seq }

// Cursor returns a cursor over the bucket. Changing the bucket while a cursor
// is in use leaves the cursor's position undefined.
func (b *Bucket) Cursor() *Cursor { return &Cursor{tx: b.tx, root: b.root, b: b} }

// Scan iterates over the keys from start (inclusive) to end (exclusive); a
// nil bound is open. The key and value are copies.
func (b *Bucket) Scan(start, end []byte) iter.Seq2[[2][]byte, error] {
	return func(yield func([2][]byte, error) bool) {
		if err := b.live(); err != nil {
			yield([2][]byte{}, err)
			return
		}
		c := b.Cursor()
		var k, v []byte
		var ok bool
		var err error
		if start == nil {
			k, v, ok, err = c.First()
		} else {
			k, v, ok, err = c.Seek(start)
		}
		for ; ok || err != nil; k, v, ok, err = c.Next() {
			if err != nil {
				yield([2][]byte{}, err)
				return
			}
			if end != nil && bytes.Compare(k, end) >= 0 {
				return
			}
			if !yield([2][]byte{k, v}, nil) {
				return
			}
		}
	}
}

// Cursor walks a bucket's keys in order.
type Cursor struct {
	tx    *Tx
	b     *Bucket
	root  pgid
	stack []cframe
	state int // 1 after the last key, -1 before the first
}

type cframe struct {
	n      *node
	i      int
	lo, hi []byte // the key range n's parents allow (nil: unbounded)
}

// kidRange returns the key range of the child at f.i, as Check computes
// it.
func (f *cframe) kidRange() (lo, hi []byte) {
	lo, hi = f.lo, f.hi
	if f.i > 0 {
		lo = f.n.keys[f.i]
	}
	if f.i+1 < len(f.n.keys) {
		hi = f.n.keys[f.i+1]
	}
	return lo, hi
}

func (c *Cursor) rootID() pgid {
	if c.b != nil {
		return c.b.root
	}
	return c.root
}

func (c *Cursor) current() ([]byte, []byte, bool, error) {
	f := c.stack[len(c.stack)-1]
	v, err := c.tx.readVal(f.n.vals[f.i])
	if err != nil {
		return nil, nil, false, err
	}
	return append([]byte{}, f.n.keys[f.i]...), v, true, nil
}

// descend pushes frames down to a leaf, to the first or last entry, or to
// the one holding key.
//
// A leaf whose keys fall outside the range its parents give, or a stored
// empty leaf below a branch, is corruption. Checking that here, as Check
// does, keeps a crafted file whose branches list one child many times
// from making a scan visit it fanout^depth times (#248): the children of
// a branch have disjoint ranges, so a leaf fits under at most one.
func (c *Cursor) descend(id pgid, mode int, key []byte) error {
	var lo, hi []byte
	if k := len(c.stack); k > 0 {
		lo, hi = c.stack[k-1].kidRange()
	}
	for depth := 0; ; depth++ {
		if depth > maxDepth {
			return corruptf("tree is deeper than %d levels", maxDepth)
		}
		n, err := c.tx.node(id)
		if err != nil {
			return err
		}
		if n.leaf {
			if len(n.keys) == 0 {
				// Only a transaction's own modified pages may be empty.
				if len(c.stack) > 0 && c.tx.dirty[n.id] != n {
					return corruptf("page %d: empty leaf", n.id)
				}
			} else if lo != nil && bytes.Compare(n.keys[0], lo) < 0 ||
				hi != nil && bytes.Compare(n.keys[len(n.keys)-1], hi) >= 0 {
				return corruptf("page %d: keys outside the range of their branch", n.id)
			}
			i := 0
			switch mode {
			case 1:
				i = len(n.keys) - 1
			case 2:
				i, _ = leafIndex(n, key)
			}
			c.stack = append(c.stack, cframe{n, i, lo, hi})
			return nil
		}
		if len(n.keys) == 0 {
			return corruptf("page %d: empty branch", n.id)
		}
		i := 0
		switch mode {
		case 1:
			i = len(n.keys) - 1
		case 2:
			i = childIndex(n, key)
		}
		c.stack = append(c.stack, cframe{n, i, lo, hi})
		lo, hi = c.stack[len(c.stack)-1].kidRange()
		id = n.kids[i]
	}
}

// First moves to the first key.
func (c *Cursor) First() (key, value []byte, ok bool, err error) {
	if err := c.tx.check(); err != nil {
		return nil, nil, false, err
	}
	c.stack, c.state = c.stack[:0], 0
	if c.rootID() == 0 {
		return nil, nil, false, nil
	}
	if err := c.descend(c.rootID(), 0, nil); err != nil {
		return nil, nil, false, err
	}
	return c.settle(true)
}

// Last moves to the last key.
func (c *Cursor) Last() (key, value []byte, ok bool, err error) {
	if err := c.tx.check(); err != nil {
		return nil, nil, false, err
	}
	c.stack, c.state = c.stack[:0], 0
	if c.rootID() == 0 {
		return nil, nil, false, nil
	}
	if err := c.descend(c.rootID(), 1, nil); err != nil {
		return nil, nil, false, err
	}
	return c.settle(false)
}

// Seek moves to the first key at or after key.
func (c *Cursor) Seek(key []byte) ([]byte, []byte, bool, error) {
	if err := c.tx.check(); err != nil {
		return nil, nil, false, err
	}
	c.stack, c.state = c.stack[:0], 0
	if c.rootID() == 0 {
		return nil, nil, false, nil
	}
	if err := c.descend(c.rootID(), 2, key); err != nil {
		return nil, nil, false, err
	}
	return c.settle(true)
}

// settle makes the top frame point at a real entry, moving forward or
// backward over empty or exhausted leaves.
func (c *Cursor) settle(forward bool) ([]byte, []byte, bool, error) {
	f := &c.stack[len(c.stack)-1]
	if f.i >= 0 && f.i < len(f.n.keys) {
		return c.current()
	}
	if forward {
		return c.Next()
	}
	return c.Prev()
}

// Next moves to the following key.
func (c *Cursor) Next() ([]byte, []byte, bool, error) {
	if err := c.tx.check(); err != nil {
		return nil, nil, false, err
	}
	if len(c.stack) == 0 {
		if c.state == 1 {
			return nil, nil, false, nil
		}
		return c.First()
	}
	top := len(c.stack) - 1
	if f := &c.stack[top]; f.i+1 < len(f.n.keys) && f.i >= 0 {
		f.i++
		return c.current()
	}
	// Climb to a branch with a next child, then go down its left edge.
	for top--; top >= 0; top-- {
		f := &c.stack[top]
		if f.i+1 < len(f.n.kids) {
			f.i++
			c.stack = c.stack[:top+1]
			if err := c.descend(f.n.kids[f.i], 0, nil); err != nil {
				return nil, nil, false, err
			}
			l := c.stack[len(c.stack)-1]
			if len(l.n.keys) == 0 {
				return c.Next()
			}
			return c.current()
		}
	}
	c.stack, c.state = c.stack[:0], 1
	return nil, nil, false, nil
}

// Prev moves to the preceding key.
func (c *Cursor) Prev() ([]byte, []byte, bool, error) {
	if err := c.tx.check(); err != nil {
		return nil, nil, false, err
	}
	if len(c.stack) == 0 {
		if c.state == -1 {
			return nil, nil, false, nil
		}
		return c.Last()
	}
	top := len(c.stack) - 1
	if f := &c.stack[top]; f.i-1 >= 0 && f.i-1 < len(f.n.keys) {
		f.i--
		return c.current()
	}
	for top--; top >= 0; top-- {
		f := &c.stack[top]
		if f.i-1 >= 0 {
			f.i--
			c.stack = c.stack[:top+1]
			if err := c.descend(f.n.kids[f.i], 1, nil); err != nil {
				return nil, nil, false, err
			}
			l := c.stack[len(c.stack)-1]
			if len(l.n.keys) == 0 {
				return c.Prev()
			}
			return c.current()
		}
	}
	c.stack, c.state = c.stack[:0], -1
	return nil, nil, false, nil
}
