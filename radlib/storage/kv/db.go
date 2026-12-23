package kv

import (
	"container/list"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"
)

// file is what the database needs from its storage; tests replace it to
// inject crashes.
type file interface {
	io.ReaderAt
	io.WriterAt
	Sync() error
	Truncate(size int64) error
	Close() error
}

// Options configure Open.
type Options struct {
	// PageSize is used when the file is created: a power of two from 512 to
	// 65536 (default 4096). An existing file keeps its own.
	PageSize int
	// ReadOnly opens the file for reading with a shared lock.
	ReadOnly bool
	// NoSync skips fsync. A crash can then lose or corrupt the database;
	// use it for caches and tests only.
	NoSync bool
	// CachePages is the number of decoded pages kept in memory (default 1024).
	CachePages int
}

const (
	magic       = "RADKV\x00\x00\x01"
	version     = 1
	metaLen     = 60
	maxBucket   = 255
	defaultPage = 4096
)

type meta struct {
	pageSize  int
	txid      uint64
	catalog   pgid   // root of the bucket catalog tree
	freeStart pgid   // first page of the free list chain
	freePages uint64 // pages in the chain
	high      pgid   // pages in use: ids below this exist
}

func (m *meta) encode(ps int) []byte {
	b := make([]byte, ps)
	copy(b, magic)
	binary.LittleEndian.PutUint32(b[8:], version)
	binary.LittleEndian.PutUint32(b[12:], uint32(m.pageSize))
	binary.LittleEndian.PutUint64(b[16:], m.txid)
	binary.LittleEndian.PutUint64(b[24:], uint64(m.catalog))
	binary.LittleEndian.PutUint64(b[32:], uint64(m.freeStart))
	binary.LittleEndian.PutUint64(b[40:], m.freePages)
	binary.LittleEndian.PutUint64(b[48:], uint64(m.high))
	binary.LittleEndian.PutUint32(b[56:], crc32.Checksum(b[:56], castagnoli))
	return b
}

func decodeMeta(b []byte) (meta, bool) {
	var m meta
	if len(b) < metaLen || string(b[:8]) != magic ||
		binary.LittleEndian.Uint32(b[56:]) != crc32.Checksum(b[:56], castagnoli) ||
		binary.LittleEndian.Uint32(b[8:]) != version {
		return m, false
	}
	m.pageSize = int(binary.LittleEndian.Uint32(b[12:]))
	m.txid = binary.LittleEndian.Uint64(b[16:])
	m.catalog = pgid(binary.LittleEndian.Uint64(b[24:]))
	m.freeStart = pgid(binary.LittleEndian.Uint64(b[32:]))
	m.freePages = binary.LittleEndian.Uint64(b[40:])
	m.high = pgid(binary.LittleEndian.Uint64(b[48:]))
	ok := validPageSize(m.pageSize) &&
		m.high >= 2 && m.high < 1<<40 && m.freePages < uint64(m.high) &&
		(m.freePages == 0 || (m.freeStart >= 2 && m.freeStart < m.high)) &&
		(m.catalog == 0 || (m.catalog >= 2 && m.catalog < m.high))
	return m, ok
}

// DB is an open database. It is safe for concurrent use: any number of
// read transactions and one write transaction run at the same time, and each
// read transaction sees the database as of its start.
type DB struct {
	f        file
	closer   io.Closer // unlocks and closes an os file
	ps       int
	readOnly bool
	noSync   bool

	writer sync.Mutex // held by the write transaction

	// closed is set by Close. It is atomic so that transactions can check
	// it without taking mu; it is only set with mu held.
	closed atomic.Bool

	// reading is held for reading around each read of the file by a read
	// transaction, and for writing by Close while it closes the file, so
	// that no read is in flight then: on Windows, Go 1.26's os.File.Close
	// can wait forever for a ReadAt that raced with it (internal/poll's
	// readWriteLock keeps a reference when the file is closed between its
	// two locks; Go 1.27 fixes it).
	reading sync.RWMutex

	mu      sync.Mutex
	m       meta              // the last committed meta
	readers map[uint64]int    // snapshot txid -> open read transactions
	free    []pgid            // pages free for reuse, ascending
	flPages []pgid            // the pages holding the persisted free list
	pending map[uint64][]pgid // pages freed by a transaction, not yet reusable
	// flOld holds the pages of replaced free lists, by the snapshot whose
	// list they were. Only a reader of exactly that snapshot (WriteTo)
	// reads them, so they do not wait for older readers as pending pages
	// do. If they did, every commit made beside a long read would add a
	// whole copy of the list to the list, and the file would grow
	// exponentially (radgo #83). A reader of that very snapshot does hold
	// its list, so many readers of different snapshots at once still make
	// the list grow.
	flOld  map[uint64][]pgid
	failed error // set when a commit failed at or after its meta write

	cmu   sync.Mutex
	cache map[pgid]*list.Element
	lru   *list.List
	ccap  int
}

