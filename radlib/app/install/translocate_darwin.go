//go:build darwin

package install

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
)

// Translocation lookup through Security.framework, called with sys/ffi.
// SecTranslocateCreateOriginalPathForURL is exported by Security since
// macOS 10.12; it is not in the public headers, so it is looked up at run
// time and its absence is an error, not a crash.

var tl struct {
	once sync.Once
	err  error

	release, urlCreate, urlGetPath, original uintptr
}

func loadTranslocate() error {
	tl.once.Do(func() {
		c, err := ffi.Open("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", ffi.RTLD_LAZY|ffi.RTLD_LOCAL)
		if err != nil {
			tl.err = err
			return
		}
		s, err := ffi.Open("/System/Library/Frameworks/Security.framework/Security", ffi.RTLD_LAZY|ffi.RTLD_LOCAL)
		if err != nil {
			tl.err = err
			return
		}
		for _, x := range []struct {
			lib  ffi.Library
			name string
			p    *uintptr
		}{
			{c, "CFRelease", &tl.release},
			{c, "CFURLCreateFromFileSystemRepresentation", &tl.urlCreate},
			{c, "CFURLGetFileSystemRepresentation", &tl.urlGetPath},
			{s, "SecTranslocateCreateOriginalPathForURL", &tl.original},
		} {
			if *x.p, err = x.lib.Sym(x.name); err != nil {
				tl.err = fmt.Errorf("%s: %w", x.name, err)
				return
			}
		}
	})
	return tl.err
}

// originalPath returns the path a translocated bundle was opened from.
func originalPath(path string) (string, error) {
	if err := loadTranslocate(); err != nil {
		return "", err
	}
	b := append([]byte(path), 0)
	f := new(ffi.Frame)
	// CFURLCreateFromFileSystemRepresentation(NULL, path, len, isDirectory)
	f.Int(0).Ptr(unsafe.Pointer(&b[0])).Int(uintptr(len(path))).Int(1)
	if err := f.Call(tl.urlCreate); err != nil {
		return "", err
	}
	runtime.KeepAlive(b)
	url := f.R0
	if url == 0 {
		return "", errors.New("install: CFURLCreateFromFileSystemRepresentation failed")
	}
	defer ffi.Call(tl.release, url)
	// SecTranslocateCreateOriginalPathForURL(url, NULL error)
	orig := ffi.Call(tl.original, url, 0)
	if orig == 0 {
		return "", errors.New("install: SecTranslocateCreateOriginalPathForURL failed")
	}
	defer ffi.Call(tl.release, orig)
	buf := make([]byte, 4096)
	g := new(ffi.Frame)
	// CFURLGetFileSystemRepresentation(url, resolveAgainstBase, buf, len)
	g.Int(orig).Int(1).Ptr(unsafe.Pointer(&buf[0])).Int(uintptr(len(buf)))
	if err := g.Call(tl.urlGetPath); err != nil {
		return "", err
	}
	runtime.KeepAlive(buf)
	if g.R0&0xff == 0 {
		return "", errors.New("install: CFURLGetFileSystemRepresentation failed")
	}
	n := 0
	for n < len(buf) && buf[n] != 0 {
		n++
	}
	p := string(buf[:n])
	if p == "" || translocated(p) {
		return "", fmt.Errorf("install: no original path for %s", path)
	}
	return p, nil
}
