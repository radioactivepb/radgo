//go:build linux

package fswatch

import (
	"encoding/binary"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"syscall"
)

const inotifyMask = syscall.IN_CREATE | syscall.IN_DELETE | syscall.IN_MODIFY | syscall.IN_ATTRIB |
	syscall.IN_MOVED_FROM | syscall.IN_MOVED_TO | syscall.IN_DELETE_SELF | syscall.IN_MOVE_SELF

type inotify struct {
	w *Watcher
	f *os.File

	mu   sync.Mutex
	wd   map[int]string // watch descriptor -> watched path
	path map[string]int
	dir  map[int]bool
}

func newNative(w *Watcher) (backend, error) {
	fd, err := syscall.InotifyInit1(syscall.IN_CLOEXEC | syscall.IN_NONBLOCK)
	if err != nil {
		return nil, os.NewSyscallError("inotify_init1", err)
	}
	in := &inotify{w: w, f: os.NewFile(uintptr(fd), "inotify"),
		wd: map[int]string{}, path: map[string]int{}, dir: map[int]bool{}}
	w.wg.Add(1)
	go in.loop()
	return in, nil
}

func (in *inotify) add(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	wd, err := syscall.InotifyAddWatch(int(in.f.Fd()), path, inotifyMask)
	if err != nil {
		return &fs.PathError{Op: "inotify_add_watch", Path: path, Err: err}
	}
	in.mu.Lock()
	in.wd[wd], in.path[path], in.dir[wd] = path, wd, info.IsDir()
	in.mu.Unlock()
	return nil
}

func (in *inotify) remove(path string) error {
	in.mu.Lock()
	wd, ok := in.path[path]
	if ok {
		delete(in.path, path)
		delete(in.wd, wd)
		delete(in.dir, wd)
	}
	in.mu.Unlock()
	if !ok {
		return &fs.PathError{Op: "fswatch remove", Path: path, Err: fs.ErrNotExist}
	}
	if _, err := syscall.InotifyRmWatch(int(in.f.Fd()), uint32(wd)); err != nil && err != syscall.EINVAL {
		return &fs.PathError{Op: "inotify_rm_watch", Path: path, Err: err}
	}
	return nil
}

func (in *inotify) close() error {
	return in.f.Close()
}

func (in *inotify) loop() {
	defer in.w.wg.Done()
	buf := make([]byte, 64<<10)
	moves := map[uint32]string{}
	for {
		n, err := in.f.Read(buf)
		if err != nil {
			if !errors.Is(err, os.ErrClosed) {
				in.w.fail(err)
			}
			return
		}
		clear(moves)
		for off := 0; off+syscall.SizeofInotifyEvent <= n; {
			wd := int(int32(binary.NativeEndian.Uint32(buf[off:])))
			mask := binary.NativeEndian.Uint32(buf[off+4:])
			cookie := binary.NativeEndian.Uint32(buf[off+8:])
			nlen := int(binary.NativeEndian.Uint32(buf[off+12:]))
			off += syscall.SizeofInotifyEvent
			if off+nlen > n {
				break
			}
			name := buf[off : off+nlen]
			off += nlen
			for i, c := range name {
				if c == 0 {
					name = name[:i]
					break
				}
			}
			in.handle(wd, mask, cookie, string(name), moves)
		}
	}
}

func (in *inotify) handle(wd int, mask, cookie uint32, name string, moves map[uint32]string) {
	if mask&syscall.IN_Q_OVERFLOW != 0 {
		in.w.fail(ErrOverflow)
		return
	}
	in.mu.Lock()
	base, ok := in.wd[wd]
	selfDir := in.dir[wd]
	in.mu.Unlock()
	if !ok {
		return // a watch we already removed
	}
	if mask&syscall.IN_IGNORED != 0 {
		in.mu.Lock()
		if in.path[base] == wd {
			delete(in.path, base)
		}
		delete(in.wd, wd)
		delete(in.dir, wd)
		in.mu.Unlock()
		return
	}
	full := base
	if name != "" {
		full = filepath.Join(base, name)
	}
	isDir := mask&syscall.IN_ISDIR != 0
	var ev Event
	switch {
	case mask&syscall.IN_CREATE != 0:
		ev = Event{Name: full, Op: Create, IsDir: isDir}
	case mask&syscall.IN_MOVED_TO != 0:
		ev = Event{Name: full, Op: Create, IsDir: isDir, From: moves[cookie]}
	case mask&syscall.IN_MOVED_FROM != 0:
		if len(moves) < 1024 {
			moves[cookie] = full
		}
		ev = Event{Name: full, Op: Rename, IsDir: isDir}
	case mask&syscall.IN_DELETE != 0:
		ev = Event{Name: full, Op: Remove, IsDir: isDir}
	case mask&syscall.IN_MODIFY != 0:
		ev = Event{Name: full, Op: Write, IsDir: isDir}
	case mask&syscall.IN_ATTRIB != 0:
		ev = Event{Name: full, Op: Chmod, IsDir: isDir || (name == "" && selfDir)}
	case mask&syscall.IN_DELETE_SELF != 0:
		ev = Event{Name: full, Op: Remove, IsDir: selfDir}
	case mask&syscall.IN_MOVE_SELF != 0:
		ev = Event{Name: full, Op: Rename, IsDir: selfDir}
	default:
		return
	}
	in.w.emit(ev)
}
