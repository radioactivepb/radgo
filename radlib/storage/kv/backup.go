package kv

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
)

// Size returns the size in bytes of the database as the transaction sees
// it: the number of bytes WriteTo writes.
func (tx *Tx) Size() int64 { return int64(tx.m.high) * int64(tx.ps()) }

// WriteTo writes a copy of the database as the transaction sees it to w: a
// complete database file of Size bytes that Open accepts. Other
// transactions, writes included, go on while it runs. Pages that are free
// in the transaction's snapshot are written as zeros, so deleted data is
// not copied; every other page is checked against its checksum and a
// damaged one stops the copy with a CorruptError. In a write transaction
// it writes the database as it was when the transaction began, without the
// transaction's own changes.
func (tx *Tx) WriteTo(w io.Writer) (int64, error) {
	if err := tx.check(); err != nil {
		return 0, err
	}
	db, ps, m := tx.db, tx.ps(), tx.m
	free, err := tx.snapshotFree()
	if err != nil {
		return 0, err
	}
	metas := make([]byte, 2*ps)
	copy(metas[int(m.txid%2)*ps:], m.encode(ps))
	total, err := w.Write(metas)
	written := int64(total)
	if err != nil {
		return written, err
	}
	const batch = 64
	buf := make([]byte, batch*ps)
	for id := pgid(2); id < m.high; {
		cnt := min(batch, int(m.high-id))
		chunk := buf[:cnt*ps]
		n, err := db.f.ReadAt(chunk, int64(id)*int64(ps))
		if err != nil && db.closed.Load() {
			return written, ErrClosed
		}
		if n < len(chunk) {
			if err == nil || err == io.EOF {
				return written, corruptf("page %d is cut off by the end of the file", id+pgid(n/ps))
			}
			return written, err
		}
		for i := 0; i < cnt; i++ {
			pg := chunk[i*ps : (i+1)*ps]
			if free[id+pgid(i)] {
				clear(pg)
			} else if !sealed(pg) {
				return written, corruptf("page %d fails its checksum", id+pgid(i))
			}
		}
		n, err = w.Write(chunk)
		written += int64(n)
		if err != nil {
			return written, err
		}
		id += pgid(cnt)
	}
	return written, nil
}

// snapshotFree reads the free list the transaction's meta page names. A
// commit keeps those pages, like every page of a snapshot, from being
// reused while the transaction is open.
func (tx *Tx) snapshotFree() (map[pgid]bool, error) {
	m := tx.m
	free := map[pgid]bool{}
	id := m.freeStart
	for i := uint64(0); i < m.freePages; i++ {
		raw, err := tx.db.readPage(id, m.high)
		if err != nil {
			return nil, err
		}
		if raw[4] != ptFreelist {
			return nil, corruptf("page %d is not a free list page", id)
		}
		cnt := int(binary.LittleEndian.Uint16(raw[6:]))
		if hdrSize+8*cnt > len(raw) {
			return nil, corruptf("free list page %d overflows", id)
		}
		for j := 0; j < cnt; j++ {
			p := pgid(binary.LittleEndian.Uint64(raw[hdrSize+8*j:]))
			if p < 2 || p >= m.high {
				return nil, corruptf("free list names page %d", p)
			}
			free[p] = true
		}
		id = pgid(binary.LittleEndian.Uint64(raw[8:]))
	}
	return free, nil
}

// Backup writes a consistent copy of the database to the file at path,
// replacing it if it exists, while other transactions go on. It runs in a
// read transaction (see Tx.WriteTo), writes to a temporary file in the same
// directory, syncs it and renames it over path, so a crash leaves either
// the old file at path or the complete copy, never part of one. The copy
// is synced even when the DB was opened with NoSync. The file is created
// with mode 0600, as Open creates a database; an existing file at path is
// replaced, not rewritten, so its mode is not kept.
func (db *DB) Backup(path string) error {
	if err := db.notSelf(path); err != nil {
		return err
	}
	return db.View(func(tx *Tx) error {
		return writeAtomic(path, func(f *os.File) error {
			_, err := tx.WriteTo(f)
			return err
		})
	})
}

// CompactTo writes a compacted copy of the database to the file at path,
// replacing it if it exists: the same buckets, keys, values and bucket
// sequences in a new file with no free pages and with full tree pages, so
// it is no bigger, and after many deletes much smaller, than the database.
// Like Backup it runs in a read transaction, so writes go on but are not in
// the copy, and it writes through a temporary file renamed over path.
//
// The database file never shrinks on its own. To reclaim its free space,
// stop writing, call CompactTo, Close the DB, rename the copy over the
// database file and Open it again.
func (db *DB) CompactTo(path string) error {
	if err := db.notSelf(path); err != nil {
		return err
	}
	return db.View(func(tx *Tx) error {
		return writeAtomic(path, tx.compact)
	})
}

var errSelf = errors.New("kv: the target is the database file itself")

// notSelf refuses a target that is the open database file.
func (db *DB) notSelf(path string) error {
	lf, ok := db.closer.(lockedFile)
	if !ok {
		return nil
	}
	a, err := os.Stat(path)
	if err != nil {
		return nil // a new file, or one the write will report on
	}
	b, err := lf.f.Stat()
	if err == nil && os.SameFile(a, b) {
		return errSelf
	}
	return nil
}