type centry struct {
	id pgid
	n  *node
}

// Open opens or creates the database at path. A file that a crash left
// while it was being created is created again: an empty one, or one of at
// most two pages that holds only the start of a new database, or nothing
// but zero bytes. Any other file that is not a database is left as it is,
// and Open returns a *CorruptError. With ReadOnly, Open creates nothing
// and returns an error for an unfinished file.
func Open(path string, o *Options) (*DB, error) {
	if o == nil {
		o = &Options{}
	}
	flag := os.O_RDWR | os.O_CREATE
	if o.ReadOnly {
		flag = os.O_RDONLY
	}
	f, err := os.OpenFile(path, flag, 0o600)
	if err != nil {
		return nil, err
	}
	if err := lockFile(f, !o.ReadOnly); err != nil {
		f.Close()
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		// Unlock before closing: on Windows a closed handle's locks are
		// released asynchronously, so a quick re-Open could see ErrLocked.
		unlockFile(f)
		f.Close()
		return nil, err
	}
	create := st.Size() == 0
	if !create {
		var ps int
		// The lock is held, so no other process is creating it now.
		if ps, create = unfinished(f, st.Size(), o); create {
			co := *o
			co.PageSize = ps
			o = &co
		}
	}
	db, err := open(f, create, o)
	if err != nil {
		unlockFile(f)
		f.Close()
		return nil, err
	}
	db.closer = lockedFile{f}
	if create {
		syncDir(filepath.Dir(path))
	}
	return db, nil
}

type lockedFile struct{ f *os.File }

func (l lockedFile) Close() error {
	unlockFile(l.f)
	return l.f.Close()
}

func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		d.Sync()
		d.Close()
	}
}

// newFile is what a new database's file holds: the meta page of
// transaction 0 and the other meta page, still empty.
func newFile(ps int) []byte {
	m := meta{pageSize: ps, txid: 0, high: 2}
	return append(m.encode(ps), make([]byte, ps)...)
}

func validPageSize(ps int) bool { return ps >= 512 && ps <= 65536 && ps&(ps-1) == 0 }

// unfinished reports whether f, which holds size bytes, was left by a
// crash while open was creating it, and the page size to create it with
// again (#167). Nothing committed is left in such a file: the first commit
// writes the second page, and every commit with data a page after it. (A
// database or backup cut off in its first page can look the same.)
//
// The crash can have cut the file off, and a power cut can also have lost
// what was written but not its length, which leaves zero bytes. So the
// file must be the first bytes of newFile (none, or at least the magic
// number) and then only zero bytes, and no longer than newFile. A whole
// newFile is a finished database.
func unfinished(f file, size int64, o *Options) (ps int, ok bool) {
	if size > 2*65536 {
		return 0, false
	}
	b := make([]byte, size)
	if n, _ := f.ReadAt(b, 0); n < len(b) {
		return 0, false // open reports what it cannot read, if it needs it
	}
	m, haveMeta := decodeMeta(b)
	switch {
	case haveMeta:
		ps = m.pageSize
	case o.PageSize == 0:
		ps = defaultPage
	default:
		ps = o.PageSize
	}
	if !validPageSize(ps) || len(b) > 2*ps || haveMeta && len(b) == 2*ps {
		return 0, false
	}
	img := newFile(ps)
	same := 0
	for same < len(b) && b[same] == img[same] {
		same++
	}
	for _, c := range b[same:] {
		if c != 0 {
			return 0, false
		}
	}
	if same > 0 && same < len(magic) {
		return 0, false
	}
	return ps, true
}

