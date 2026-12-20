package httpcache

import (
	"bytes"
	"container/list"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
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

	mu   sync.Mutex
	size int64 // -1 until scanned
	init bool
}

const diskMagic = "RLHC1\n"

// ErrNoDir is returned by every DiskStore method when Dir is empty.
var ErrNoDir = errors.New("httpcache: DiskStore.Dir is empty")

func (s *DiskStore) path(key string) string {
	h := sha256.Sum256([]byte(key))
	name := hex.EncodeToString(h[:])
	return filepath.Join(s.Dir, name[:2], name)
}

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
	s.size = 0
	s.walkLocked(func(p string, fi os.FileInfo) { s.size += fi.Size() })
}

// walkLocked calls fn for each of the store's own files: entry files
// (<hh>/<64 lower-case hex digits> whose name starts with hh) and leftover
// temporary files (<hh>/.tmp-*), where hh is a directory named by two hex
// digits. hh may be in either case, because on a case-insensitive file
// system Put writes into an existing directory that differs only in case.
// Symbolic links are not followed. Nothing else under the directory is
// visited past its first level.
func (s *DiskStore) walkLocked(fn func(p string, fi os.FileInfo)) {
	root := s.Dir
	subs, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, sub := range subs {
		if !sub.IsDir() || len(sub.Name()) != 2 || !isHex(sub.Name()) {
			continue
		}
		dir := filepath.Join(root, sub.Name())
		files, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, f := range files {
			n := f.Name()
			own := len(n) == 64 && isLowerHex(n) && strings.EqualFold(n[:2], sub.Name()) ||
				len(n) > len(".tmp-") && n[:len(".tmp-")] == ".tmp-"
			if !own || !f.Type().IsRegular() {
				continue
			}
			if fi, err := f.Info(); err == nil {
				fn(filepath.Join(dir, n), fi)
			}
		}
	}
}

func isHex(s string) bool {
	return isLowerHex(strings.ToLower(s))
}

func isLowerHex(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i]; !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// Get implements Store.
func (s *DiskStore) Get(key string) (*Meta, io.ReadCloser, error) {
	if s.Dir == "" {
		return nil, nil, ErrNoDir
	}
	p := s.path(key)
	f, err := openEntry(p)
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
	touch(f, p, time.Now()) // LRU by mtime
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

func (s *DiskStore) write(p string, m *Meta, body io.Reader) (int64, error) {
	mj, err := json.Marshal(m)
	if err != nil {
		return 0, err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return 0, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".tmp-*")
	if err != nil {
		return 0, err
	}
	defer os.Remove(tmp.Name())
	var hdr []byte
	hdr = append(hdr, diskMagic...)
	hdr = binary.BigEndian.AppendUint32(hdr, uint32(len(mj)))
	hdr = append(hdr, mj...)
	_, err = tmp.Write(hdr)
	var n int64
	if err == nil {
		n, err = io.Copy(tmp, body)
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return 0, err
	}
	if err := replaceFile(tmp.Name(), p); err != nil {
		return 0, err
	}
	return int64(len(hdr)) + n, nil
}

// renameFile is os.Rename; tests replace it to act as Windows does.
var renameFile = os.Rename

// replaceFile renames tmp to p, replacing p. On Windows a rename cannot
// replace a file that is open, and p is open whenever a body from Get is
// being read (a revalidation calls UpdateMeta while it holds one). An open
// file can still be renamed itself there, because openEntry shares delete
// access, so then p is first moved aside to a .tmp- name and removed after
// tmp takes its place. A file removed while still open on Windows may keep
// its .tmp- name until closed; the size scan and eviction treat it as a
// leftover temporary file.
func replaceFile(tmp, p string) error {
	err := renameFile(tmp, p)
	if err == nil {
		return nil
	}
	if _, serr := os.Lstat(p); serr != nil {
		return err // nothing to move aside: the error is about something else
	}
	var r [8]byte
	rand.Read(r[:])
	aside := filepath.Join(filepath.Dir(p), ".tmp-old-"+hex.EncodeToString(r[:]))
	if renameFile(p, aside) != nil {
		return err
	}
	if err := renameFile(tmp, p); err != nil {
		renameFile(aside, p)
		return err
	}
	os.Remove(aside)
	return nil
}

func fileSize(p string) int64 {
	if fi, err := os.Stat(p); err == nil {
		return fi.Size()
	}
	return 0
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
	p := s.path(key)
	old := fileSize(p)
	n, err := s.write(p, m, bytes.NewReader(body))
	if err != nil {
		return err
	}
	s.size += n - old
	if s.size > s.MaxBytes {
		s.evictLocked()
	}
	return nil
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
	f, err := openEntry(p)
	if err != nil {
		return ErrNotFound
	}
	defer f.Close()
	if _, err := readMeta(f); err != nil {
		return err
	}
	old := fileSize(p)
	n, err := s.write(p, m, f)
	if err != nil {
		return err
	}
	s.size += n - old
	return nil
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

func (s *DiskStore) deleteLocked(key string) {
	p := s.path(key)
	n := fileSize(p)
	if os.Remove(p) == nil {
		s.size -= n
	}
}

// evictLocked removes the store's least recently used files until it is
// at 90% of MaxBytes. Other files are left alone.
func (s *DiskStore) evictLocked() {
	type file struct {
		p    string
		size int64
		mod  time.Time
	}
	var files []file
	s.walkLocked(func(p string, fi os.FileInfo) {
		files = append(files, file{p, fi.Size(), fi.ModTime()})
	})
	sort.Slice(files, func(i, j int) bool { return files[i].mod.Before(files[j].mod) })
	var total int64
	for _, f := range files {
		total += f.size
	}
	for _, f := range files {
		if total <= s.MaxBytes*9/10 {
			break
		}
		if os.Remove(f.p) == nil {
			total -= f.size
		}
	}
	s.size = total
}
