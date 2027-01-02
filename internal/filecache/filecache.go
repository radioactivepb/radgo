// Package filecache keeps the files of a bounded cache on disk: one file
// per key, named by the key's SHA-256 in hex, in subdirectories named by
// its first byte. It is what net/httpcache's DiskStore and widget's
// ImageCache share. What a file holds is the caller's format.
package filecache

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Files are the cache's files under Dir. Other files and directories
// there are neither counted nor removed. It is not safe for concurrent
// use: the caller holds a lock around its methods. Open, Touch and Path
// need none.
type Files struct {
	// Dir is the directory that holds the entries. It and its
	// subdirectories are made on demand with mode 0700.
	Dir string
	// MaxBytes bounds the files' total size.
	MaxBytes int64
	// Size is the total size of the files, after Scan.
	Size int64
}

// Path returns the name of key's file under dir.
func Path(dir, key string) string {
	h := sha256.Sum256([]byte(key))
	name := hex.EncodeToString(h[:])
	return filepath.Join(dir, name[:2], name)
}

// Scan counts the files already there; call it before the first Put,
// Rewrite or Remove.
func (c *Files) Scan() {
	c.Size = 0
	c.Walk(func(_ string, fi os.FileInfo) { c.Size += fi.Size() })
}

// Walk calls fn for each of the cache's own files: entry files
// (<hh>/<64 lower-case hex digits> whose name starts with hh) and leftover
// temporary files (<hh>/.tmp-*), where hh is a directory named by two hex
// digits. hh may be in either case, because on a case-insensitive file
// system a write goes into an existing directory that differs only in case.
// Symbolic links are not followed. Nothing else under the directory is
// visited past its first level.
func (c *Files) Walk(fn func(p string, fi os.FileInfo)) {
	subs, err := os.ReadDir(c.Dir)
	if err != nil {
		return
	}
	for _, sub := range subs {
		if !sub.IsDir() || len(sub.Name()) != 2 || !isHex(sub.Name()) {
			continue
		}
		dir := filepath.Join(c.Dir, sub.Name())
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

// Put writes head and then body as the file p, replacing any old one, and
// removes the least recently used files when the total goes over MaxBytes.
func (c *Files) Put(p string, head []byte, body io.Reader) error {
	if err := c.Rewrite(p, head, body); err != nil {
		return err
	}
	if c.Size > c.MaxBytes {
		c.evict()
	}
	return nil
}

// Rewrite is Put without the eviction, for a change of head alone: body
// may be the open file p, positioned after its old head.
func (c *Files) Rewrite(p string, head []byte, body io.Reader) error {
	old := size(p)
	n, err := write(p, head, body)
	if err != nil {
		return err
	}
	c.Size += n - old
	return nil
}

// Remove removes the file p, if it is there.
func (c *Files) Remove(p string) {
	n := size(p)
	if os.Remove(p) == nil {
		c.Size -= n
	}
}

// write writes a file to a temporary name and renames it into place, so a
// reader never sees half of it.
func write(p string, head []byte, body io.Reader) (int64, error) {
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return 0, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".tmp-*")
	if err != nil {
		return 0, err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(head)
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
	if err := replace(tmp.Name(), p); err != nil {
		return 0, err
	}
	return int64(len(head)) + n, nil
}

// Rename is os.Rename; tests replace it to act as Windows does.
var Rename = os.Rename

// replace renames tmp to p, replacing p. On Windows a rename cannot
// replace a file that is open, and p is open whenever it is being read
// (a rewrite of its head holds it open). An open file can still be renamed
// itself there, because Open shares delete access, so then p is first moved
// aside to a .tmp- name and removed after tmp takes its place. A file
// removed while still open on Windows may keep its .tmp- name until closed;
// Scan and the eviction treat it as a leftover temporary file.
func replace(tmp, p string) error {
	err := Rename(tmp, p)
	if err == nil {
		return nil
	}
	if _, serr := os.Lstat(p); serr != nil {
		return err // nothing to move aside: the error is about something else
	}
	var r [8]byte
	rand.Read(r[:])
	aside := filepath.Join(filepath.Dir(p), ".tmp-old-"+hex.EncodeToString(r[:]))
	if Rename(p, aside) != nil {
		return err
	}
	if err := Rename(tmp, p); err != nil {
		Rename(aside, p)
		return err
	}
	os.Remove(aside)
	return nil
}

func size(p string) int64 {
	if fi, err := os.Stat(p); err == nil {
		return fi.Size()
	}
	return 0
}

// evict removes the least recently used files until the total is at most
// 90% of MaxBytes.
func (c *Files) evict() {
	type file struct {
		p    string
		size int64
		mod  time.Time
	}
	var files []file
	c.Walk(func(p string, fi os.FileInfo) {
		files = append(files, file{p, fi.Size(), fi.ModTime()})
	})
	sort.Slice(files, func(i, j int) bool { return files[i].mod.Before(files[j].mod) })
	var total int64
	for _, f := range files {
		total += f.size
	}
	for _, f := range files {
		if total <= c.MaxBytes*9/10 {
			break
		}
		if os.Remove(f.p) == nil {
			total -= f.size
		}
	}
	c.Size = total
}
