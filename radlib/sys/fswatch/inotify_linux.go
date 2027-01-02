//go:build linux

package fswatch

import (
	"encoding/binary"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"syscall"
)

const inotifyMask = syscall.IN_CREATE | syscall.IN_DELETE | syscall.IN_MODIFY | syscall.IN_ATTRIB |
	syscall.IN_MOVED_FROM | syscall.IN_MOVED_TO | syscall.IN_DELETE_SELF | syscall.IN_MOVE_SELF

type inotify struct {
	w *Watcher
	f *os.File

	// inotify gives one watch descriptor per inode, so a second path to a
	// watched inode (a symlink, a bind mount, another spelling) shares the
	// first path's descriptor: wd lists every path added for it, events
	// are reported under each, and the kernel watch is removed only with
	// the last path.
	//
	// A descriptor follows its directory through a rename, so the paths
	// of a directory below a recursive root are renamed with it: see
	// moved and movedSelf (#523).
	mu   sync.Mutex
	wd   map[int][]string // watch descriptor -> watched paths
	path map[string]int
	dir  map[int]bool
	id   map[int]fileID // what each descriptor watches, to tell a name that no longer leads to it
	// names is what each watched directory holds, and whether an entry
	// is a directory: a rename over an entry is reported only as its
	// arrival, and Options.Debounce has to tell that from a new name.
	// Kept only with Debounce; nil for a directory that cannot be listed.
	names map[int]map[string]bool

	last move // the latest complete rename; only loop uses it
}

// move is a rename, from and to a name in a watched directory.
type move struct {
	fromWd, toWd     int
	fromName, toName string
}

// moveFrom is the source of a rename, kept to pair IN_MOVED_FROM with
// IN_MOVED_TO.
type moveFrom struct {
	wd   int
	name string
	full string // under the first path of wd
	read int    // the read of loop it came in, counted from 1; 0 until loop sets it
}

// moveReads is how many later reads of the inotify descriptor an unpaired
// IN_MOVED_FROM is kept for. The two halves of a rename are queued one
// after the other, but a read can end between them; a source that is
// still unpaired after this many reads was moved out of the watched tree.
const moveReads = 3

func newNative(w *Watcher) (backend, error) {
	fd, err := syscall.InotifyInit1(syscall.IN_CLOEXEC | syscall.IN_NONBLOCK)
	if err != nil {
		return nil, os.NewSyscallError("inotify_init1", err)
	}
	in := &inotify{w: w, f: os.NewFile(uintptr(fd), "inotify"),
		wd: map[int][]string{}, path: map[string]int{}, dir: map[int]bool{}, id: map[int]fileID{},
		names: map[int]map[string]bool{}}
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
	// Listed after the watch is on, so that no entry is missed.
	var names map[string]bool
	if in.w.merges && info.IsDir() {
		names = listNames(path)
	}
	in.mu.Lock()
	var stale int // a former watch of path (its inode was replaced), now unused
	if old, ok := in.path[path]; ok && old != wd {
		if in.dropPath(old, path) {
			stale = old
		}
	}
	if !slices.Contains(in.wd[wd], path) {
		in.wd[wd] = append(in.wd[wd], path)
	}
	in.path[path], in.dir[wd], in.id[wd] = wd, info.IsDir(), idOf(path, info)
	if in.names[wd] == nil && names != nil {
		in.names[wd] = names
	}
	in.mu.Unlock()
	if stale != 0 {
		syscall.InotifyRmWatch(int(in.f.Fd()), uint32(stale))
	}
	return nil
}

// listNames is the entries of a directory, each true when it is a
// directory itself; nil when it cannot be listed.
func listNames(dir string) map[string]bool {
	entries, err := readDir(dir)
	if err != nil {
		return nil
	}
	names := make(map[string]bool, len(entries))
	for _, e := range entries {
		names[e.Name()] = e.IsDir()
	}
	return names
}

// relist lists the watched directories again, after events were lost.
func (in *inotify) relist() {
	in.mu.Lock()
	dirs := make(map[int]string, len(in.names))
	for wd := range in.names {
		dirs[wd] = in.wd[wd][0]
	}
	in.mu.Unlock()
	for wd, dir := range dirs {
		names := listNames(dir)
		in.mu.Lock()
		if _, ok := in.wd[wd]; ok {
			in.names[wd] = names
		}
		in.mu.Unlock()
	}
}

// note keeps the names of wd's directory after an event for name, and
// returns what a rename to name replaced. in.mu is held.
func (in *inotify) note(wd int, mask uint32, name string) over {
	if !in.w.merges || !in.dir[wd] || name == "" {
		return overNothing
	}
	names := in.names[wd]
	if names == nil {
		// Not known: as if something was there, which at worst reports
		// a new file as written.
		if mask&syscall.IN_MOVED_TO != 0 {
			return overFile
		}
		return overNothing
	}
	o := overNothing
	switch {
	case mask&syscall.IN_MOVED_TO != 0:
		if dir, ok := names[name]; ok && dir {
			o = overDir
		} else if ok {
			o = overFile
		}
		names[name] = mask&syscall.IN_ISDIR != 0
	case mask&syscall.IN_CREATE != 0:
		names[name] = mask&syscall.IN_ISDIR != 0
	case mask&(syscall.IN_DELETE|syscall.IN_MOVED_FROM) != 0:
		delete(names, name)
	}
	return o
}

