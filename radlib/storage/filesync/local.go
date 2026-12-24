package filesync

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

// DirOptions configure Dir. A nil *DirOptions means all defaults.
type DirOptions struct {
	// ID names the folder in the state file. Empty means its absolute
	// path. Set it for a folder whose path changes, such as one on a
	// removable drive that gets another drive letter. It must name this
	// one folder for sure, so take it from the drive itself (its volume
	// ID, or a file the app put there) and not from the place it is
	// mounted at: to the state of another folder, files look deleted or
	// changed. A sync stops then (see DeleteError.Unmarked), but it cannot
	// say what is right.
	ID string
}

// localFolder is a Folder made by Dir.
type localFolder struct {
	path string
	name string
	info fs.FileInfo
}

// Dir returns the local folder at path, which must exist. If path is a
// symbolic link to a folder, that folder is used.
func Dir(path string, opt *DirOptions) (Folder, error) {
	abs, err := filepath.Abs(path)
	if err == nil {
		abs, err = filepath.EvalSymlinks(abs)
	}
	if err != nil {
		return nil, fmt.Errorf("filesync: %w", err)
	}
	fi, err := os.Stat(abs)
	if err != nil {
		return nil, fmt.Errorf("filesync: %w", err)
	}
	if !fi.IsDir() {
		return nil, fmt.Errorf("filesync: %s is not a folder", path)
	}
	f := &localFolder{path: abs, name: "path:" + abs, info: fi}
	if opt != nil && opt.ID != "" {
		f.name = "id:" + opt.ID
	}
	return f, nil
}

func (f *localFolder) id() string { return f.name }

func (f *localFolder) overlaps(o Folder) (bool, error) {
	g, ok := o.(*localFolder)
	if !ok {
		return false, nil
	}
	in, err := f.holds(g.path)
	if in || err != nil {
		return in, err
	}
	return g.holds(f.path)
}

// contains reports whether the file at path is or would be in f, however
// it is reached.
func (f *localFolder) contains(path string) (bool, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return false, fmt.Errorf("filesync: %w", err)
	}
	// The file itself may be a link, or not exist yet.
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		abs = real
	}
	dir, err := filepath.EvalSymlinks(filepath.Dir(abs))
	if err != nil {
		return false, fmt.Errorf("filesync: %w", err)
	}
	return f.holds(dir)
}

// holds reports whether the folder dir, a path without links, is f or
// inside it.
func (f *localFolder) holds(dir string) (bool, error) {
	for {
		fi, err := os.Stat(dir)
		if err != nil {
			return false, fmt.Errorf("filesync: %w", err)
		}
		if os.SameFile(fi, f.info) {
			return true, nil
		}
		up := filepath.Dir(dir)
		if up == dir {
			return false, nil
		}
		dir = up
	}
}

func (f *localFolder) open() (tree, error) {
	r, err := os.OpenRoot(f.path)
	if err != nil {
		return nil, err
	}
	return &local{root: r, path: f.path, stable: make(map[uint64]bool), lazy: make(map[string]bool), wait: 20 * time.Second}, nil
}

// local is the tree of a local folder. Every call walks down from the open
// top folder without following links, so that a link put in the way cannot
// lead it elsewhere.
type local struct {
	root *os.Root
	path string
	// stable says, by device, whether file numbers there can be relied on.
	stable map[uint64]bool
	// lazy says, by the folder's path, whether moves in it wait for
	// syncDirs to become durable, on Windows. See movesWait.
	lazy map[string]bool
	// wait is how long this run may still wait for files that other
	// programs hold, on Windows.
	wait time.Duration
}

func (l *local) close() error { return l.root.Close() }

// folder is an open folder. path is where it was found, for the systems
// where some calls need one.
type folder struct {
	root *os.Root
	path string
	top  bool
	wait *time.Duration // see local
	lazy map[string]bool
}

func (d *folder) close() {
	if !d.top {
		d.root.Close()
	}
}

func (l *local) folder(p string) (*folder, error) {
	d := &folder{root: l.root, path: l.path, top: true, wait: &l.wait, lazy: l.lazy}
	if p == "" {
		return d, nil
	}
	for _, name := range strings.Split(p, "/") {
		next, err := d.sub(name)
		d.close()
		if err != nil {
			return nil, err
		}
		d = next
	}
	return d, nil
}

