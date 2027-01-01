package httpcache

import (
	"bytes"
	"container/list"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"sync"
	"time"

	"git.radon.win/radon/radgo/internal/filecache"
)

// ErrNotFound is returned by Store.Get for a missing entry.
var ErrNotFound = errors.New("httpcache: not found")

// Meta is everything stored about a response except its body. A DiskStore
// keeps it as JSON with the field names in the struct tags.
type Meta struct {
	// URL is Key of the request URL: the URL without its fragment and
	// without any partition (the store key carries the partition).
	URL string `json:"url"`
	// Status is the response status code, such as 200.
	Status int `json:"status"`
	// Proto is the response protocol, such as "HTTP/1.1".
	Proto string `json:"proto"`
	// Header is the response header without hop-by-hop fields
	// (Connection, Keep-Alive, Proxy-Connection, Transfer-Encoding,
	// Upgrade) and Set-Cookie, updated by any 304 that validated it.
	Header http.Header `json:"header"`
	// VaryHeader holds the request fields named by Vary, normalized, by
	// lower-case field name; nil when the response has no Vary.
	VaryHeader map[string]string `json:"vary,omitempty"`
	// RequestTime is when the request that produced (or last validated)
	// the response was sent, and ResponseTime when its response header
	// arrived, both by Transport.Now; they feed the Age calculation of
	// RFC 9111 4.2.3.
	RequestTime  time.Time `json:"requestTime"`
	ResponseTime time.Time `json:"responseTime"`
	// BodySize is the length of the stored body in bytes.
	BodySize int64 `json:"bodySize"`
}

// Store keeps cache entries for a Transport, by the keys PartitionKey
// returns (with a prefix for a request with a Host override; see
// [Transport.RoundTrip]). Implementations must be safe for concurrent use.
//
// The Transport treats any error from Get as a miss and ignores errors
// from Put, UpdateMeta and Delete, so a Store may refuse or lose entries
// at any time (to bound its size, say) without breaking requests.
type Store interface {
	// Get returns the entry for key, or ErrNotFound. The caller owns the
	// returned Meta, which must not change with later calls on the Store,
	// and must close the body; the Transport does not modify the Meta.
	Get(key string) (*Meta, io.ReadCloser, error)
	// Put stores an entry, replacing any old one. It must not keep m (it
	// copies what it needs); it may keep body, which the caller does not
	// modify afterwards.
	Put(key string, m *Meta, body []byte) error
	// UpdateMeta replaces the metadata of an existing entry (after a 304),
	// keeping its body, or returns ErrNotFound. It must not keep m.
	UpdateMeta(key string, m *Meta) error
	// Delete removes an entry; deleting a missing entry is not an error.
	Delete(key string) error
}

// MemoryStore is an in-memory LRU store bounded by total bytes. The zero
// value is ready to use; it is safe for concurrent use and must not be
// copied after first use. Put keeps the body slice it is given and copies
// the Meta; Get returns a copy of the Meta and a reader over the stored
// body, whose Close does nothing.
type MemoryStore struct {
	// MaxBytes bounds the store, in bytes (bodies plus an estimate for
	// URL and headers). Zero means the default, 64 MiB, applied at first
	// use. Put refuses an entry larger than MaxBytes/8 with an error (and
	// drops any old entry for the key), and evicts the least recently
	// used entries while the total is over MaxBytes. A negative value
	// means no limit (set to math.MaxInt64 at first use), for trusted
	// servers only: the store then keeps every response in memory until
	// the process runs out.
	MaxBytes int64

	mu    sync.Mutex
	lru   *list.List // front = most recent
	items map[string]*list.Element
	size  int64
}

type memEntry struct {
	key  string
	meta Meta
	body []byte
	size int64
}

func (s *MemoryStore) init() {
	if s.items == nil {
		s.items = map[string]*list.Element{}
		s.lru = list.New()
	}
	switch {
	case s.MaxBytes == 0:
		s.MaxBytes = 64 << 20
	case s.MaxBytes < 0:
		s.MaxBytes = math.MaxInt64 // no limit
	}
}