// dropPath removes path from wd's list and reports whether wd has no
// paths left (and so was forgotten). in.mu is held.
func (in *inotify) dropPath(wd int, path string) bool {
	ps := slices.DeleteFunc(in.wd[wd], func(p string) bool { return p == path })
	if len(ps) > 0 {
		in.wd[wd] = ps
		return false
	}
	in.forget(wd)
	return true
}

// forget drops what is known about wd. in.mu is held.
func (in *inotify) forget(wd int) {
	delete(in.wd, wd)
	delete(in.dir, wd)
	delete(in.id, wd)
	delete(in.names, wd)
}

// cutTree reports whether p is dir or lies below it, and returns p
// without dir: "" or a separator and the rest.
func cutTree(p, dir string) (string, bool) {
	if p == dir || below(p, dir) {
		return p[len(dir):], true
	}
	return "", false
}

// rmWatches ends the kernel watches of descriptors that have no path
// left. in.mu is not held.
func (in *inotify) rmWatches(wds []int) {
	for _, wd := range wds {
		syscall.InotifyRmWatch(int(in.f.Fd()), uint32(wd))
	}
}

// dropTree stops watching everything below dir, and dir itself when
// self is set.
func (in *inotify) dropTree(dir string, self bool) {
	var stale []int
	in.mu.Lock()
	for p, wd := range in.path {
		if (self && p == dir) || below(p, dir) {
			delete(in.path, p)
			if in.dropPath(wd, p) {
				stale = append(stale, wd)
			}
		}
	}
	in.mu.Unlock()
	in.rmWatches(stale)
}

func (in *inotify) removeUnder(path string) { in.dropTree(path, false) }

// moved follows a directory that was renamed from name mf.name in the
// directory of mf.wd to name in the directory of wd, whose paths are
// bases. The descriptors of the directory and of everything watched
// below it stay with their inodes, so their paths are renamed instead
// of being added a second time: otherwise every later event would be
// reported under the old name too. Only paths below a recursive root are
// followed; one that ends up below none is no longer watched. A
// directory given to Add or AddRecursive keeps the name it was given.
func (in *inotify) moved(mf moveFrom, wd int, bases []string, name string) {
	fromBases := bases
	if mf.wd != wd {
		in.mu.Lock()
		fromBases = slices.Clone(in.wd[mf.wd])
		in.mu.Unlock()
	}
	var olds, news []string
	for _, b := range fromBases {
		if p := filepath.Join(b, mf.name); in.w.belowRecursive(p) {
			olds = append(olds, p)
		}
	}
	for _, b := range bases {
		if p := filepath.Join(b, name); in.w.belowRecursive(p) {
			news = append(news, p)
		}
	}
	if len(olds) == 0 {
		return
	}
	type sub struct {
		wd   int
		rest string // the path below the moved directory, "" for itself
	}
	var subs []sub
	touched := map[int]bool{}
	unlist := func(wd int, p string) {
		in.wd[wd] = slices.DeleteFunc(in.wd[wd], func(q string) bool { return q == p })
		touched[wd] = true
	}
	in.mu.Lock()
	for p, pwd := range in.path {
		for _, old := range olds {
			if rest, ok := cutTree(p, old); ok {
				subs = append(subs, sub{pwd, rest})
				delete(in.path, p)
				unlist(pwd, p)
				break
			}
		}
	}
	for _, s := range subs {
		for _, n := range news {
			p := n + s.rest
			if cur, ok := in.path[p]; ok && cur != s.wd {
				unlist(cur, p) // the directory that had this name was replaced
			}
			if !slices.Contains(in.wd[s.wd], p) {
				in.wd[s.wd] = append(in.wd[s.wd], p)
			}
			in.path[p] = s.wd
		}
	}
	var stale []int
	for wd := range touched {
		if len(in.wd[wd]) == 0 {
			in.forget(wd)
			stale = append(stale, wd)
		}
	}
	in.mu.Unlock()
	in.rmWatches(stale)
}

// movedSelf handles IN_MOVE_SELF for wd, whose paths are bases, and
// returns the paths to report as renamed. A path below a recursive root
// is not reported when its parent is watched, because the parent's
// event for the move was: after moved, the path is the directory's new
// name and a Rename for it would be wrong. A path that no longer leads
// to the directory was not followed by moved (the directory left the
// watched tree, or the two halves of the move came in separate reads);
// it is dropped with everything below it.
func (in *inotify) movedSelf(wd int, bases []string) []string {
	var report []string
	for _, p := range bases {
		if !in.w.belowRecursive(p) {
			report = append(report, p)
			continue
		}
		in.mu.Lock()
		_, parent := in.path[filepath.Dir(p)]
		id := in.id[wd]
		in.mu.Unlock()
		if !parent {
			report = append(report, p)
		}
		if fi, err := os.Stat(p); err != nil || idOf(p, fi) != id {
			in.dropTree(p, true)
		}
	}
	return report
}