func (d *folder) sub(name string) (*folder, error) {
	fi, err := d.root.Lstat(name)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(d.path, name)
	if !fi.IsDir() {
		return nil, &fs.PathError{Op: "open", Path: path, Err: syscall.ENOTDIR}
	}
	r, err := d.root.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	now, err := r.Stat(".")
	if err == nil && !os.SameFile(fi, now) {
		err = ErrChanged
	}
	if err != nil {
		r.Close()
		return nil, err
	}
	return &folder{root: r, path: path, wait: d.wait, lazy: d.lazy}, nil
}

// in opens the folder of p and returns it with p's name in it.
func (l *local) in(p string) (*folder, string, error) {
	d, err := l.folder(dirOf(p))
	return d, p[strings.LastIndexByte(p, '/')+1:], err
}

// nodeOf describes the file name in the folder r, or the open file f.
func (l *local) nodeOf(name string, fi fs.FileInfo, r *os.Root, f *os.File) node {
	n := node{name: name, size: fi.Size(), mtime: fi.ModTime().UnixNano(), ctime: changeTime(fi), perm: fi.Mode().Perm(), ref: fi}
	switch m := fi.Mode(); {
	case m.IsRegular():
		n.kind = kindFile
		if dev, ino := fileNumber(fi); ino != 0 {
			ok, asked := l.stable[dev]
			if !asked {
				if f == nil {
					if d, err := r.Open("."); err == nil {
						f = d
						defer d.Close()
					}
				}
				ok = f != nil && stableNumbers(f)
				l.stable[dev] = ok
			}
			if ok {
				n.id = ino
			}
		}
	case m.IsDir():
		n.kind, n.size = kindDir, 0
	case m&fs.ModeSymlink != 0:
		n.kind = kindLink
	default:
		n.kind = kindSpecial
	}
	return n
}

func (l *local) list(p string) ([]node, error) {
	d, err := l.folder(p)
	if err != nil {
		return nil, err
	}
	defer d.close()
	f, err := d.root.Open(".")
	if err != nil {
		return nil, err
	}
	names, err := f.Readdirnames(-1)
	f.Close()
	if err != nil {
		return nil, err
	}
	out := make([]node, 0, len(names))
	for _, name := range names {
		fi, err := lstatIn(d.root, name)
		if err != nil {
			// Gone again, or unreadable. The caller must know that there
			// was something.
			out = append(out, node{name: name, err: err})
			continue
		}
		out = append(out, l.nodeOf(name, fi, d.root, nil))
	}
	return out, nil
}

func (l *local) lstat(p string) (node, error) {
	if p == "" {
		fi, err := l.root.Stat(".")
		if err != nil {
			return node{}, err
		}
		return l.nodeOf("", fi, l.root, nil), nil
	}
	d, name, err := l.in(p)
	if err != nil {
		return node{}, err
	}
	defer d.close()
	fi, err := lstatIn(d.root, name)
	if err != nil {
		return node{}, err
	}
	return l.nodeOf(name, fi, d.root, nil), nil
}

func (l *local) same(a, b node) bool {
	x, ok := a.ref.(fs.FileInfo)
	y, ok2 := b.ref.(fs.FileInfo)
	return ok && ok2 && os.SameFile(x, y)
}

