package httpcache

import (
	"bytes"
	"container/list"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// ErrNotFound is returned by Store.Get for a missing entry.
var ErrNotFound = errors.New("httpcache: not found")

// Meta is everything stored about a response except its body.
type Meta struct {
	URL    string      `json:"url"`
	Status int         `json:"status"`
	Proto  string      `json:"proto"`
	Header http.Header `json:"header"`
	// VaryHeader holds the request fields named by Vary, normalized.
	VaryHeader   map[string]string `json:"vary,omitempty"`
	RequestTime  time.Time         `json:"requestTime"`
	ResponseTime time.Time         `json:"responseTime"`
	BodySize     int64             `json:"bodySize"`
}

// Store keeps cache entries. Implementations must be safe for concurrent
// use.
type Store interface {
	// Get returns the entry for key, or ErrNotFound.
	Get(key string) (*Meta, io.ReadCloser, error)
	// Put stores an entry, replacing any old one.
	Put(key string, m *Meta, body []byte) error
	// UpdateMeta replaces the metadata of an existing entry (after a 304).
	UpdateMeta(key string, m *Meta) error
	// Delete removes an entry; deleting a missing entry is not an error.
	Delete(key string) error
}

// MemoryStore is an in-memory LRU store bounded by total bytes.
type MemoryStore struct {
	// MaxBytes bounds the store (bodies plus an estimate for headers).
	// Default 64 MiB.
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
	if s.MaxBytes <= 0 {
		s.MaxBytes = 64 << 20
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

func (s *MemoryStore) deleteLocked(key string) {
	if el, ok := s.items[key]; ok {
		s.size -= el.Value.(*memEntry).size
		s.lru.Remove(el)
		delete(s.items, key)
	}
}

// DiskStore keeps entries as files in a directory, one per key, and evicts
// the least recently used ones past MaxBytes.
type DiskStore struct {
	Dir string
	// MaxBytes bounds the directory. Default 256 MiB.
	MaxBytes int64

	mu   sync.Mutex
	size int64 // -1 until scanned
	init bool
}

const diskMagic = "RLHC1\n"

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
	if s.MaxBytes <= 0 {
		s.MaxBytes = 256 << 20
	}
	s.size = 0
	filepath.WalkDir(s.Dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if fi, err := d.Info(); err == nil {
				s.size += fi.Size()
			}
		}
		return nil
	})
}

// Get implements Store.
func (s *DiskStore) Get(key string) (*Meta, io.ReadCloser, error) {
	p := s.path(key)
	f, err := os.Open(p)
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
	now := time.Now()
	os.Chtimes(p, now, now) // LRU by mtime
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
	if err := os.Rename(tmp.Name(), p); err != nil {
		return 0, err
	}
	return int64(len(hdr)) + n, nil
}

func fileSize(p string) int64 {
	if fi, err := os.Stat(p); err == nil {
		return fi.Size()
	}
	return 0
}

// Put implements Store.
func (s *DiskStore) Put(key string, m *Meta, body []byte) error {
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
	s.mu.Lock()
	defer s.mu.Unlock()
	s.scanLocked()
	p := s.path(key)
	f, err := os.Open(p)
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

// evictLocked removes the least recently used files until the store is at
// 90% of MaxBytes.
func (s *DiskStore) evictLocked() {
	type file struct {
		p    string
		size int64
		mod  time.Time
	}
	var files []file
	filepath.WalkDir(s.Dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if fi, err := d.Info(); err == nil {
				files = append(files, file{p, fi.Size(), fi.ModTime()})
			}
		}
		return nil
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
