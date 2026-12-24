//go:build darwin || linux

package text

import (
	"errors"
	"os"
	"sync"
	"syscall"
)

// maxMapped bounds the size of a file that mapFile maps.
const maxMapped = 1 << 30

// mapped are the files mapFile has mapped, by path.
var (
	mappedMu sync.Mutex
	mapped   = map[string]mappedFile{}
)

type mappedFile struct {
	fi os.FileInfo
	b  []byte
}

// mapFile returns the content of the file at path, which the system reads
// from the disk where it is used and may drop from memory again. The bytes
// must not be written to. They stay mapped as long as the program runs,
// since fonts, which nobody closes, are made of them; a file that has not
// changed is mapped once. It is only for files that are replaced, never
// written to or cut short in place, as those macOS downloads: reading a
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
	mappedMu.Lock()
	defer mappedMu.Unlock()
	if m, ok := mapped[path]; ok && os.SameFile(m.fi, fi) && m.fi.Size() == fi.Size() && m.fi.ModTime().Equal(fi.ModTime()) {
		return m.b, nil
	}
	b, err := syscall.Mmap(int(f.Fd()), 0, int(fi.Size()), syscall.PROT_READ, syscall.MAP_PRIVATE)
	if err != nil {
		return nil, os.NewSyscallError("mmap", err)
	}
	mapped[path] = mappedFile{fi, b}
	return b, nil
}