func (l *local) open(p string, want node) (source, error) {
	d, name, err := l.in(p)
	if err != nil {
		return nil, err
	}
	defer d.close()
	fi, err := lstatIn(d.root, name)
	if err != nil {
		return nil, err
	}
	if n := l.nodeOf(name, fi, d.root, nil); n.kind != kindFile || !n.sameStamp(want) {
		return nil, ErrChanged
	}
	f, err := d.root.OpenFile(name, os.O_RDONLY|openFlags, 0)
	if err != nil {
		return nil, err
	}
	now, err := f.Stat()
	if err == nil && (!now.Mode().IsRegular() || !os.SameFile(fi, now)) {
		err = ErrChanged
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return &localSource{File: f, l: l, p: p, want: l.nodeOf(name, fi, d.root, f)}, nil
}

type localSource struct {
	*os.File
	l    *local
	p    string
	want node
}

func (s *localSource) unchanged() error {
	fi, err := s.Stat()
	if err != nil {
		return err
	}
	if !s.l.nodeOf("", fi, nil, s.File).sameStamp(s.want) {
		return ErrChanged
	}
	n, err := s.l.lstat(s.p)
	if err != nil {
		return err
	}
	if !n.sameStamp(s.want) || !s.l.same(n, s.want) {
		return ErrChanged
	}
	return nil
}

func (l *local) create(p string, perm fs.FileMode, exact bool) (sink, error) {
	d, name, err := l.in(p)
	if err != nil {
		return nil, err
	}
	defer d.close()
	s := &localSink{l: l, exact: exact, perm: perm}
	if exact {
		perm = 0o600
	}
	s.File, err = d.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, createPerm(perm))
	if err != nil {
		return nil, full(err)
	}
	return s, nil
}

type localSink struct {
	*os.File
	l     *local
	exact bool
	perm  fs.FileMode
}

func (s *localSink) Write(b []byte) (int, error) {
	n, err := s.File.Write(b)
	return n, full(err)
}

func (s *localSink) finish(mtime int64) error {
	if s.exact {
		if err := s.Chmod(s.perm); err != nil && !errors.Is(err, errors.ErrUnsupported) && !errors.Is(err, fs.ErrPermission) {
			return err
		}
	}
	setModTime(s.File, time.Unix(0, mtime)) // where the file system can
	return nil
}

func (s *localSink) done() (node, error) {
	fi, err := s.Stat()
	if err != nil {
		s.Close()
		return node{}, err
	}
	return s.l.nodeOf("", fi, nil, s.File), full(s.Close())
}

func (l *local) flush(files []io.Closer) []error {
	list := make([]flushFile, len(files))
	for i, f := range files {
		switch f := f.(type) {
		case *localSink:
			list[i] = flushFile{f.File, f.Sync}
		case *localSource:
			list[i] = flushFile{f.File, func() error { return syncRead(f.File) }}
		}
	}
	errs := flushAll(list)
	for i := range errs {
		errs[i] = full(errs[i])
	}
	return errs
}

// flushFile is an open file or folder, and what makes it durable.
type flushFile struct {
	*os.File
	sync func() error
}

// maxFlush is how many folders are open at once to be flushed, and how
// many flushes run at once where that is what helps.
const (
	maxFlush = 64
	flushers = 8
)

// flushEach flushes the files at the same time. Systems do much of the work
// of flushes that wait for each other only once.
func flushEach(list []flushFile) []error {
	errs := make([]error, len(list))
	next := make(chan int)
	var wg sync.WaitGroup
	for range min(flushers, len(list)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				errs[i] = list[i].sync()
			}
		}()
	}
	for i := range list {
		next <- i
	}
	close(next)
	wg.Wait()
	return errs
}

// two opens the folders of two paths.
func (l *local) two(p, q string, fn func(d *folder, a string, e *folder, b string) error) error {
	d, a, err := l.in(p)
	if err != nil {
		return err
	}
	defer d.close()
	e, b := d, q[strings.LastIndexByte(q, '/')+1:]
	if dirOf(p) != dirOf(q) {
		if e, b, err = l.in(q); err != nil {
			return err
		}
		defer e.close()
	}
	return fn(d, a, e, b)
}

func (l *local) move(from, to string) error {
	return l.two(from, to, func(d *folder, a string, e *folder, b string) error {
		err := respelled(d, a, func(a string) error { return moveNoReplace(d, a, e, b) })
		if isCrossDevice(err) {
			err = fmt.Errorf("%w: %w", errCrossDevice, err)
		}
		return full(linkError("rename", d, a, e, b, err))
	})
}

func (l *local) swap(p, q string) error {
	return l.two(p, q, func(d *folder, a string, e *folder, b string) error {
		return linkError("swap", d, a, e, b, exchange(d, a, e, b))
	})
}

