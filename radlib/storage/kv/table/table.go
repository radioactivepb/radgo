package table

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"

	"git.radon.win/radon/radgo/radlib/storage/kv"
)

// Errors returned by collections, possibly wrapped; test with errors.Is.
var (
	// ErrDuplicate is matched by a *DuplicateError.
	ErrDuplicate = errors.New("table: duplicate value in a unique index")
	// ErrNoKey reports a record whose primary key is empty.
	ErrNoKey = errors.New("table: record has an empty primary key")
	// ErrUnknownIndex reports a Query or GetBy that names an index the
	// schema does not declare.
	ErrUnknownIndex = errors.New("table: unknown index")
	// ErrNewerSchema reports a collection last written by a newer version of
	// the program: by a schema with more migrations than this one, by one
	// with a unique index that this one does not declare as such, or by a
	// later version of this package that lays it out differently.
	ErrNewerSchema = errors.New("table: collection was written by a newer schema")
	// ErrAfter reports a Query.After that is not from a page of the same
	// index as it is now.
	ErrAfter = errors.New("table: page is no longer valid")
	// ErrInconsistent is wrapped by the errors of Check and of reads that
	// find an index entry without its record.
	ErrInconsistent = errors.New("table: index and records disagree")
)

// DuplicateError reports a Put that would give a unique index the same
// value for two records. It is found before anything is written, so the
// transaction is unchanged.
type DuplicateError struct {
	Index string // the unique index
	Value []byte // the value both records have
	Key   []byte // the primary key of the record that already has it
}

// Error returns the error message.
func (e *DuplicateError) Error() string {
	return fmt.Sprintf("table: duplicate value %q in unique index %q (held by key %q)", e.Value, e.Index, e.Key)
}

// Is reports whether target is ErrDuplicate.
func (e *DuplicateError) Is(target error) bool { return target == ErrDuplicate }

// Index declares a secondary index. Exactly one of Key and Keys is set.
// The functions must be pure: they see only the record, and give the same
// result for the same record every time.
type Index[T any] struct {
	// Name identifies the index in queries and in the file: 1 to 128
	// bytes. To change what an index holds, give it a new name: the old
	// index is dropped and the new one built when the collection opens.
	// A unique index is dropped, or made one that is not unique, only
	// together with a new migration (see New).
	Name string
	// Unique makes Put fail with a *DuplicateError when another record
	// already has the value.
	Unique bool
	// Key returns the record's value in the index, or nil to leave the
	// record out of it.
	Key func(v T) []byte
	// Keys returns any number of values (such as tags); the record is
	// found under each. Duplicates are ignored.
	Keys func(v T) [][]byte
}

// Migration upgrades one stored record by one schema version. It gets the
// record's bytes as the previous version stored them and returns the new
// bytes, or nil to drop the record.
type Migration func(data []byte) ([]byte, error)

// Schema describes a collection.
type Schema[T any] struct {
	// Name is the kv bucket that holds the collection: records, indexes
	// and the schema's own bookkeeping. Nothing else may use the bucket.
	Name string
	// Key returns the record's primary key. It must be pure and not empty.
	Key func(v T) []byte
	// Indexes are the secondary indexes.
	Indexes []Index[T]
	// Codec encodes records (default CBOR).
	Codec Codec[T]
	// Migrations upgrade stored records: the schema version is
	// len(Migrations), and a collection stored at version n is brought up
	// to date by running Migrations[n:] on each record, in order, when it
	// opens. Only append to this list. A migration may change a record's
	// primary key; opening fails if two records end up with the same key
	// (a record may take a key another record had before the migration).
	Migrations []Migration
}

// Collection is a typed view of a kv bucket with secondary indexes. Its
// methods work inside a transaction of the DB it was made for, so several
// collections and plain buckets change together in one commit. It is safe
// for concurrent use as far as the transactions given to it are.
type Collection[T any] struct {
	name    string
	key     func(T) []byte
	codec   Codec[T]
	indexes []index[T]
	byName  map[string]*index[T]
	maxKey  int

	migrations []Migration
}

type index[T any] struct {
	Index[T]
	prefix []byte // 'i' + uvarint(id)
}

// Keys inside the collection's bucket.
const (
	recPrefix = 'r' // 'r' + primary key -> encoded record
	idxPrefix = 'i' // 'i' + uvarint(id) + Tuple(value) [+ primary key]
	metaVer   = "mv"
	metaFmt   = "mf" // the layout's version; not written while it is the first
	metaNext  = "mn"
	metaIdx   = "mx" // + name -> uvarint(id) + flags
)

const maxIndexName = 128

