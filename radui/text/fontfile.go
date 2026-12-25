package text

import (
	"errors"
	"os"
	"sync"
	"time"
	"unsafe"
	"weak"
)

// The files of the fonts that the system has. Every Catalog needs the same
// ones, some of tens of megabytes, and an app may make a Catalog for each
// theme, so what one has of a file the others share (#530).

// fontFile returns the content of the font file at path, which must not be
// written to. A file of the system is mapped, any other one is read.
func fontFile(path string) ([]byte, error) {
	if systemFile(path) {
		if b, err := mapFile(path); err == nil {
			return b, nil
		}
	}
	return readFile(path)
}

// stamp tells whether a file is the one that it was.
type stamp struct {
	fi   os.FileInfo
	size int64
	time time.Time
}

func stampOf(fi os.FileInfo) stamp { return stamp{fi, fi.Size(), fi.ModTime()} }

func (s stamp) same(t stamp) bool {
	return s.size == t.size && s.time.Equal(t.time) && os.SameFile(s.fi, t.fi)
}

// read are the files that readFile has read and that something still uses.
var (
	readMu sync.Mutex
	read   = map[string]readBytes{}
)

type readBytes struct {
	stamp
	first weak.Pointer[byte] // of size bytes
}

// readFile is os.ReadFile, but a file that hasn't changed and whose bytes
// are still in use is not read again.
func readFile(path string) ([]byte, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	now := stampOf(fi)
	readMu.Lock()
	defer readMu.Unlock()
	if r, ok := read[path]; ok && r.same(now) {
		if p := r.first.Value(); p != nil {
			return unsafe.Slice(p, r.size), nil
		}
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	for p, r := range read {
		if r.first.Value() == nil {
			delete(read, p)
		}
	}
	if len(b) > 0 && int64(len(b)) == now.size { // else it is being written
		read[path] = readBytes{now, weak.Make(unsafe.SliceData(b))}
	}
	return b, nil
}

// maxMapped bounds the size of a file that mapFile maps.
const maxMapped = 1 << 30

// mapped are the files that mapFile has mapped, by path.
var (
	mappedMu sync.Mutex
	mapped   = map[string]mappedBytes{}
)

type mappedBytes struct {
	stamp
	b []byte
}

// mapFile returns the content of the file at path, which the system reads
// from the disk where it is used and may drop from memory again. The bytes
// can't be written to. They stay mapped as long as the program runs,
// since fonts, which nobody closes, are made of them; a file that has not
// changed is mapped once. It is only for files that are replaced, never
// written to or cut short in place, as those of the system: reading a
// part that is gone would end the program.
func mapFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() || fi.Size() <= 0 || fi.Size() > maxMapped {
		return nil, errors.New("text: not a file to map: " + path)
	}
	now := stampOf(fi)
	mappedMu.Lock()
	defer mappedMu.Unlock()
	if m, ok := mapped[path]; ok && m.same(now) {
		return m.b, nil
	}
	b, err := mapOpen(f, int(now.size))
	if err != nil {
		return nil, err
	}
	mapped[path] = mappedBytes{now, b}
	return b, nil
}
