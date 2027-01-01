package widget

import (
	"bytes"
	"encoding/binary"
	"io"
	"sync"
	"time"

	"git.radon.win/radon/radgo/internal/filecache"
)

// imageDisk keeps encoded pictures in ImageCacheOptions.DiskDir. A file
// is imageDiskMagic, the picture's length in 8 bytes, and the picture:
// the length tells a file cut short by a crash from a whole one.
type imageDisk struct {
	key func(src any) string // nil: a string source is its own name

	mu      sync.Mutex // guards files, and orders writes against removes
	files   filecache.Files
	scanned bool
}

const (
	imageDiskMagic = "RLIMG1\n"
	imageDiskHead  = len(imageDiskMagic) + 8
)

func newImageDisk(dir string, maxBytes int64, key func(src any) string) *imageDisk {
	if maxBytes <= 0 {
		maxBytes = DefaultImageDiskBytes
	}
	return &imageDisk{key: key, files: filecache.Files{Dir: dir, MaxBytes: maxBytes}}
}

// keyOf names src on disk; "" means it is not kept.
func (d *imageDisk) keyOf(src any) string {
	if d.key != nil {
		return d.key(src)
	}
	s, _ := src.(string)
	return s
}

// get returns the picture kept under name, if it is whole and no longer
// than limit.
func (d *imageDisk) get(name string, limit int64) ([]byte, bool) {
	if name == "" {
		return nil, false
	}
	p := filecache.Path(d.files.Dir, name)
	f, err := filecache.Open(p)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	var head [imageDiskHead]byte
	if _, err := io.ReadFull(f, head[:]); err != nil || string(head[:len(imageDiskMagic)]) != imageDiskMagic {
		return nil, false
	}
	n := binary.BigEndian.Uint64(head[len(imageDiskMagic):])
	if n > uint64(limit) {
		return nil, false
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(n)+1))
	if err != nil || uint64(len(data)) != n {
		return nil, false
	}
	filecache.Touch(f, p, time.Now()) // the least recently used go first
	return data, true
}

// put keeps data under name if current still says so. A failure to write
// is not an error: the picture is fetched again another time.
func (d *imageDisk) put(name string, data []byte, current func() bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !current() || int64(len(data)) > d.files.MaxBytes/8 {
		return
	}
	if !d.scanned { // count what an earlier run left
		d.scanned = true
		d.files.Scan()
	}
	head := binary.BigEndian.AppendUint64([]byte(imageDiskMagic), uint64(len(data)))
	d.files.Put(filecache.Path(d.files.Dir, name), head, bytes.NewReader(data))
}

func (d *imageDisk) remove(name string) {
	if name == "" {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	// Before the first put nothing is counted yet: no need to scan.
	d.files.Remove(filecache.Path(d.files.Dir, name))
}
