package sqlite

import (
	"bytes"
	"container/list"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"sync"

	"git.radon.win/radon/radgo/radlib/internal/errs"
)

// Error is returned for files that are not valid SQLite databases. It
// matches ErrFormat.
type Error struct{ Msg string }

// Error returns the error message.
func (e *Error) Error() string { return "sqlite: " + e.Msg }

// Unwrap returns ErrFormat, so errors.Is(err, ErrFormat) holds for every
// *Error.
func (e *Error) Unwrap() error { return ErrFormat }

var (
	// ErrFormat is matched by every *Error: the file is not a valid
	// SQLite database.
	ErrFormat = errors.New("sqlite: not a valid database")
	// ErrNotFound is wrapped by DB.Table and DB.Index for a name the
	// schema does not have.
	ErrNotFound = errors.New("sqlite: not found")
	// ErrUnsupported is wrapped for what this reader cannot do: Get on a
	// WITHOUT ROWID table, and reading a virtual table. It matches
	// errors.ErrUnsupported.
	ErrUnsupported = errs.Unsupported("sqlite: unsupported")
)

func corrupt(format string, a ...any) error {
	return &Error{fmt.Sprintf(format, a...)}
}

// Text encodings of the database.
const (
	UTF8    = 1
	UTF16LE = 2
	UTF16BE = 3
)

// Info holds the fields of the database header.
type Info struct {
	PageSize      int
	PageCount     int // pages in the database, counting WAL frames
	Encoding      int // UTF8, UTF16LE or UTF16BE
	ReservedBytes int
	FreelistPages int
	SchemaCookie  uint32
	SchemaFormat  uint32
	UserVersion   int32
	ApplicationID uint32
	AutoVacuum    bool
	WAL           bool // the file is in WAL mode (header bytes 18 and 19)
	SQLiteVersion uint32
}

// Options configure Open and OpenFile. A nil *Options or the zero value
// means the defaults.
type Options struct {
	// WAL is the contents of the database's -wal file, if any. Committed
	// frames in it take precedence over the pages of the main file.
	// OpenFile reads path+"-wal" when WAL is nil; a WAL set by the
	// caller is used instead and is not closed by DB.Close.
	WAL io.ReaderAt
	// WALSize is the length of WAL in bytes. It must be set, greater
	// than zero, whenever WAL is: Open and OpenFile return an error for a
	// non-nil WAL with a WALSize of zero or less. It is ignored when WAL
	// is nil.
	WALSize int64
	// CachePages is the number of pages kept in memory. The default is
	// enough for 8 MiB, at least 16 pages.
	CachePages int
}

// DB is an open database.
type DB struct {
	r      io.ReaderAt
	size   int64
	closer io.Closer
	info   Info
	usable int // page size minus reserved bytes
	wal    *walIndex

	mu    sync.Mutex
	cache map[uint32]*list.Element
	lru   *list.List
	cap   int

	schema  []SchemaEntry
	tables  map[string]*Table
	indexes map[string]*Index
}

type cached struct {
	n    uint32
	data []byte
}