// New opens the collection described by s in db, creating its bucket if
// needed. In one write transaction it runs pending Migrations, builds new
// indexes from the stored records, rebuilds any whose Unique flag changed
// and drops those the schema no longer declares; if a unique index cannot
// be built because two records share a value, nothing changes and New
// returns a *DuplicateError.
//
// A unique index that the schema does not declare as unique is not dropped,
// since an older version of the program would then let in records that the
// newer one's index refuses: New returns ErrNewerSchema. To give up a unique
// index, append a Migration, which may return every record as it is: all
// indexes are built anew after one, and older versions stay out.
//
// On a read-only DB the collection must already be up to date. Do not call
// New inside a write transaction of db: it waits for that one for ever.
func New[T any](db *kv.DB, s Schema[T]) (*Collection[T], error) {
	c, err := newCollection(s, db.Stats().PageSize/8)
	if err != nil {
		return nil, err
	}
	err = db.Update(c.open)
	if errors.Is(err, kv.ErrReadOnly) {
		err = db.View(c.verifyOpen)
	}
	if err != nil {
		return nil, err
	}
	return c, nil
}

func newCollection[T any](s Schema[T], maxKey int) (*Collection[T], error) {
	if s.Name == "" {
		return nil, errors.New("table: schema has no name")
	}
	if s.Key == nil {
		return nil, fmt.Errorf("table: schema %q has no Key function", s.Name)
	}
	c := &Collection[T]{name: s.Name, key: s.Key, codec: s.Codec, byName: map[string]*index[T]{}, maxKey: maxKey}
	if c.codec == nil {
		c.codec = CBOR[T]{}
	}
	c.indexes = make([]index[T], len(s.Indexes))
	for i, x := range s.Indexes {
		if x.Name == "" || len(x.Name) > maxIndexName {
			return nil, fmt.Errorf("table: %s: index name %q is empty or longer than %d bytes", s.Name, x.Name, maxIndexName)
		}
		if (x.Key == nil) == (x.Keys == nil) {
			return nil, fmt.Errorf("table: %s: index %q needs exactly one of Key and Keys", s.Name, x.Name)
		}
		if _, dup := c.byName[x.Name]; dup {
			return nil, fmt.Errorf("table: %s: index %q declared twice", s.Name, x.Name)
		}
		c.indexes[i].Index = x
		c.byName[x.Name] = &c.indexes[i]
	}
	c.migrations = append([]Migration(nil), s.Migrations...)
	return c, nil
}

// Name returns the collection's bucket name.
func (c *Collection[T]) Name() string { return c.name }

func (c *Collection[T]) bucket(tx *kv.Tx) (*kv.Bucket, error) {
	b, err := tx.Bucket(c.name)
	if err != nil {
		return nil, fmt.Errorf("table: %s: %w", c.name, err)
	}
	return b, nil
}

func recKey(pk []byte) []byte { return append([]byte{recPrefix}, pk...) }

// decode returns the record stored as data.
func (c *Collection[T]) decode(data []byte) (T, error) {
	var v T
	if err := c.codec.Unmarshal(data, &v); err != nil {
		var zero T
		return zero, fmt.Errorf("table: %s: decoding a record: %w", c.name, err)
	}
	return v, nil
}

// entries returns the index entries of record v, whose primary key is pk,
// for each index in turn.
func (c *Collection[T]) entries(v T, pk []byte) [][][]byte {
	out := make([][][]byte, len(c.indexes))
	for i := range c.indexes {
		out[i] = c.indexes[i].entries(v, pk)
	}
	return out
}

func (x *index[T]) entries(v T, pk []byte) [][]byte {
	var vals [][]byte
	if x.Key != nil {
		if k := x.Key(v); k != nil {
			vals = [][]byte{k}
		}
	} else {
		vals = x.Keys(v)
	}
	var out [][]byte
	seen := map[string]bool{}
	for _, val := range vals {
		if val == nil || seen[string(val)] {
			continue
		}
		seen[string(val)] = true
		out = append(out, x.entryKey(val, pk))
	}
	return out
}

func (x *index[T]) entryKey(val, pk []byte) []byte {
	k := append(append([]byte(nil), x.prefix...), Tuple(val)...)
	if !x.Unique {
		k = append(k, pk...)
	}
	return k
}

// entryPK returns the primary key an index entry points to.
func (x *index[T]) entryPK(k, v []byte) ([]byte, bool) {
	if x.Unique {
		return v, len(v) > 0
	}
	rest, ok := splitEscaped(k[len(x.prefix):])
	return rest, ok && len(rest) > 0
}

// entryValue returns the index value an entry holds.
func (x *index[T]) entryValue(k []byte) []byte {
	b := k[len(x.prefix):]
	var out []byte
	for i := 0; i < len(b); i++ {
		if b[i] == 0 {
			if i+1 < len(b) && b[i+1] == 0xFF {
				out = append(out, 0)
				i++
				continue
			}
			break
		}
		out = append(out, b[i])
	}
	return out
}

func (x *index[T]) entryRecordValue(pk []byte) []byte {
	if x.Unique {
		return pk
	}
	return nil
}

// Get returns the record with primary key key.
func (c *Collection[T]) Get(tx *kv.Tx, key []byte) (T, bool, error) {
	var zero T
	b, err := c.bucket(tx)
	if err != nil {
		return zero, false, err
	}
	return c.get(b, key)
}

