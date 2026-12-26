package table

import (
	"bytes"
	"encoding/binary"
	"fmt"

	"git.radon.win/radon/radgo/radlib/storage/kv"
)

type metaIndex struct {
	id     uint64
	unique bool
}

type meta struct {
	fresh   bool // the bucket holds nothing yet
	version uint64
	next    uint64
	idx     map[string]metaIndex
}

func readUvarint(b []byte) (uint64, bool) {
	v, n := binary.Uvarint(b)
	return v, n > 0 && n == len(b)
}

func (c *Collection[T]) readMeta(b *kv.Bucket) (meta, error) {
	m := meta{idx: map[string]metaIndex{}}
	bad := func(what string) error {
		return fmt.Errorf("table: %s: bad %s record: %w", c.name, what, ErrInconsistent)
	}
	ver, ok, err := b.Get([]byte(metaVer))
	if err != nil {
		return m, err
	}
	if !ok {
		for _, err := range b.Scan(nil, nil) {
			if err != nil {
				return m, err
			}
			return m, fmt.Errorf("table: bucket %q holds data but is not a collection", c.name)
		}
		m.fresh = true
		return m, nil
	}
	// A later version of this package that changes the layout sets metaFmt,
	// so that this one leaves the collection alone.
	if _, ok, err := b.Get([]byte(metaFmt)); err != nil {
		return m, err
	} else if ok {
		return m, fmt.Errorf("table: %s has a newer layout: %w", c.name, ErrNewerSchema)
	}
	if m.version, ok = readUvarint(ver); !ok {
		return m, bad("version")
	}
	next, ok, err := b.Get([]byte(metaNext))
	if err != nil {
		return m, err
	}
	if ok {
		if m.next, ok = readUvarint(next); !ok {
			return m, bad("index counter")
		}
	}
	for kv, err := range b.Scan([]byte(metaIdx), successor([]byte(metaIdx))) {
		if err != nil {
			return m, err
		}
		v := kv[1]
		if len(v) < 2 {
			return m, bad("index")
		}
		id, ok := readUvarint(v[:len(v)-1])
		if !ok || id >= m.next {
			return m, bad("index")
		}
		if v[len(v)-1] > 1 {
			return m, fmt.Errorf("table: %s has an index of a newer kind: %w", c.name, ErrNewerSchema)
		}
		m.idx[string(kv[0][len(metaIdx):])] = metaIndex{id: id, unique: v[len(v)-1]&1 != 0}
	}
	return m, nil
}

func idxKeyPrefix(id uint64) []byte { return binary.AppendUvarint([]byte{idxPrefix}, id) }

func encodeMetaIndex(m metaIndex) []byte {
	var f byte
	if m.unique {
		f = 1
	}
	return append(binary.AppendUvarint(nil, m.id), f)
}

// open brings the stored collection up to the schema; see New.
func (c *Collection[T]) open(tx *kv.Tx) error {
	b, err := tx.CreateBucketIfNotExists(c.name)
	if err != nil {
		return fmt.Errorf("table: %s: %w", c.name, err)
	}
	m, err := c.readMeta(b)
	if err != nil {
		return err
	}
	want := uint64(len(c.migrations))
	switch {
	case m.version > want:
		return fmt.Errorf("table: %s is at schema version %d, this program knows %d: %w", c.name, m.version, want, ErrNewerSchema)
	case m.fresh:
		if err := b.Put([]byte(metaVer), putUvarint(want)); err != nil {
			return err
		}
	case m.version < want:
		// Indexes are rebuilt from the migrated records.
		if err := dropPrefix(b, []byte{idxPrefix}); err != nil {
			return err
		}
		if err := dropPrefix(b, []byte(metaIdx)); err != nil {
			return err
		}
		m.idx = map[string]metaIndex{}
		if err := c.migrate(b, m.version); err != nil {
			return err
		}
		if err := b.Put([]byte(metaVer), putUvarint(want)); err != nil {
			return err
		}
	}
	for name, mi := range m.idx {
		if x, ok := c.byName[name]; ok && x.Unique == mi.unique {
			continue
		}
		if mi.unique {
			// Without the index this program could store two records with
			// the same value, and the one that declares it, probably a
			// newer version, could not open the collection any more.
			return fmt.Errorf("table: %s has the unique index %q, which this program does not declare as unique (dropping it takes a migration): %w",
				c.name, name, ErrNewerSchema)
		}
		if err := dropPrefix(b, idxKeyPrefix(mi.id)); err != nil {
			return err
		}
		if err := b.Delete([]byte(metaIdx + name)); err != nil {
			return err
		}
		delete(m.idx, name)
	}
	nextChanged := false
	for i := range c.indexes {
		x := &c.indexes[i]
		if mi, ok := m.idx[x.Name]; ok {
			x.prefix = idxKeyPrefix(mi.id)
			continue
		}
		mi := metaIndex{id: m.next, unique: x.Unique}
		m.next++
		nextChanged = true
		x.prefix = idxKeyPrefix(mi.id)
		if err := b.Put([]byte(metaIdx+x.Name), encodeMetaIndex(mi)); err != nil {
			return err
		}
		if err := c.build(b, x); err != nil {
			return err
		}
	}
	if nextChanged {
		return b.Put([]byte(metaNext), putUvarint(m.next))
	}
	return nil
}