func entrySize(m *Meta, body []byte) int64 {
	n := int64(len(body) + len(m.URL) + 256)
	for k, vs := range m.Header {
		for _, v := range vs {
			n += int64(len(k) + len(v))
		}
	}
	return n
}

func cloneMeta(m *Meta) Meta {
	c := *m
	c.Header = m.Header.Clone()
	if m.VaryHeader != nil {
		c.VaryHeader = make(map[string]string, len(m.VaryHeader))
		for k, v := range m.VaryHeader {
			c.VaryHeader[k] = v
		}
	}
	return c
}

// Get implements Store.
func (s *MemoryStore) Get(key string) (*Meta, io.ReadCloser, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.init()
	el, ok := s.items[key]
	if !ok {
		return nil, nil, ErrNotFound
	}
	s.lru.MoveToFront(el)
	e := el.Value.(*memEntry)
	m := cloneMeta(&e.meta)
	return &m, io.NopCloser(bytes.NewReader(e.body)), nil
}

// Put implements Store.
func (s *MemoryStore) Put(key string, m *Meta, body []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.init()
	e := &memEntry{key: key, meta: cloneMeta(m), body: body, size: entrySize(m, body)}
	if e.size > s.MaxBytes/8 {
		s.deleteLocked(key)
		return errors.New("httpcache: entry too large")
	}
	s.deleteLocked(key)
	s.items[key] = s.lru.PushFront(e)
	s.size += e.size
	for s.size > s.MaxBytes {
		back := s.lru.Back()
		s.deleteLocked(back.Value.(*memEntry).key)
	}
	return nil
}

// UpdateMeta implements Store.
func (s *MemoryStore) UpdateMeta(key string, m *Meta) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.init()
	el, ok := s.items[key]
	if !ok {
		return ErrNotFound
	}
	e := el.Value.(*memEntry)
	s.size -= e.size
	e.meta = cloneMeta(m)
	e.size = entrySize(m, e.body)
	s.size += e.size
	return nil
}

// Delete implements Store.
func (s *MemoryStore) Delete(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.init()
	s.deleteLocked(key)
	return nil
}

// clear drops every entry.
func (s *MemoryStore) clear() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.items, s.lru, s.size = nil, nil, 0
}

func (s *MemoryStore) deleteLocked(key string) {
	if el, ok := s.items[key]; ok {
		s.size -= el.Value.(*memEntry).size
		s.lru.Remove(el)
		delete(s.items, key)
	}
}

// DiskStore keeps entries as files in a directory, one per key (named by
// the key's SHA-256 in hex, in subdirectories named by its first byte),
// and evicts the least recently used ones past MaxBytes; other files in
// the directory are left alone. Files are written to a temporary name and
// renamed, so a reader never sees half an entry; a file that is corrupt or
// cut short is deleted and reads as a miss. If an entry subdirectory is a
// symbolic link, Put writes through it, but the size scan and eviction do
// not follow it, so those entries are neither counted nor evicted.
//
// Dir must be set: with an empty Dir every method returns ErrNoDir (a
// Transport then caches nothing). It is safe for concurrent use
// by the goroutines of one process and must not be copied after first
// use. It takes no lock on the directory, so only one process may use a
// directory at a time: two would miscount its size and may evict each
// other's entries. Get returns a freshly decoded Meta and the open file,
// positioned at the body, which the caller must close.
type DiskStore struct {
	// Dir is the directory that holds the entries. It and its
	// subdirectories are created on demand with mode 0700 (before umask);
	// an existing Dir keeps its mode. It must not be empty; use "." for
	// the current directory.
	Dir string
	// MaxBytes bounds the store's files, in bytes. Zero means the default,
	// 256 MiB, applied at first use. A negative value means no limit (set
	// to math.MaxInt64 at first use), for trusted servers only: the store
	// then grows until the disk is full. Only the store's own files
	// count: entry files (metadata and body) and leftover temporary files,
	// as found by a scan at first use. Other files and directories under
	// Dir are neither counted nor removed. Put refuses a body larger than
	// MaxBytes/8 with an error (and drops any old entry for the key). When
	// the total goes over MaxBytes, the store's least recently used files
	// (by modification time, which Get updates) are removed until it is at
	// most 90% of MaxBytes.
	MaxBytes int64

	mu    sync.Mutex
	files filecache.Files // set at first use
	init  bool
}