// writeAtomic creates a temporary file next to path, fills it, syncs it and
// renames it over path. On any error the temporary file is removed.
func writeAtomic(path string, fill func(*os.File) error) (err error) {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			f.Close()
			os.Remove(f.Name())
		}
	}()
	if err = fill(f); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Rename(f.Name(), path); err != nil {
		os.Remove(f.Name())
		return err
	}
	syncDir(dir)
	return nil
}

// compactor writes a new database file page by page, in page order.
type compactor struct {
	w    *bufio.Writer
	ps   int
	next pgid
}

func (c *compactor) page(buf []byte) (pgid, error) {
	id := c.next
	c.next++
	_, err := c.w.Write(buf)
	return id, err
}

// value stores v inline or as an overflow chain written now.
func (c *compactor) value(v []byte) (val, error) {
	if len(v) <= c.ps/4 {
		return val{data: v}, nil
	}
	chunk := c.ps - hdrSize
	first := c.next
	buf := make([]byte, c.ps)
	for off := 0; off < len(v); off += chunk {
		clear(buf)
		end := min(off+chunk, len(v))
		buf[4] = ptOverflow
		binary.LittleEndian.PutUint16(buf[6:], uint16(end-off))
		if end < len(v) {
			binary.LittleEndian.PutUint64(buf[8:], uint64(c.next+1))
		}
		copy(buf[hdrSize:], v[off:end])
		seal(buf)
		if _, err := c.page(buf); err != nil {
			return val{}, err
		}
	}
	return val{ovf: first, n: uint64(len(v))}, nil
}

// builder makes a B+tree bottom up from keys added in order, filling each
// page before starting the next. levels[0] is the leaf being filled,
// levels[i] the branch above it.
type builder struct {
	c      *compactor
	levels []*node
}

func (t *builder) add(level int, key []byte, v val, kid pgid) error {
	if level == len(t.levels) {
		t.levels = append(t.levels, &node{leaf: level == 0})
	}
	n := t.levels[level]
	n.keys = append(n.keys, key)
	if n.leaf {
		n.vals = append(n.vals, v)
	} else {
		n.kids = append(n.kids, kid)
	}
	if n.size() <= t.c.ps || len(n.keys) < 2 {
		return nil
	}
	// The page is over full: write it without the new cell, which starts
	// the next page.
	last := len(n.keys) - 1
	next := &node{leaf: n.leaf, keys: [][]byte{n.keys[last]}}
	n.keys = n.keys[:last]
	if n.leaf {
		next.vals = []val{n.vals[last]}
		n.vals = n.vals[:last]
	} else {
		next.kids = []pgid{n.kids[last]}
		n.kids = n.kids[:last]
	}
	if err := t.flush(level); err != nil {
		return err
	}
	t.levels[level] = next
	return nil
}

// write encodes the node at level and returns its page.
func (t *builder) write(level int) (pgid, error) {
	n := t.levels[level]
	buf, ok := n.encode(t.c.ps)
	if !ok {
		return 0, errors.New("kv: compact: a page does not fit")
	}
	return t.c.page(buf)
}

// flush writes the node at level and adds it to its parent.
func (t *builder) flush(level int) error {
	id, err := t.write(level)
	if err != nil {
		return err
	}
	return t.add(level+1, t.levels[level].keys[0], val{}, id)
}

// finish writes what is left and returns the root, 0 for an empty tree.
func (t *builder) finish() (pgid, error) {
	if len(t.levels) == 0 {
		return 0, nil
	}
	for level := 0; ; level++ {
		if level == len(t.levels)-1 {
			return t.write(level)
		}
		if err := t.flush(level); err != nil {
			return 0, err
		}
	}
}

// compact writes the transaction's snapshot to f as a new, compact file.
func (tx *Tx) compact(f *os.File) error {
	ps := tx.ps()
	c := &compactor{w: bufio.NewWriterSize(f, 64*ps), ps: ps}
	if _, err := c.w.Write(make([]byte, 2*ps)); err != nil { // the meta pages
		return err
	}
	c.next = 2

	type entry struct {
		name []byte
		root pgid
		seq  uint64
	}
	var buckets []entry
	cur := &Cursor{tx: tx, root: tx.catalog}
	for k, v, ok, err := cur.First(); ok || err != nil; k, v, ok, err = cur.Next() {
		if err != nil {
			return err
		}
		root, seq, err := decodeCatalog(string(k), v)
		if err != nil {
			return err
		}
		buckets = append(buckets, entry{k, root, seq})
	}
	for i, e := range buckets {
		t := &builder{c: c}
		bc := (&Bucket{tx: tx, name: string(e.name), root: e.root}).Cursor()
		for k, v, ok, err := bc.First(); ok || err != nil; k, v, ok, err = bc.Next() {
			if err != nil {
				return err
			}
			cv, err := c.value(v)
			if err != nil {
				return err
			}
			if err := t.add(0, k, cv, 0); err != nil {
				return err
			}
		}
		root, err := t.finish()
		if err != nil {
			return err
		}
		buckets[i].root = root
	}
	cat := &builder{c: c}
	for _, e := range buckets {
		if err := cat.add(0, e.name, val{data: encodeCatalog(e.root, e.seq)}, 0); err != nil {
			return err
		}
	}
	catalog, err := cat.finish()
	if err != nil {
		return err
	}
	if err := c.w.Flush(); err != nil {
		return err
	}
	m := meta{pageSize: ps, txid: tx.m.txid, catalog: catalog, high: c.next}
	_, err = f.WriteAt(m.encode(ps), int64(m.txid%2)*int64(ps))
	return err
}