func open(f file, create bool, o *Options) (*DB, error) {
	db := &DB{f: f, readOnly: o.ReadOnly, noSync: o.NoSync,
		readers: map[uint64]int{}, pending: map[uint64][]pgid{}, flOld: map[uint64][]pgid{},
		cache: map[pgid]*list.Element{}, lru: list.New(), ccap: o.CachePages}
	if db.ccap <= 0 {
		db.ccap = 1024
	}
	if create {
		if o.ReadOnly {
			return nil, errors.New("kv: cannot create a database read-only")
		}
		ps := o.PageSize
		if ps == 0 {
			ps = defaultPage
		}
		if !validPageSize(ps) {
			return nil, fmt.Errorf("kv: invalid page size %d", ps)
		}
		// In one write, so that a killed process rarely leaves a part.
		if _, err := f.WriteAt(newFile(ps), 0); err != nil {
			return nil, err
		}
		if err := db.sync(); err != nil {
			return nil, err
		}
	}
	m, err := readMetas(f)
	if err != nil {
		return nil, err
	}
	var last [1]byte
	if n, _ := f.ReadAt(last[:], int64(m.high)*int64(m.pageSize)-1); n != 1 {
		return nil, corruptf("the file is shorter than its %d pages", m.high)
	}
	if !create && !o.ReadOnly && !o.NoSync {
		// A process that died between writing its meta page and the sync
		// after it leaves that page only in the system's cache. Make it
		// durable before the pages of the version it replaced are reused,
		// or a power cut could leave the old meta page over overwritten
		// pages (#84). Write it again first: after a failed sync, Linux
		// can count the page as written, and a sync alone skips it.
		if _, err := f.WriteAt(m.encode(m.pageSize), int64(m.txid%2)*int64(m.pageSize)); err != nil {
			return nil, err
		}
		if err := db.sync(); err != nil {
			return nil, err
		}
	}
	db.m, db.ps = m, m.pageSize
	if err := db.loadFree(); err != nil {
		return nil, err
	}
	return db, nil
}

// readMetas finds the newest valid meta page. The page size is learned from
// whichever meta page is intact.
func readMetas(f file) (meta, error) {
	var best meta
	found := false
	buf := make([]byte, 65536)
	for ps := 512; ps <= 65536; ps *= 2 {
		for slot := 0; slot < 2; slot++ {
			n, err := f.ReadAt(buf[:metaLen], int64(slot*ps))
			if n < metaLen && err != nil && err != io.EOF {
				return best, err
			}
			if n < metaLen {
				continue
			}
			m, ok := decodeMeta(buf[:metaLen])
			if !ok || m.pageSize != ps || m.txid%2 != uint64(slot) {
				continue
			}
			if !found || m.txid > best.txid {
				best, found = m, true
			}
		}
		if found {
			return best, nil
		}
	}
	return best, corruptf("no valid meta page: not a database")
}

func (db *DB) sync() error {
	if db.noSync {
		return nil
	}
	return db.f.Sync()
}

// Close waits for an open write transaction to end, then closes the file.
// It does not wait for read transactions, only for a read of the file one
// of them has in progress (a page, or a backup's chunk of 64 pages).
// After Close, every call on the DB or on its transactions, buckets and
// cursors that reads or changes data returns ErrClosed (Rollback too,
// though it still ends the transaction), as does a second Close. A read
// running in another goroutine when Close is called either completes
// normally or returns ErrClosed.
func (db *DB) Close() error {
	db.writer.Lock()
	defer db.writer.Unlock()
	db.mu.Lock()
	if db.closed.Load() {
		db.mu.Unlock()
		return ErrClosed
	}
	db.closed.Store(true)
	db.mu.Unlock()
	db.reading.Lock()
	defer db.reading.Unlock()
	if db.closer != nil {
		return db.closer.Close()
	}
	return db.f.Close()
}

