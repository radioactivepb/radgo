package filesync

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"

	"crypto/sha256"

	"git.radon.win/radon/radgo/radlib/storage/kv"
)

type digest = [sha256.Size]byte

// record is what both sides had at a path after the last sync.
type record struct {
	kind kind // kindFile or kindDir
	hash digest
	side [2]stamp
}

// aside is a journal entry: a file or folder that is about to be moved
// from path to held, in the same folder. It is written before the move and
// removed when held is gone again.
type aside struct {
	side Side
	held string
	path string
	kind kind
	hash digest // for a file that is replaced or deleted, its content at the last sync
}

// moved is a file that the user moved on the other side. The sync copies it
// to its new place on side and then deletes it at the old one. It is written
// before the first of that, so that a sync that takes over from one that was
// interrupted knows why the file at from goes.
type moved struct {
	side     Side
	from, to string
	size     int64
	hash     digest
}

func (m moved) key() []byte {
	return pathKey(m.side.String(), m.from+"\x00"+m.to+"\x00"+string(m.hash[:]))
}

// kept is an old version in the folder of old versions.
type kept struct {
	side        Side
	path        string
	size, mtime int64
	when        int64 // Unix nanoseconds, our clock
	hash        digest
	born        int64 // passed.total at that time, or unborn
}

// unborn is for an old version from a time when passed was not counted.
const unborn = -1

const stateVersion = 1

// stateOptions is nil except in tests that need no durable state file.
var stateOptions *kv.Options

var (
	bucketMeta  = "meta"
	bucketFiles = "files"
	bucketAside = "aside"
	bucketKept  = "kept"
	bucketMoved = "moved"
)

// state is the state file.
type state struct {
	db   *kv.DB
	pair string // 12 hex digits, in the names of our temporary files
}

func openState(path, a, b string) (*state, error) {
	db, err := kv.Open(path, stateOptions)
	if err != nil {
		var c *kv.CorruptError
		if errors.As(err, &c) {
			return nil, fmt.Errorf("%w: %w", ErrState, err)
		}
		return nil, fmt.Errorf("filesync: state file: %w", err)
	}
	s := &state{db: db}
	err = db.Update(func(tx *kv.Tx) error {
		m, err := tx.CreateBucketIfNotExists(bucketMeta)
		if err != nil {
			return err
		}
		if _, err := tx.CreateBucketIfNotExists(bucketMoved); err != nil {
			return err
		}
		v, ok, err := m.Get([]byte("pair"))
		if err != nil {
			return err
		}
		if !ok {
			var id [6]byte
			rand.Read(id[:])
			s.pair = hex.EncodeToString(id[:])
			var e enc
			e.uint(stateVersion)
			e.str(s.pair)
			e.str(a)
			e.str(b)
			for _, n := range []string{bucketFiles, bucketAside, bucketKept} {
				if _, err := tx.CreateBucketIfNotExists(n); err != nil {
					return err
				}
			}
			return m.Put([]byte("pair"), e.b)
		}
		d := dec{b: v}
		ver := d.uint()
		s.pair = d.str()
		ida, idb := d.str(), d.str()
		if ver > stateVersion {
			return fmt.Errorf("filesync: the state file is from a newer version")
		}
		if d.bad || len(s.pair) != 12 {
			return ErrState
		}
		if ida != a || idb != b {
			return fmt.Errorf("%w: %s and %s", ErrOtherPair, ida, idb)
		}
		return nil
	})
	if err != nil {
		db.Close()
		return nil, stateErr(err)
	}
	return s, nil
}

func stateErr(err error) error {
	var c *kv.CorruptError
	if errors.As(err, &c) || errors.Is(err, kv.ErrBucketNotFound) {
		return fmt.Errorf("%w: %w", ErrState, err)
	}
	return err
}

func (s *state) close() error { return s.db.Close() }

func (s *state) scan(tx *kv.Tx, bucket string, fn func(k []byte, d *dec)) error {
	b, err := tx.Bucket(bucket)
	if err != nil {
		return err
	}
	for e, err := range b.Scan(nil, nil) {
		if err != nil {
			return err
		}
		d := dec{b: e[1]}
		fn(e[0], &d)
		if d.bad {
			return ErrState
		}
	}
	return nil
}

// load reads the records, the journal, and the moves that were not finished.
func (s *state) load() (files map[string]*record, journal []aside, moves []moved, err error) {
	files = make(map[string]*record)
	err = s.db.View(func(tx *kv.Tx) error {
		err := s.scan(tx, bucketFiles, func(k []byte, d *dec) {
			p, r := d.record()
			files[p] = r
		})
		if err != nil {
			return err
		}
		err = s.scan(tx, bucketAside, func(k []byte, d *dec) {
			a := aside{side: Side(d.uint() & 1), held: d.str(), path: d.str(), kind: kind(d.uint())}
			d.hash(&a.hash)
			journal = append(journal, a)
		})
		if err != nil {
			return err
		}
		return s.scan(tx, bucketMoved, func(k []byte, d *dec) {
			m := moved{side: Side(d.uint() & 1), from: d.str(), to: d.str(), size: d.int()}
			d.hash(&m.hash)
			moves = append(moves, m)
		})
	})
	return files, journal, moves, stateErr(err)
}

