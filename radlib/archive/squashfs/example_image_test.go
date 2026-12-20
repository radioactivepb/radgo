package squashfs_test

import (
	"fmt"
	"io"
	"log"
	"testing/fstest"
	"time"

	"git.radon.win/radon/radgo/radlib/archive/squashfs"
)

// memFile is an in-memory io.WriteSeeker, since bytes.Buffer cannot seek.
type memFile struct {
	buf []byte
	pos int
}

func (m *memFile) Write(p []byte) (int, error) {
	if end := m.pos + len(p); end > len(m.buf) {
		m.buf = append(m.buf, make([]byte, end-len(m.buf))...)
	}
	copy(m.buf[m.pos:], p)
	m.pos += len(p)
	return len(p), nil
}

func (m *memFile) Seek(off int64, whence int) (int64, error) {
	switch whence {
	case io.SeekCurrent:
		off += int64(m.pos)
	case io.SeekEnd:
		off += int64(len(m.buf))
	}
	m.pos = int(off)
	return off, nil
}

// Build an image from any fs.FS and check its magic number.
func ExampleWrite() {
	fsys := fstest.MapFS{
		"bin/hello":  {Data: []byte("#!/bin/sh\necho hi\n"), Mode: 0o755},
		"etc/motd":   {Data: []byte("welcome\n"), Mode: 0o644},
		"empty-file": {},
	}
	var img memFile
	if err := squashfs.Write(&img, fsys, nil); err != nil {
		log.Fatal(err)
	}
	fmt.Println(string(img.buf[:4]), len(img.buf) > 0)
	// Output: hsqs true
}

// Choose gzip and a fixed modification time for a reproducible image.
func ExampleOptions() {
	opt := &squashfs.Options{
		Compression: squashfs.Gzip,
		Level:       6,
		ModTime:     time.Unix(1700000000, 0),
	}
	fsys := fstest.MapFS{"a.txt": {Data: []byte("same input, same image\n")}}

	var a, b memFile
	if err := squashfs.Write(&a, fsys, opt); err != nil {
		log.Fatal(err)
	}
	if err := squashfs.Write(&b, fsys, opt); err != nil {
		log.Fatal(err)
	}
	fmt.Println("reproducible:", string(a.buf) == string(b.buf))
	// Output: reproducible: true
}

// Errors are returned, not panics: an invalid option is rejected.
func ExampleWrite_error() {
	var img memFile
	err := squashfs.Write(&img, fstest.MapFS{}, &squashfs.Options{BlockSize: 1000})
	fmt.Println(err != nil)
	// Output: true
}