// readAt reads the file for a read transaction, or returns ErrClosed
// once Close has begun.
func (db *DB) readAt(b []byte, off int64) (int, error) {
	db.reading.RLock()
	defer db.reading.RUnlock()
	if db.closed.Load() {
		return 0, ErrClosed
	}
	return db.f.ReadAt(b, off)
}

func (db *DB) readPage(id pgid, high pgid) ([]byte, error) {
	if id < 2 || id >= high {
		return nil, corruptf("page %d is outside the database", id)
	}
	buf := make([]byte, db.ps)
	n, err := db.readAt(buf, int64(id)*int64(db.ps))
	if err != nil && db.closed.Load() {
		return nil, ErrClosed // the file was closed under a read transaction
	}
	if n < len(buf) {
		if err == nil || err == io.EOF {
			return nil, corruptf("page %d is cut off by the end of the file", id)
		}
		return nil, err
	}
	if !sealed(buf) {
		return nil, corruptf("page %d fails its checksum", id)
	}
	return buf, nil
}

func (db *DB) cached(id pgid) *node {
	db.cmu.Lock()
	defer db.cmu.Unlock()
	if e, ok := db.cache[id]; ok {
		db.lru.MoveToFront(e)
		return e.Value.(*centry).n
	}
	return nil
}

func (db *DB) remember(n *node) {
	db.cmu.Lock()
	defer db.cmu.Unlock()
	if _, ok := db.cache[n.id]; ok {
		return
	}
	db.cache[n.id] = db.lru.PushFront(&centry{n.id, n})
	for db.lru.Len() > db.ccap {
		e := db.lru.Back()
		db.lru.Remove(e)
		delete(db.cache, e.Value.(*centry).id)
	}
}

func (db *DB) forget(id pgid) {
	db.cmu.Lock()
	defer db.cmu.Unlock()
	if e, ok := db.cache[id]; ok {
		db.lru.Remove(e)
		delete(db.cache, id)
	}
}

// loadFree reads the persisted free list, a chain of pages. Nothing is in
// use by a reader at open time, so everything on it is free.
func (db *DB) loadFree() error {
	m := db.m
	id := m.freeStart
	for i := uint64(0); i < m.freePages; i++ {
		raw, err := db.readPage(id, m.high)
		if err != nil {
			return err
		}
		if raw[4] != ptFreelist {
			return corruptf("page %d is not a free list page", id)
		}
		db.flPages = append(db.flPages, id)
		cnt := int(binary.LittleEndian.Uint16(raw[6:]))
		if hdrSize+8*cnt > len(raw) {
			return corruptf("free list page %d overflows", id)
		}
		for j := 0; j < cnt; j++ {
			p := pgid(binary.LittleEndian.Uint64(raw[hdrSize+8*j:]))
			if p < 2 || p >= m.high {
				return corruptf("free list names page %d", p)
			}
			db.free = append(db.free, p)
		}
		id = pgid(binary.LittleEndian.Uint64(raw[8:]))
	}
	if id != 0 {
		return corruptf("free list is longer than recorded")
	}
	// The free list pages themselves are in use until the next commit
	// replaces them, so they are not on the list.
	sort.Slice(db.free, func(i, j int) bool { return db.free[i] < db.free[j] })
	for i := 1; i < len(db.free); i++ {
		if db.free[i] == db.free[i-1] {
			return corruptf("free list names page %d twice", db.free[i])
		}
	}
	return nil
}

// minReader returns the oldest snapshot in use, or MaxUint64 when none.
func (db *DB) minReader() uint64 {
	min := uint64(math.MaxUint64)
	for t := range db.readers {
		if t < min {
			min = t
		}
	}
	return min
}

// release moves pages freed by transactions no reader can still see into
// the free list. db.mu must be held.
func (db *DB) release() {
	min := db.minReader()
	for t, pages := range db.pending {
		if t <= min {
			db.free = append(db.free, pages...)
			delete(db.pending, t)
		}
	}
	for t, pages := range db.flOld {
		if db.readers[t] == 0 {
			db.free = append(db.free, pages...)
			delete(db.flOld, t)
		}
	}
	sort.Slice(db.free, func(i, j int) bool { return db.free[i] < db.free[j] })
}