func (in *inotify) remove(path string) error {
	in.mu.Lock()
	wd, ok := in.path[path]
	last := false
	if ok {
		delete(in.path, path)
		last = in.dropPath(wd, path)
	}
	in.mu.Unlock()
	if !ok {
		return &fs.PathError{Op: "fswatch remove", Path: path, Err: fs.ErrNotExist}
	}
	if !last {
		return nil // other paths still use the watch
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
	moves := map[uint32]moveFrom{}
	for read := 1; ; read++ {
		n, err := in.f.Read(buf)
		if err != nil {
			if !errors.Is(err, os.ErrClosed) {
				in.w.fail(err)
			}
			return
		}
		for c, mf := range moves {
			if read-mf.read > moveReads {
				delete(moves, c)
			}
		}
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
		for c, mf := range moves {
			if mf.read == 0 {
				mf.read = read
				moves[c] = mf
			}
		}
	}
}

func (in *inotify) handle(wd int, mask, cookie uint32, name string, moves map[uint32]moveFrom) {
	if mask&syscall.IN_Q_OVERFLOW != 0 {
		in.relist()
		in.w.fail(ErrOverflow)
		return
	}
	in.mu.Lock()
	bases := slices.Clone(in.wd[wd])
	selfDir := in.dir[wd]
	var o over
	if len(bases) > 0 {
		o = in.note(wd, mask, name)
	}
	in.mu.Unlock()
	if len(bases) == 0 {
		return // a watch we already removed
	}
	if mask&syscall.IN_IGNORED != 0 {
		in.mu.Lock()
		for _, base := range bases {
			if in.path[base] == wd {
				delete(in.path, base)
			}
		}
		in.forget(wd)
		in.mu.Unlock()
		return
	}
	switch {
	case mask&syscall.IN_MOVED_FROM != 0:
		if len(moves) < 1024 {
			moves[cookie] = moveFrom{wd: wd, name: name, full: filepath.Join(bases[0], name)}
		}
	case mask&syscall.IN_MOVED_TO != 0 && mask&syscall.IN_ISDIR != 0:
		if mf, ok := moves[cookie]; ok {
			in.moved(mf, wd, bases, name)
		}
	case mask&syscall.IN_MOVE_SELF != 0:
		bases = in.movedSelf(wd, bases)
	}
	if mf, ok := moves[cookie]; ok && mask&syscall.IN_MOVED_TO != 0 {
		m := move{mf.wd, wd, mf.name, name}
		if in.last == (move{m.toWd, m.fromWd, m.toName, m.fromName}) {
			in.exchanged(m)
			m = move{}
		}
		in.last = m
	}
	for _, base := range bases {
		in.emit(base, wd, o, mask, cookie, name, selfDir, moves)
	}
	if mask&syscall.IN_MOVED_TO != 0 {
		delete(moves, cookie) // paired; the cookie is not used again
	}
}

// exchanged is called for m, which is the way back of the rename before
// it. The two can be one exchange of two names (renameat2), which the
// kernel reports as if the second file had been renamed over and then
// away. If there still is a file with that name, exchanged reports it.
func (in *inotify) exchanged(m move) {
	in.mu.Lock()
	bases, tos := slices.Clone(in.wd[m.fromWd]), slices.Clone(in.wd[m.toWd])
	in.mu.Unlock()
	if len(bases) == 0 || len(tos) == 0 {
		return
	}
	fi, err := os.Lstat(filepath.Join(bases[0], m.fromName))
	if err != nil {
		return
	}
	in.mu.Lock()
	if names := in.names[m.fromWd]; names != nil {
		names[m.fromName] = fi.IsDir()
	}
	in.mu.Unlock()
	for _, base := range bases {
		ev := Event{Name: filepath.Join(base, m.fromName), Op: Create, IsDir: fi.IsDir()}
		if in.w.merges {
			// The debouncer makes a trade of it. Event by event it would
			// say that the file came back from where it has just gone.
			if ev.From = filepath.Join(tos[0], m.toName); m.fromWd == m.toWd {
				ev.From = filepath.Join(base, m.toName)
			}
		}
		in.w.emit(ev)
	}
}

// emit reports one inotify event under base, one of the paths of wd.
func (in *inotify) emit(base string, wd int, o over, mask, cookie uint32, name string, selfDir bool, moves map[uint32]moveFrom) {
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
		// A rename inside one watched folder is reported under the same
		// path on both sides.
		from := ""
		if mf, ok := moves[cookie]; ok {
			from = mf.full
			if mf.wd == wd {
				from = filepath.Join(base, mf.name)
			}
		}
		in.w.emitOver(Event{Name: full, Op: Create, IsDir: isDir, From: from}, o)
		return
	case mask&syscall.IN_MOVED_FROM != 0:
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
