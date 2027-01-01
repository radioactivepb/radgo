package table

import (
	"bytes"
	"fmt"
	"iter"

	"git.radon.win/radon/radgo/radlib/storage/kv"
)

// Query selects records by primary key or by one index, in key order. The
// bounds compare whole values (index values, or primary keys when Index is
// empty); entries with equal index values come in primary key order.
type Query struct {
	// Index is the index to read; empty means the primary key.
	Index string
	// Prefix keeps the values that start with it. With Tuple keys, a
	// Tuple of the first parts selects the values that have those parts.
	Prefix []byte
	// Value, if not nil, keeps only the records whose value is exactly
	// Value (with Index empty: the record with that primary key).
	Value []byte
	// Start and End keep the values in [Start, End); nil is open. They
	// combine with Prefix and Value.
	Start, End []byte
	// Reverse returns the records in descending order.
	Reverse bool
	// Limit is the most records to return; 0 means no limit.
	Limit int
	// After continues a paged query: the next value Page returned; empty
	// is the first page. The
	// other fields must be the same as for that page. A value from another
	// index, or from before New built the index again (after a migration, or
	// a change of Unique), gives ErrAfter: start again from the first page.
	After []byte
}

// Find returns the records q selects. The records are read as the
// iteration goes, so the collection must not change until it ends.
func (c *Collection[T]) Find(tx *kv.Tx, q Query) iter.Seq2[T, error] {
	return func(yield func(T, error) bool) {
		var zero T
		n := 0
		stopped := false
		err := c.query(tx, q, nil, func(_ []byte, v T) bool {
			n++
			if !yield(v, nil) {
				stopped = true
				return false
			}
			return q.Limit <= 0 || n < q.Limit
		})
		if err != nil && !stopped {
			yield(zero, err)
		}
	}
}

// Page returns up to q.Limit records (all of them if Limit is 0), and, if
// more follow, an opaque value to pass as q.After for the next page; next
// is nil on the last page. A page started this way stays correct when the
// collection changes between pages: it continues after the last record
// returned, as the index stands now. A record past the limit is not decoded.
func (c *Collection[T]) Page(tx *kv.Tx, q Query) (items []T, next []byte, err error) {
	var last []byte
	full := func() bool {
		if q.Limit > 0 && len(items) == q.Limit {
			next = last
			return true
		}
		return false
	}
	err = c.query(tx, q, full, func(k []byte, v T) bool {
		items = append(items, v)
		last = k
		return true
	})
	if err != nil {
		return nil, nil, err
	}
	return items, next, nil
}

func (c *Collection[T]) query(tx *kv.Tx, q Query, full func() bool, fn func(k []byte, v T) bool) error {
	b, err := c.bucket(tx)
	if err != nil {
		return err
	}
	var x *index[T]
	var base []byte
	enc := func(v []byte) []byte { return v }
	if q.Index == "" {
		base = []byte{recPrefix}
	} else {
		var ok bool
		if x, ok = c.byName[q.Index]; !ok {
			return fmt.Errorf("%w %q in %s", ErrUnknownIndex, q.Index, c.name)
		}
		base = x.prefix
		enc = func(v []byte) []byte { return appendEscaped(nil, v) }
	}
	join := func(v []byte) []byte { return append(append([]byte(nil), base...), enc(v)...) }
	lo, hi := join(q.Prefix), successor(join(q.Prefix))
	if q.Value != nil {
		v := join(q.Value)
		if x != nil {
			v = append(v, 0, 1)
		}
		if !bytes.HasPrefix(v, lo) {
			return nil
		}
		lo = v
		if x != nil {
			hi = successor(v)
		} else {
			hi = append(v, 0)
		}
	}
	if q.Start != nil {
		if s := join(q.Start); bytes.Compare(s, lo) > 0 {
			lo = s
		}
	}
	if q.End != nil {
		if e := join(q.End); hi == nil || bytes.Compare(e, hi) < 0 {
			hi = e
		}
	}
	if len(q.After) > 0 {
		if !bytes.HasPrefix(q.After, base) {
			return fmt.Errorf("table: %s: Query.After is not from a page of this query: %w", c.name, ErrAfter)
		}
		if q.Reverse {
			if hi == nil || bytes.Compare(q.After, hi) < 0 {
				hi = q.After
			}
		} else if a := append(append([]byte(nil), q.After...), 0); bytes.Compare(a, lo) > 0 {
			lo = a
		}
	}
	return c.scan(b, x, lo, hi, q.Reverse, full, fn)
}

// scan calls fn for the records of the bucket keys in [lo, hi) (hi nil:
// open): records themselves when x is nil, else those the entries of index
// x point to.
func (c *Collection[T]) scan(b *kv.Bucket, x *index[T], lo, hi []byte, reverse bool, full func() bool, fn func(k []byte, v T) bool) error {
	if hi != nil && bytes.Compare(lo, hi) >= 0 {
		return nil
	}
	cur := b.Cursor()
	var k, val []byte
	var ok bool
	var err error
	if !reverse {
		k, val, ok, err = cur.Seek(lo)
	} else if hi == nil {
		k, val, ok, err = cur.Last()
	} else {
		k, val, ok, err = cur.Seek(hi)
		if err == nil {
			if ok {
				k, val, ok, err = cur.Prev()
			} else {
				k, val, ok, err = cur.Last()
			}
		}
	}
	for ; err == nil && ok; func() {
		if reverse {
			k, val, ok, err = cur.Prev()
		} else {
			k, val, ok, err = cur.Next()
		}
	}() {
		if bytes.Compare(k, lo) < 0 || (hi != nil && bytes.Compare(k, hi) >= 0) {
			break
		}
		// A key in range proves that another page exists. The record
		// belongs to that page, including any error decoding it.
		if full != nil && full() {
			return nil
		}
		data := val
		if x != nil {
			pk, good := x.entryPK(k, val)
			if !good {
				return fmt.Errorf("table: %s: index %q: malformed entry %q: %w", c.name, x.Name, k, ErrInconsistent)
			}
			var found bool
			data, found, err = b.Get(recKey(pk))
			if err != nil {
				return err
			}
			if !found {
				return fmt.Errorf("table: %s: index %q: entry for missing record %q: %w", c.name, x.Name, pk, ErrInconsistent)
			}
		}
		v, err := c.decode(data)
		if err != nil {
			return err
		}
		if !fn(k, v) {
			return nil
		}
	}
	return err
}