// verifyOpen checks, in a read transaction, that the stored collection
// matches the schema and needs no changes.
func (c *Collection[T]) verifyOpen(tx *kv.Tx) error {
	b, err := c.bucket(tx)
	if err != nil {
		return err
	}
	m, err := c.readMeta(b)
	if err != nil {
		return err
	}
	stale := func(why string) error {
		return fmt.Errorf("table: %s %s, which a read-only database cannot do: %w", c.name, why, kv.ErrReadOnly)
	}
	want := uint64(len(c.migrations))
	if m.version > want {
		return fmt.Errorf("table: %s is at schema version %d, this program knows %d: %w", c.name, m.version, want, ErrNewerSchema)
	}
	if m.version < want {
		return stale("needs migrating")
	}
	for i := range c.indexes {
		x := &c.indexes[i]
		mi, ok := m.idx[x.Name]
		if ok && mi.unique && !x.Unique {
			return fmt.Errorf("table: %s has the unique index %q, which this program does not declare as unique: %w", c.name, x.Name, ErrNewerSchema)
		}
		if !ok || mi.unique != x.Unique {
			return stale(fmt.Sprintf("needs index %q built", x.Name))
		}
		x.prefix = idxKeyPrefix(mi.id)
	}
	return nil
}

const chunk = 256

// dropPrefix deletes every key that starts with p.
func dropPrefix(b *kv.Bucket, p []byte) error {
	for {
		var keys [][]byte
		for kv, err := range b.Scan(p, successor(p)) {
			if err != nil {
				return err
			}
			keys = append(keys, kv[0])
			if len(keys) == chunk {
				break
			}
		}
		if len(keys) == 0 {
			return nil
		}
		for _, k := range keys {
			if err := b.Delete(k); err != nil {
				return err
			}
		}
	}
}

// eachRecord calls fn for every record, reading them a chunk at a time so
// that fn may write to the bucket.
func eachRecord(b *kv.Bucket, fn func(pk, data []byte) error) error {
	lo, hi := []byte{recPrefix}, []byte{recPrefix + 1}
	for {
		var recs [][2][]byte
		for kv, err := range b.Scan(lo, hi) {
			if err != nil {
				return err
			}
			recs = append(recs, kv)
			if len(recs) == chunk {
				break
			}
		}
		if len(recs) == 0 {
			return nil
		}
		for _, r := range recs {
			if err := fn(r[0][1:], r[1]); err != nil {
				return err
			}
		}
		lo = append(recs[len(recs)-1][0], 0)
	}
}

// build adds the entries of index x for every record.
func (c *Collection[T]) build(b *kv.Bucket, x *index[T]) error {
	return eachRecord(b, func(pk, data []byte) error {
		v, err := c.decode(data)
		if err != nil {
			return err
		}
		for _, k := range x.entries(v, pk) {
			if len(k) > c.maxKey {
				return fmt.Errorf("table: %s: index %q: entry of %d bytes: %w", c.name, x.Name, len(k), kv.ErrKeyTooLarge)
			}
			if x.Unique {
				held, ok, err := b.Get(k)
				if err != nil {
					return err
				}
				if ok && !bytes.Equal(held, pk) {
					return &DuplicateError{Index: x.Name, Value: x.entryValue(k), Key: held}
				}
			}
			if err := b.Put(k, x.entryRecordValue(pk)); err != nil {
				return err
			}
		}
		return nil
	})
}