// record decodes a record and its path.
func (d *dec) record() (string, *record) {
	r := &record{}
	p := d.str()
	r.kind = kind(d.uint())
	if r.kind != kindFile && r.kind != kindDir || p == "" {
		d.bad = true
	}
	if r.kind == kindFile {
		d.hash(&r.hash)
		for i := range r.side {
			st := &r.side[i]
			st.size, st.mtime, st.ctime, st.id, st.seen, st.unsure = d.int(), d.int(), d.int(), d.uint(), d.int(), d.uint() != 0
		}
	}
	return p, r
}

// get returns the record of the path, or nil if there is none.
func (s *state) get(p string) (r *record, err error) {
	err = s.db.View(func(tx *kv.Tx) error {
		b, err := tx.Bucket(bucketFiles)
		if err != nil {
			return err
		}
		v, ok, err := b.Get(pathKey("", p))
		if err != nil || !ok {
			return err
		}
		d := &dec{b: v}
		if _, r = d.record(); d.bad {
			return ErrState
		}
		return nil
	})
	return r, stateErr(err)
}

// has reports whether there is a record of the path.
func (s *state) has(p string) (ok bool, err error) {
	err = s.db.View(func(tx *kv.Tx) error {
		b, err := tx.Bucket(bucketFiles)
		if err == nil {
			_, ok, err = b.Get(pathKey("", p))
		}
		return err
	})
	return ok, stateErr(err)
}

// loadMarks reads which markers the folders should have.
func (s *state) loadMarks() (m [2]mark, err error) {
	for i := range m {
		if err := s.meta("mark"+Side(i).String(), func(d *dec) { m[i] = mark{cur: d.str(), next: d.str()} }); err != nil {
			return m, err
		}
	}
	return m, nil
}

// loadPassed reads the time that went by from sync to sync.
func (s *state) loadPassed() (c passed, err error) {
	err = s.meta("clock", func(d *dec) { c = passed{total: d.int(), last: d.int(), back: d.int(), counted: d.int()} })
	return c, err
}

// meta reads one value of the bucket "meta", if it is there.
func (s *state) meta(key string, fn func(d *dec)) error {
	return stateErr(s.db.View(func(tx *kv.Tx) error {
		b, err := tx.Bucket(bucketMeta)
		if err != nil {
			return err
		}
		v, ok, err := b.Get([]byte(key))
		if err != nil || !ok {
			return err
		}
		d := &dec{b: v}
		if fn(d); d.bad {
			return ErrState
		}
		return nil
	}))
}

// loadKept reads the list of old versions.
func (s *state) loadKept() (old []kept, err error) {
	err = s.db.View(func(tx *kv.Tx) error { return s.scanKept(tx, &old) })
	return old, stateErr(err)
}

func (s *state) scanKept(tx *kv.Tx, old *[]kept) error {
	return s.scan(tx, bucketKept, func(k []byte, d *dec) {
		o := kept{side: Side(d.uint() & 1), path: d.str(), size: d.int(), mtime: d.int(), when: d.int()}
		d.hash(&o.hash)
		o.born = unborn
		if len(d.b) > 0 {
			o.born = d.int()
		}
		*old = append(*old, o)
	})
}

// batch is a set of changes to the state that are written together.
type batch struct {
	files   map[string]*record // nil: forget the path
	addHeld []aside
	delHeld []aside
	addKept []kept
	delKept []kept
	// delMoved goes first.
	delMoved []moved
	addMoved []moved
	marks    marks
	clock    *passed // nil: no change
}

func (b *batch) empty() bool {
	return len(b.files) == 0 && len(b.addHeld) == 0 && len(b.delHeld) == 0 && len(b.addKept) == 0 && len(b.delKept) == 0 &&
		len(b.delMoved) == 0 && len(b.addMoved) == 0 && b.marks == marks{} && b.clock == nil
}

// pathKey is the key of a path: the path, or its hash when that is too long
// for a key. The path is in the value too.
func pathKey(prefix, p string) []byte {
	if len(p) <= 400 {
		return []byte(prefix + "p" + p)
	}
	h := sha256.Sum256([]byte(p))
	return append([]byte(prefix+"h"), h[:]...)
}