func linkError(op string, d *folder, a string, e *folder, b string, err error) error {
	if err == nil {
		return nil
	}
	return &os.LinkError{Op: op, Old: filepath.Join(d.path, a), New: filepath.Join(e.path, b), Err: err}
}

func (l *local) remove(p string) error {
	d, name, err := l.in(p)
	if err != nil {
		return err
	}
	defer d.close()
	if err := respelled(d, name, func(name string) error { return unlink(d, name) }); err != nil {
		return &fs.PathError{Op: "remove", Path: filepath.Join(d.path, name), Err: err}
	}
	return nil
}

func (l *local) mkdir(p string, perm fs.FileMode) error {
	d, name, err := l.in(p)
	if err != nil {
		return err
	}
	defer d.close()
	return full(d.root.Mkdir(name, perm))
}

func (l *local) rmdir(p string) error {
	d, name, err := l.in(p)
	if err != nil {
		return err
	}
	defer d.close()
	err = respelled(d, name, func(name string) error { return removeDir(d, name) })
	if err == nil {
		return nil
	}
	if isNotEmpty(err) {
		return ErrNotEmpty
	}
	return &fs.PathError{Op: "rmdir", Path: filepath.Join(d.path, name), Err: err}
}

func (l *local) syncDirs(dirs []string) []error {
	errs := make([]error, len(dirs))
	var open []flushFile
	var at []int // their places in dirs
	flush := func() {
		for k, err := range flushAll(open) {
			errs[at[k]] = err
			open[k].Close()
		}
		open, at = nil, nil
	}
	for i, p := range dirs {
		f, err := l.openFolder(p)
		if isTooManyOpen(err) {
			flush()
			f, err = l.openFolder(p)
		}
		if err != nil {
			if !l.needNotSync(p, err) {
				errs[i] = err
			}
			continue
		}
		if f == nil {
			continue
		}
		open, at = append(open, flushFile{f, func() error { return syncFolder(f) }}), append(at, i)
		if len(open) == maxFlush {
			flush()
		}
	}
	flush()
	return errs
}

// openFolder opens a folder for syncDirs, or returns nil if what happened in
// it is durable already.
func (l *local) openFolder(p string) (*os.File, error) {
	d, err := l.folder(p)
	if err != nil {
		return nil, err
	}
	defer d.close()
	return openForSync(d)
}

func (l *local) volume(dir string) uint64 {
	n, err := l.lstat(dir)
	if err != nil {
		return 0
	}
	fi, ok := n.ref.(fs.FileInfo)
	if !ok {
		return 0
	}
	dev, _ := fileNumber(fi)
	return dev
}

func (l *local) clock(name string) (int64, error) {
	s, err := l.create(name, 0o600, true)
	if err != nil {
		return 0, err
	}
	fi, err := s.(*localSink).Stat()
	s.Close()
	if rerr := l.remove(name); err == nil {
		err = rerr
	}
	if err != nil {
		return 0, err
	}
	return fi.ModTime().UnixNano(), nil
}

func (l *local) checkName(name string) error { return checkName(name) }

func (l *local) sidecars() bool {
	f, err := l.root.Open(".")
	if err != nil {
		return false // the scan will say so
	}
	defer f.Close()
	return makesSidecars(f)
}

// full marks an error that means that the disk is full.
func full(err error) error {
	if err != nil && isFull(err) {
		return fmt.Errorf("%w: %w", ErrDiskFull, err)
	}
	return err
}

// moveChecked renames where the system cannot refuse to replace: it makes a
// second link, which never replaces anything, and removes the first. On
// file systems without links, and for folders, it looks first and then
// renames, so something that appears in between is replaced.
func moveChecked(d *folder, a string, e *folder, b string) error {
	fi, err := d.root.Lstat(a)
	if err != nil {
		return err
	}
	if fi.Mode().IsRegular() {
		err := link(d, a, e, b)
		if err == nil {
			return unlink(d, a)
		}
		if errors.Is(err, fs.ErrExist) || errors.Is(err, fs.ErrNotExist) || isCrossDevice(err) || isFull(err) {
			return err
		}
	}
	if _, err := e.root.Lstat(b); err == nil {
		return fs.ErrExist
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return rename(d, a, e, b)
}