// Open reads the database in r, which is size bytes long. A nil o means
// the defaults; an o.WAL without a positive o.WALSize is an error.
func Open(r io.ReaderAt, size int64, o *Options) (*DB, error) {
	if o == nil {
		o = &Options{}
	}
	if o.WAL != nil && o.WALSize <= 0 {
		return nil, fmt.Errorf("sqlite: Options.WAL is set but Options.WALSize is %d; it must be the WAL's length in bytes", o.WALSize)
	}
	db := &DB{r: r, size: size, cache: map[uint32]*list.Element{}, lru: list.New()}
	var hdr [100]byte
	nh := 0
	if size >= 100 {
		if _, err := r.ReadAt(hdr[:], 0); err != nil && err != io.EOF {
			return nil, err
		}
		nh = 100
	}
	var w *walIndex
	if o.WAL != nil && o.WALSize > 0 {
		var err error
		if w, err = readWAL(o.WAL, o.WALSize); err != nil {
			return nil, err
		}
	}
	pageSize := 0
	if nh == 100 {
		if string(hdr[:16]) != "SQLite format 3\x00" {
			return nil, corrupt("not a SQLite database (bad header string)")
		}
		pageSize = int(binary.BigEndian.Uint16(hdr[16:]))
		if pageSize == 1 {
			pageSize = 65536
		}
	} else if w != nil && len(w.commit) > 0 {
		pageSize = w.pageSize
	} else if size == 0 {
		// SQLite reads a zero-length file as an empty database: what
		// "sqlite3 new.db" leaves before the first table is written.
		return openEmpty(o)
	} else {
		return nil, corrupt("file too short to be a SQLite database")
	}
	if pageSize < 512 || pageSize&(pageSize-1) != 0 || pageSize > 65536 {
		return nil, corrupt("invalid page size %d", pageSize)
	}
	if w != nil && w.pageSize != pageSize {
		w = nil // the log belongs to another database
	}
	db.wal = w
	db.info.PageSize = pageSize
	// Page 1 may come from the log, so read the header again from there.
	p1, err := db.rawPage(1)
	if err != nil {
		return nil, err
	}
	if len(p1) < 100 {
		return nil, corrupt("page 1 is truncated")
	}
	h := p1[:100]
	if string(h[:16]) != "SQLite format 3\x00" {
		return nil, corrupt("not a SQLite database (bad header string)")
	}
	if h[21] != 64 || h[22] != 32 || h[23] != 32 {
		return nil, corrupt("unsupported payload fractions %d/%d/%d", h[21], h[22], h[23])
	}
	in := &db.info
	in.ReservedBytes = int(h[20])
	db.usable = pageSize - in.ReservedBytes
	if db.usable < 480 {
		return nil, corrupt("reserved space leaves %d usable bytes", db.usable)
	}
	in.Encoding = int(binary.BigEndian.Uint32(h[56:]))
	if in.Encoding == 0 {
		// SQLite leaves the encoding (and the schema format) at 0 until
		// the first table is created, and reads such a file as an empty
		// UTF-8 database.
		in.Encoding = UTF8
	}
	if in.Encoding < UTF8 || in.Encoding > UTF16BE {
		return nil, corrupt("unknown text encoding %d", in.Encoding)
	}
	in.WAL = h[18] == 2 && h[19] == 2
	in.FreelistPages = int(binary.BigEndian.Uint32(h[36:]))
	in.SchemaCookie = binary.BigEndian.Uint32(h[40:])
	in.SchemaFormat = binary.BigEndian.Uint32(h[44:])
	in.AutoVacuum = binary.BigEndian.Uint32(h[52:]) != 0
	in.UserVersion = int32(binary.BigEndian.Uint32(h[60:]))
	in.ApplicationID = binary.BigEndian.Uint32(h[68:])
	in.SQLiteVersion = binary.BigEndian.Uint32(h[96:])
	if in.SchemaFormat > 4 { // 0: no schema written yet
		return nil, corrupt("unknown schema format %d", in.SchemaFormat)
	}
	// The page count: from the log's last commit, else from the header when
	// it is trustworthy, else from the file size.
	pages := int(min(size/int64(pageSize), math.MaxInt32))
	if w != nil && w.dbPages > 0 {
		pages = w.dbPages
	} else if n := binary.BigEndian.Uint32(h[28:]); n > 0 &&
		binary.BigEndian.Uint32(h[24:]) == binary.BigEndian.Uint32(h[92:]) {
		// A header count larger than the file is not believed: it would
		// let a tiny file claim a huge payload limit.
		pages = int(min(n, uint32(pages)))
	}
	if pages < 1 {
		pages = 1
	}
	in.PageCount = pages
	db.cap = o.CachePages
	if db.cap <= 0 {
		db.cap = (8 << 20) / pageSize
		if db.cap < 16 {
			db.cap = 16
		}
	}
	if err := db.loadSchema(); err != nil {
		return nil, err
	}
	return db, nil
}