func (s *state) write(b *batch) error {
	if b.empty() {
		return nil
	}
	return stateErr(s.db.Update(func(tx *kv.Tx) error {
		files, err := tx.Bucket(bucketFiles)
		if err != nil {
			return err
		}
		held, err := tx.Bucket(bucketAside)
		if err != nil {
			return err
		}
		old, err := tx.Bucket(bucketKept)
		if err != nil {
			return err
		}
		moves, err := tx.Bucket(bucketMoved)
		if err != nil {
			return err
		}
		meta, err := tx.Bucket(bucketMeta)
		if err != nil {
			return err
		}
		for i, m := range b.marks {
			if m != nil {
				var e enc
				e.str(m.cur)
				e.str(m.next)
				if err := meta.Put([]byte("mark"+Side(i).String()), e.b); err != nil {
					return err
				}
			}
		}
		if c := b.clock; c != nil {
			var e enc
			e.int(c.total)
			e.int(c.last)
			e.int(c.back)
			e.int(c.counted)
			if err := meta.Put([]byte("clock"), e.b); err != nil {
				return err
			}
		}
		for _, m := range b.delMoved {
			if err := moves.Delete(m.key()); err != nil {
				return err
			}
			// 0.4 had no hash in the key, so this may be about another file.
			old := pathKey(m.side.String(), m.from+"\x00"+m.to)
			if v, ok, err := moves.Get(old); err != nil {
				return err
			} else if ok && bytes.HasSuffix(v, m.hash[:]) {
				if err := moves.Delete(old); err != nil {
					return err
				}
			}
		}
		for _, m := range b.addMoved {
			var e enc
			e.uint(uint64(m.side))
			e.str(m.from)
			e.str(m.to)
			e.int(m.size)
			e.b = append(e.b, m.hash[:]...)
			if err := moves.Put(m.key(), e.b); err != nil {
				return err
			}
		}
		for p, r := range b.files {
			if r == nil {
				if err := files.Delete(pathKey("", p)); err != nil {
					return err
				}
				continue
			}
			var e enc
			e.str(p)
			e.uint(uint64(r.kind))
			if r.kind == kindFile {
				e.b = append(e.b, r.hash[:]...)
				for _, st := range r.side {
					e.int(st.size)
					e.int(st.mtime)
					e.int(st.ctime)
					e.uint(st.id)
					e.int(st.seen)
					if st.unsure {
						e.uint(1)
					} else {
						e.uint(0)
					}
				}
			}
			if err := files.Put(pathKey("", p), e.b); err != nil {
				return err
			}
		}
		for _, a := range b.addHeld {
			var e enc
			e.uint(uint64(a.side))
			e.str(a.held)
			e.str(a.path)
			e.uint(uint64(a.kind))
			e.b = append(e.b, a.hash[:]...)
			if err := held.Put(pathKey(a.side.String(), a.held), e.b); err != nil {
				return err
			}
		}
		for _, a := range b.delHeld {
			if err := held.Delete(pathKey(a.side.String(), a.held)); err != nil {
				return err
			}
		}
		for _, k := range b.addKept {
			var e enc
			e.uint(uint64(k.side))
			e.str(k.path)
			e.int(k.size)
			e.int(k.mtime)
			e.int(k.when)
			e.b = append(e.b, k.hash[:]...)
			e.int(k.born)
			if err := old.Put(pathKey(k.side.String(), k.path), e.b); err != nil {
				return err
			}
		}
		for _, k := range b.delKept {
			if err := old.Delete(pathKey(k.side.String(), k.path)); err != nil {
				return err
			}
		}
		return nil
	}))
}

// enc and dec write and read the values of the state file.
type enc struct{ b []byte }

func (e *enc) uint(v uint64) { e.b = binary.AppendUvarint(e.b, v) }
func (e *enc) int(v int64)   { e.b = binary.AppendVarint(e.b, v) }
func (e *enc) str(s string)  { e.uint(uint64(len(s))); e.b = append(e.b, s...) }

type dec struct {
	b   []byte
	bad bool
}

func (d *dec) uint() uint64 {
	v, n := binary.Uvarint(d.b)
	if n <= 0 {
		d.bad, d.b = true, nil
		return 0
	}
	d.b = d.b[n:]
	return v
}

func (d *dec) int() int64 {
	v, n := binary.Varint(d.b)
	if n <= 0 {
		d.bad, d.b = true, nil
		return 0
	}
	d.b = d.b[n:]
	return v
}

func (d *dec) str() string {
	n := d.uint()
	if n > uint64(len(d.b)) {
		d.bad, d.b = true, nil
		return ""
	}
	s := string(d.b[:n])
	d.b = d.b[n:]
	return s
}

func (d *dec) hash(h *digest) {
	if len(d.b) < len(h) {
		d.bad, d.b = true, nil
		return
	}
	copy(h[:], d.b)
	d.b = d.b[len(h):]
}
