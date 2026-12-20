// Package bloburl is a blob URL store (W3C File API 8): it mints
// "blob:<origin>/<uuid>" URLs for in-memory or file-backed data, resolves
// them, and revokes them. A browser keeps one Store per agent cluster;
// other programs can use it to hand out opaque, revocable URLs.
//
// # Quick start
//
//	var s bloburl.Store
//	u := s.Create("https://example.com", &bloburl.Bytes{Data: []byte("hi"), MIMEType: "text/plain"})
//	e, err := s.Resolve(u)
//	if err == nil {
//		fmt.Println(e.Blob.Type()) // text/plain
//	}
//	s.Revoke(u, "https://example.com")
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package bloburl

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"sync"

	"git.radon.win/radon/radgo/radlib/net/url"
)

// Blob is the data behind a blob URL.
type Blob interface {
	// Size is the length in bytes.
	Size() int64
	// Type is the MIME type ("" if unknown), lower-cased ASCII.
	Type() string
	// ReaderAt reads the content.
	io.ReaderAt
}

// Bytes is an in-memory Blob.
type Bytes struct {
	Data     []byte
	MIMEType string
}

// Size implements Blob: the length of Data.
func (b *Bytes) Size() int64 { return int64(len(b.Data)) }

// Type implements Blob: MIMEType.
func (b *Bytes) Type() string { return b.MIMEType }

// ReadAt implements io.ReaderAt.
func (b *Bytes) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, errors.New("bloburl: negative offset")
	}
	if off >= int64(len(b.Data)) {
		return 0, io.EOF
	}
	n := copy(p, b.Data[off:])
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

// Entry is a registered blob and the origin that registered it.
type Entry struct {
	Blob   Blob
	Origin string // serialized origin, such as "https://example.com" or "null"
}

// Store maps blob URLs to entries. The zero value is ready to use.
type Store struct {
	mu      sync.Mutex
	entries map[string]Entry // keyed by URL without fragment
}

// ErrNotFound is returned when a URL is not registered (or was revoked).
var ErrNotFound = errors.New("bloburl: not found")

func newUUID() string {
	var b [16]byte
	rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40 // version 4
	b[8] = b[8]&0x3f | 0x80 // RFC 9562 variant
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// Create registers b for origin and returns its URL
// ("blob:" + origin + "/" + UUID). An opaque origin is given as "null".
func (s *Store) Create(origin string, b Blob) string {
	u := "blob:" + origin + "/" + newUUID()
	s.mu.Lock()
	if s.entries == nil {
		s.entries = map[string]Entry{}
	}
	s.entries[u] = Entry{Blob: b, Origin: origin}
	s.mu.Unlock()
	return u
}

// keyOf parses a blob URL and drops its fragment.
func keyOf(raw string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "blob" {
		return "", false
	}
	return u.StringNoFragment(), true
}

// Resolve returns the entry for a blob URL; a fragment is ignored.
func (s *Store) Resolve(raw string) (Entry, error) {
	k, ok := keyOf(raw)
	if !ok {
		return Entry{}, ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.entries[k]
	if !ok {
		return Entry{}, ErrNotFound
	}
	return e, nil
}

// Revoke removes a blob URL. As in URL.revokeObjectURL, only the origin
// that created it may revoke it; other calls do nothing.
func (s *Store) Revoke(raw, origin string) {
	k, ok := keyOf(raw)
	if !ok {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if e, ok := s.entries[k]; ok && e.Origin == origin {
		delete(s.entries, k)
	}
}

// RevokeOrigin removes every URL created by origin, as when its last
// document goes away.
func (s *Store) RevokeOrigin(origin string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, e := range s.entries {
		if e.Origin == origin {
			delete(s.entries, k)
		}
	}
}

// Origin returns the origin encoded in a blob URL: the origin of the URL
// after "blob:" if it is http(s), else "null" (URL Standard 4.7).
func Origin(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "blob" {
		return "null"
	}
	inner, err := url.Parse(u.Pathname())
	if err != nil || (inner.Scheme != "http" && inner.Scheme != "https") {
		return "null"
	}
	return inner.Origin()
}

// Range is a byte range from a Range header, resolved against a size.
type Range struct{ Start, End int64 } // End is exclusive

// SliceReader returns a reader over [start, end) of b.
func SliceReader(b Blob, r Range) io.Reader {
	return io.NewSectionReader(b, r.Start, r.End-r.Start)
}