// openEmpty returns an empty database with SQLite's defaults (4096-byte
// pages, UTF-8, no pages), as SQLite reads a zero-length file. Its schema
// table is served from a one-page image built here.
func openEmpty(o *Options) (*DB, error) {
	const ps = 4096
	img := make([]byte, ps)
	copy(img, "SQLite format 3\x00")
	binary.BigEndian.PutUint16(img[16:], ps)
	img[18], img[19] = 1, 1
	img[21], img[22], img[23] = 64, 32, 32
	binary.BigEndian.PutUint32(img[28:], 1)
	img[100] = typeTableLeaf
	binary.BigEndian.PutUint16(img[105:], ps) // cell content area starts at the end
	db, err := Open(bytes.NewReader(img), ps, &Options{CachePages: o.CachePages})
	if err != nil {
		return nil, err
	}
	db.info.PageCount = 0
	db.info.SQLiteVersion = 0
	return db, nil
}

// OpenFile opens the database at path. Unless o.WAL is set, it also reads
// path+"-wal" if that file exists and is not empty. A nil o means the
// defaults, as for Open; a WAL set without a positive WALSize is an
// error. Close the DB to release the files.
func OpenFile(path string, o *Options) (*DB, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	var oo Options
	if o != nil {
		oo = *o
	}
	var wf *os.File
	if oo.WAL == nil {
		if w, err := os.Open(path + "-wal"); err == nil {
			if wst, err := w.Stat(); err == nil && wst.Size() > 0 {
				oo.WAL, oo.WALSize, wf = w, wst.Size(), w
			} else {
				w.Close()
			}
		}
	}
	db, err := Open(f, st.Size(), &oo)
	if err != nil {
		f.Close()
		if wf != nil {
			wf.Close()
		}
		return nil, err
	}
	db.closer = f
	if wf != nil {
		db.closer = closers{f, wf}
	}
	return db, nil
}

type closers []io.Closer

func (c closers) Close() error {
	var first error
	for _, x := range c {
		if err := x.Close(); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// Close releases the files opened by OpenFile (the database and its
// -wal file); for Open it does nothing.
func (db *DB) Close() error {
	if db.closer != nil {
		return db.closer.Close()
	}
	return nil
}

// Info returns the database header fields.
func (db *DB) Info() Info { return db.info }

// rawPage returns page n (1-based), from the log when it holds a committed
// copy. The slice is shared and must not be modified.
func (db *DB) rawPage(n uint32) ([]byte, error) {
	if n == 0 || (db.info.PageCount != 0 && int64(n) > int64(db.info.PageCount)) {
		return nil, corrupt("page %d is outside the database", n)
	}
	db.mu.Lock()
	if e, ok := db.cache[n]; ok {
		db.lru.MoveToFront(e)
		d := e.Value.(*cached).data
		db.mu.Unlock()
		return d, nil
	}
	db.mu.Unlock()
	ps := db.info.PageSize
	buf := make([]byte, ps)
	if off, ok := db.wal.frame(n); ok {
		if _, err := db.wal.r.ReadAt(buf, off); err != nil && !(err == io.EOF) {
			return nil, err
		}
	} else {
		off := int64(n-1) * int64(ps)
		if off+int64(ps) > db.size {
			return nil, corrupt("page %d is beyond the end of the file", n)
		}
		if _, err := db.r.ReadAt(buf, off); err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
	}
	db.mu.Lock()
	if e, ok := db.cache[n]; ok {
		db.lru.MoveToFront(e)
		d := e.Value.(*cached).data
		db.mu.Unlock()
		return d, nil
	}
	db.cache[n] = db.lru.PushFront(&cached{n, buf})
	for db.lru.Len() > db.cap {
		last := db.lru.Back()
		db.lru.Remove(last)
		delete(db.cache, last.Value.(*cached).n)
	}
	db.mu.Unlock()
	return buf, nil
}