// migrate runs c.migrations[from:] on every record. Records whose primary
// key changes are written in a second phase, after every moved original is
// deleted, so the result does not depend on the order of the keys: only a
// collision in the final key set fails.
func (c *Collection[T]) migrate(b *kv.Bucket, from uint64) error {
	var keys [][]byte
	for kv, err := range b.Scan([]byte{recPrefix}, []byte{recPrefix + 1}) {
		if err != nil {
			return err
		}
		keys = append(keys, kv[0][1:])
	}
	type move struct{ pk, npk, data []byte }
	var moves []move
	for _, pk := range keys {
		data, ok, err := b.Get(recKey(pk))
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		for i := from; i < uint64(len(c.migrations)) && data != nil; i++ {
			if data, err = c.migrations[i](data); err != nil {
				return fmt.Errorf("table: %s: migration %d of record %q: %w", c.name, i+1, pk, err)
			}
		}
		if data == nil {
			if err := b.Delete(recKey(pk)); err != nil {
				return err
			}
			continue
		}
		v, err := c.decode(data)
		if err != nil {
			return err
		}
		npk := c.key(v)
		if len(npk) == 0 {
			return fmt.Errorf("table: %s: migrating record %q: %w", c.name, pk, ErrNoKey)
		}
		if len(npk)+1 > c.maxKey {
			return fmt.Errorf("table: %s: migrating record %q: %w", c.name, pk, kv.ErrKeyTooLarge)
		}
		if !bytes.Equal(npk, pk) {
			moves = append(moves, move{pk, bytes.Clone(npk), bytes.Clone(data)})
			continue
		}
		if err := b.Put(recKey(pk), data); err != nil {
			return err
		}
	}
	for _, m := range moves {
		if err := b.Delete(recKey(m.pk)); err != nil {
			return err
		}
	}
	for _, m := range moves {
		if _, taken, err := b.Get(recKey(m.npk)); err != nil {
			return err
		} else if taken {
			return fmt.Errorf("table: %s: migration moves record %q onto the key %q of another record", c.name, m.pk, m.npk)
		}
		if err := b.Put(recKey(m.npk), m.data); err != nil {
			return err
		}
	}
	return nil
}

// Check reports whether the stored records and index entries agree: every
// record decodes and is stored under its own key, every index entry it
// should have is there, and there are no others (entries of an index the
// schema does not declare count as others; on a DB that is not read-only New
// drops them or fails). Errors it finds wrap ErrInconsistent.
func (c *Collection[T]) Check(tx *kv.Tx) error {
	b, err := c.bucket(tx)
	if err != nil {
		return err
	}
	bad := func(format string, a ...any) error {
		return fmt.Errorf("table: %s: %s: %w", c.name, fmt.Sprintf(format, a...), ErrInconsistent)
	}
	want := make([]int, len(c.indexes))
	for kv, err := range b.Scan([]byte{recPrefix}, []byte{recPrefix + 1}) {
		if err != nil {
			return err
		}
		pk := kv[0][1:]
		v, err := c.decode(kv[1])
		if err != nil {
			return bad("record %q does not decode: %v", pk, err)
		}
		if !bytes.Equal(c.key(v), pk) {
			return bad("record %q is stored under the wrong key", pk)
		}
		for i, es := range c.entries(v, pk) {
			x := &c.indexes[i]
			for _, k := range es {
				val, ok, err := b.Get(k)
				if err != nil {
					return err
				}
				if !ok || !bytes.Equal(val, x.entryRecordValue(pk)) {
					return bad("index %q lacks the entry for record %q", x.Name, pk)
				}
			}
			want[i] += len(es)
		}
	}
	got := make([]int, len(c.indexes))
	byPrefix := map[string]int{}
	for i := range c.indexes {
		byPrefix[string(c.indexes[i].prefix)] = i
	}
	for kv, err := range b.Scan([]byte{idxPrefix}, []byte{idxPrefix + 1}) {
		if err != nil {
			return err
		}
		_, n := binary.Uvarint(kv[0][1:])
		if n <= 0 {
			return bad("malformed index entry %q", kv[0])
		}
		i, ok := byPrefix[string(kv[0][:1+n])]
		if !ok {
			return bad("entry %q of an index the schema does not have", kv[0])
		}
		got[i]++
	}
	for i := range c.indexes {
		if got[i] != want[i] {
			return bad("index %q has %d entries, the records give %d", c.indexes[i].Name, got[i], want[i])
		}
	}
	return nil
}