const diskMagic = "RLHC1\n"

// ErrNoDir is returned by every DiskStore method when Dir is empty.
var ErrNoDir = errors.New("httpcache: DiskStore.Dir is empty")

func (s *DiskStore) path(key string) string { return filecache.Path(s.Dir, key) }

func (s *DiskStore) scanLocked() {
	if s.init {
		return
	}
	s.init = true
	switch {
	case s.MaxBytes == 0:
		s.MaxBytes = 256 << 20
	case s.MaxBytes < 0:
		s.MaxBytes = math.MaxInt64 // no limit
	}
	s.files = filecache.Files{Dir: s.Dir, MaxBytes: s.MaxBytes}
	s.files.Scan()
}

// Get implements Store.
func (s *DiskStore) Get(key string) (*Meta, io.ReadCloser, error) {
	if s.Dir == "" {
		return nil, nil, ErrNoDir
	}
	p := s.path(key)
	f, err := filecache.Open(p)
	if err != nil {
		return nil, nil, ErrNotFound
	}
	m, err := readMeta(f)
	if err != nil {
		f.Close()
		s.Delete(key)
		return nil, nil, ErrNotFound
	}
	// A file cut short (a crash before its data reached the disk) must not
	// be served as a complete body.
	pos, perr := f.Seek(0, io.SeekCurrent)
	fi, serr := f.Stat()
	if perr != nil || serr != nil || m.BodySize < 0 || fi.Size()-pos != m.BodySize {
		f.Close()
		s.Delete(key)
		return nil, nil, ErrNotFound
	}
	filecache.Touch(f, p, time.Now()) // LRU by mtime
	return m, f, nil
}

func readMeta(f io.Reader) (*Meta, error) {
	var hdr [len(diskMagic) + 4]byte
	if _, err := io.ReadFull(f, hdr[:]); err != nil || string(hdr[:len(diskMagic)]) != diskMagic {
		return nil, errors.New("httpcache: bad cache file")
	}
	n := binary.BigEndian.Uint32(hdr[len(diskMagic):])
	if n > 16<<20 {
		return nil, errors.New("httpcache: bad cache file")
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(f, buf); err != nil {
		return nil, err
	}
	var m Meta
	if err := json.Unmarshal(buf, &m); err != nil {
		return nil, err
	}
	return &m, nil
}

// encodeHead is what an entry file holds before its body.
func encodeHead(m *Meta) ([]byte, error) {
	mj, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	var hdr []byte
	hdr = append(hdr, diskMagic...)
	hdr = binary.BigEndian.AppendUint32(hdr, uint32(len(mj)))
	return append(hdr, mj...), nil
}

// Put implements Store.
func (s *DiskStore) Put(key string, m *Meta, body []byte) error {
	if s.Dir == "" {
		return ErrNoDir
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.scanLocked()
	if int64(len(body)) > s.MaxBytes/8 {
		s.deleteLocked(key)
		return errors.New("httpcache: entry too large")
	}
	hdr, err := encodeHead(m)
	if err != nil {
		return err
	}
	return s.files.Put(s.path(key), hdr, bytes.NewReader(body))
}

// UpdateMeta implements Store.
func (s *DiskStore) UpdateMeta(key string, m *Meta) error {
	if s.Dir == "" {
		return ErrNoDir
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.scanLocked()
	p := s.path(key)
	f, err := filecache.Open(p)
	if err != nil {
		return ErrNotFound
	}
	defer f.Close()
	if _, err := readMeta(f); err != nil {
		return err
	}
	hdr, err := encodeHead(m)
	if err != nil {
		return err
	}
	return s.files.Rewrite(p, hdr, f)
}

// Delete implements Store.
func (s *DiskStore) Delete(key string) error {
	if s.Dir == "" {
		return ErrNoDir
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.scanLocked()
	s.deleteLocked(key)
	return nil
}

func (s *DiskStore) deleteLocked(key string) { s.files.Remove(s.path(key)) }