func (c *Collection[T]) get(b *kv.Bucket, key []byte) (T, bool, error) {
	var zero T
	if len(key) == 0 {
		return zero, false, nil
	}
	data, ok, err := b.Get(recKey(key))
	if err != nil || !ok {
		return zero, false, err
	}
	v, err := c.decode(data)
	return v, err == nil, err
}

// GetBy returns the record whose value in the unique index named index is
// value. For an index that is not unique it returns the first record with
// that value, in primary key order.
func (c *Collection[T]) GetBy(tx *kv.Tx, index string, value []byte) (T, bool, error) {
	var zero T
	x, ok := c.byName[index]
	if !ok {
		return zero, false, fmt.Errorf("%w %q in %s", ErrUnknownIndex, index, c.name)
	}
	b, err := c.bucket(tx)
	if err != nil {
		return zero, false, err
	}
	lo := append(append([]byte(nil), x.prefix...), Tuple(value)...)
	var out T
	found := false
	err = c.scan(b, x, lo, successor(lo), false, func(_ []byte, v T) bool {
		out, found = v, true
		return false
	})
	if err != nil || !found {
		return zero, false, err
	}
	return out, true, nil
}

// Put stores v under its primary key, replacing any record there, and
// updates every index in the same transaction. A *DuplicateError and the
// other errors found before writing (an empty or too long key, an encoding
// error) leave the transaction unchanged; any other error may leave it
// part-way, so roll it back (DB.Update does when fn returns the error).
// Put fails if the record it would replace no longer decodes (see "Records
// that no longer decode" in the package documentation).
func (c *Collection[T]) Put(tx *kv.Tx, v T) error {
	b, err := c.bucket(tx)
	if err != nil {
		return err
	}
	data, err := c.codec.Marshal(v)
	if err != nil {
		return fmt.Errorf("table: %s: encoding a record: %w", c.name, err)
	}
	// Index the record as it will be read back, so that a later Put or
	// Delete, which sees only the decoded record, removes exactly these
	// entries even if the codec does not round-trip every field.
	nv, err := c.decode(data)
	if err != nil {
		return err
	}
	pk := c.key(nv)
	if len(pk) == 0 {
		return ErrNoKey
	}
	if len(pk)+1 > c.maxKey {
		return fmt.Errorf("table: %s: primary key of %d bytes: %w", c.name, len(pk), kv.ErrKeyTooLarge)
	}
	if !bytes.Equal(pk, c.key(v)) {
		return fmt.Errorf("table: %s: the primary key changes when the record is encoded and decoded", c.name)
	}
	return c.put(b, pk, data, nv)
}

func (c *Collection[T]) put(b *kv.Bucket, pk, data []byte, nv T) error {
	var oldE [][][]byte
	old, had, err := c.get(b, pk)
	if err != nil {
		return err
	}
	if had {
		oldE = c.entries(old, pk)
	}
	newE := c.entries(nv, pk)
	type change struct{ del, add [][]byte }
	changes := make([]change, len(c.indexes))
	for i := range c.indexes {
		x := &c.indexes[i]
		var o [][]byte
		if had {
			o = oldE[i]
		}
		in := func(set [][]byte, k []byte) bool {
			for _, s := range set {
				if bytes.Equal(s, k) {
					return true
				}
			}
			return false
		}
		for _, k := range o {
			if !in(newE[i], k) {
				changes[i].del = append(changes[i].del, k)
			}
		}
		for _, k := range newE[i] {
			if in(o, k) {
				continue
			}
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
			changes[i].add = append(changes[i].add, k)
		}
	}
	for i, ch := range changes {
		for _, k := range ch.del {
			if err := b.Delete(k); err != nil {
				return err
			}
		}
		for _, k := range ch.add {
			if err := b.Put(k, c.indexes[i].entryRecordValue(pk)); err != nil {
				return err
			}
		}
	}
	return b.Put(recKey(pk), data)
}

// Delete removes the record with primary key key and its index entries. It
// is not an error if there is none. Delete fails if the record no longer
// decodes, as its entries are not known then (see "Records that no longer
// decode" in the package documentation).
func (c *Collection[T]) Delete(tx *kv.Tx, key []byte) error {
	b, err := c.bucket(tx)
	if err != nil {
		return err
	}
	if !tx.Writable() {
		return kv.ErrReadOnly
	}
	return c.del(b, key)
}

func (c *Collection[T]) del(b *kv.Bucket, key []byte) error {
	old, had, err := c.get(b, key)
	if err != nil || !had {
		return err
	}
	for _, es := range c.entries(old, key) {
		for _, k := range es {
			if err := b.Delete(k); err != nil {
				return err
			}
		}
	}
	return b.Delete(recKey(key))
}

// NextSequence returns the collection's next auto-increment number (see
// kv.Bucket.NextSequence), for making primary keys with Uint64.
func (c *Collection[T]) NextSequence(tx *kv.Tx) (uint64, error) {
	b, err := c.bucket(tx)
	if err != nil {
		return 0, err
	}
	return b.NextSequence()
}

func putUvarint(v uint64) []byte { return binary.AppendUvarint(nil, v) }
