package filesync

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/rand"
	"path"
	"sort"
	"strings"
	"syscall"
	"time"
)

// memDisk is a file system in memory that can be odd in the ways real ones
// are, and lose power.
type memDisk struct {
	name   string
	fold   bool          // upper and lower case are one name
	noSwap bool          // no exchange
	tick   time.Duration // step of file times
	// sidecars makes a "._x" for every x, which is only to be seen.
	sidecars bool
	skew     time.Duration // how far its clock is off
	clock    func() time.Time
	free     int64 // bytes left; <0 is unlimited
	plain    bool  // no change times and file numbers, as on Windows
	// madeUp gives each spelling of a name another file number, as some FUSE
	// drivers do.
	madeUp bool

	root   *memNode
	nextID int
	// snaps are the trees that a power cut may leave: every state since
	// names were last made durable, oldest first.
	snaps []*memNode
	log   []string
}

type memNode struct {
	id           int
	kind         kind
	data         *memData
	mtime, ctime int64
	plain        bool // see memDisk
	madeUp       bool
	perm         fs.FileMode
	kids         map[string]*memNode
}

// memData is shared by all snapshots of a file.
type memData struct {
	b       []byte
	durable bool
	old     []byte // what is on disk when b is not
}

func newMemDisk(name string, clock func() time.Time) *memDisk {
	d := &memDisk{name: name, clock: clock, tick: 1, free: -1}
	d.root = d.node(kindDir)
	d.settle()
	return d
}

func (d *memDisk) time() int64 {
	t := d.clock().Add(d.skew).UnixNano()
	return t - t%int64(d.tick)
}

func (d *memDisk) node(k kind) *memNode {
	d.nextID++
	n := &memNode{plain: d.plain, madeUp: d.madeUp, id: d.nextID, kind: k, mtime: d.time(), ctime: d.time(), perm: 0o644}
	if k == kindDir {
		n.kids = map[string]*memNode{}
	}
	return n
}

func (n *memNode) clone() *memNode {
	c := *n
	if n.kids != nil {
		c.kids = make(map[string]*memNode, len(n.kids))
		for k, v := range n.kids {
			c.kids[k] = v.clone()
		}
	}
	return &c
}

// settle makes all names durable.
func (d *memDisk) settle() { d.snaps = []*memNode{d.root.clone()} }

func (d *memDisk) changed() { d.snaps = append(d.snaps, d.root.clone()) }

// powerCut leaves one of the possible states.
func (d *memDisk) powerCut(r *rand.Rand) {
	d.root = d.snaps[r.Intn(len(d.snaps))].clone()
	d.lose(d.root, r)
	d.settle()
}

func (d *memDisk) lose(n *memNode, r *rand.Rand) {
	if n.kind == kindFile && !n.data.durable {
		b := [][]byte{n.data.b, n.data.old, n.data.b[:len(n.data.b)/2]}[r.Intn(3)]
		n.data = &memData{b: b, durable: true}
	}
	for _, k := range n.kids {
		d.lose(k, r)
	}
}

// find returns the entry's own name in its folder, and the entry.
func (d *memDisk) entry(dir *memNode, name string) (string, *memNode) {
	if n := dir.kids[name]; n != nil {
		return name, n
	}
	if d.fold {
		for k, n := range dir.kids {
			if strings.EqualFold(k, name) {
				return k, n
			}
		}
	}
	return name, nil
}

func (d *memDisk) walk(p string) (*memNode, error) {
	n := d.root
	if p == "" {
		return n, nil
	}
	for _, name := range strings.Split(p, "/") {
		if n.kind != kindDir {
			return nil, syscall.ENOTDIR
		}
		if _, n = d.entry(n, name); n == nil {
			return nil, fs.ErrNotExist
		}
	}
	return n, nil
}

func (d *memDisk) at(p string) (dir *memNode, name string, n *memNode, err error) {
	dir, err = d.walk(dirOf(p))
	if err != nil {
		return nil, "", nil, err
	}
	if dir.kind != kindDir {
		return nil, "", nil, syscall.ENOTDIR
	}
	name, n = d.entry(dir, p[strings.LastIndexByte(p, '/')+1:])
	return dir, name, n, nil
}

func (n *memNode) node(name string) node {
	out := node{name: name, kind: n.kind, mtime: n.mtime, ctime: n.ctime, perm: n.perm, ref: n.id}
	if n.kind == kindFile {
		out.size = int64(len(n.data.b))
		out.id = uint64(n.id)
	}
	if n.plain {
		out.ctime, out.id = 0, 0
	}
	if n.madeUp {
		out.id, out.loose = 0, true
	}
	return out
}

// The Folder and tree methods.

func (d *memDisk) id() string                    { return d.name }
func (d *memDisk) open2() (tree, error)          { return memTree{d}, nil }
func (d *memDisk) overlaps(Folder) (bool, error) { return false, nil }
func (d *memDisk) contains(string) (bool, error) { return false, nil }

type memFolder struct{ *memDisk }

func (f memFolder) open() (tree, error) { return f.open2() }

type memTree struct{ d *memDisk }

func (t memTree) close() error { return nil }
func (t memTree) same(a, b node) bool {
	// An open file has no name.
	known := !t.d.madeUp || a.name == b.name || a.name == "" || b.name == ""
	return a.ref != nil && a.ref == b.ref && known
}
func (t memTree) checkName(string) error { return nil }

func (t memTree) warm(context.Context, []string) {}

func (t memTree) sidecars() bool { return t.d.sidecars }

func (t memTree) list(p string) ([]node, error) {
	n, err := t.d.walk(p)
	if err != nil {
		return nil, err
	}
	if n.kind != kindDir {
		return nil, syscall.ENOTDIR
	}
	var out []node
	for name, k := range n.kids {
		out = append(out, k.node(name))
		if t.d.sidecars && !strings.HasPrefix(name, "._") && n.kids["._"+name] == nil {
			out = append(out, t.d.sidecar(name))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out, nil
}

// sidecar is what macOS shows beside the file name. It may change at any
// time.
func (d *memDisk) sidecar(name string) node {
	return node{name: "._" + name, kind: kindFile, size: 4096, mtime: d.time(), ctime: d.time()}
}

func (t memTree) lstat(p string) (node, error) {
	n, err := t.d.walk(p)
	if name, ok := strings.CutPrefix(path.Base(p), "._"); ok && err != nil && t.d.sidecars {
		if _, err := t.d.walk(join(dirOf(p), name)); err == nil {
			return t.d.sidecar(name), nil
		}
	}
	if err != nil {
		return node{}, err
	}
	return n.node(p[strings.LastIndexByte(p, '/')+1:]), nil
}

func (t memTree) open(p string, want node) (source, error) {
	n, err := t.d.walk(p)
	if err != nil {
		return nil, err
	}
	if !n.node("").sameStamp(want) || n.kind != kindFile {
		return nil, ErrChanged
	}
	return &memSource{t: t, p: p, want: want, n: n}, nil
}

type memSource struct {
	t    memTree
	p    string
	want node
	n    *memNode
	off  int
}

func (s *memSource) Read(b []byte) (int, error) {
	if s.off >= len(s.n.data.b) {
		return 0, io.EOF
	}
	n := copy(b[:min(len(b), 3)], s.n.data.b[s.off:]) // small, so that edits get in between
	s.off += n
	return n, nil
}
func (s *memSource) Close() error { return nil }
func (s *memSource) unchanged() error {
	n, err := s.t.d.walk(s.p)
	if err != nil {
		return err
	}
	if n.id != s.n.id || !n.node("").sameStamp(s.want) {
		return ErrChanged
	}
	return nil
}

func (t memTree) create(p string, perm fs.FileMode, exact bool) (sink, error) {
	dir, name, n, err := t.d.at(p)
	if err != nil {
		return nil, err
	}
	if n != nil {
		return nil, fs.ErrExist
	}
	n = t.d.node(kindFile)
	n.data, n.perm = &memData{}, perm
	dir.kids[name] = n
	t.d.changed()
	return &memSink{t, n}, nil
}

type memSink struct {
	t memTree
	n *memNode
}

func (s *memSink) Write(b []byte) (int, error) {
	if s.t.d.free >= 0 {
		if s.t.d.free < int64(len(b)) {
			return 0, ErrDiskFull // each system has an error of its own for it
		}
		s.t.d.free -= int64(len(b))
	}
	s.n.data.b = append(s.n.data.b, b...)
	return len(b), nil
}
func (s *memSink) Close() error { return nil }
func (s *memSink) finish(mtime int64) error {
	s.n.mtime, s.n.ctime = mtime-mtime%int64(s.t.d.tick), s.t.d.time()
	s.t.d.changed()
	return nil
}
func (s *memSink) done() (node, error) { return s.n.node(""), nil }

func (t memTree) flush(files []io.Closer) []error {
	for _, f := range files {
		switch f := f.(type) {
		case *memSink:
			f.n.data.durable = true
			f.t.d.changed()
		case *memSource:
			f.n.data.durable = true
		default:
			panic("flush of another tree's file")
		}
	}
	return make([]error, len(files))
}

func (t memTree) volume(string) uint64 { return 0 }

func (t memTree) move(from, to string) error {
	d, a, n, err := t.d.at(from)
	if err != nil {
		return err
	}
	if n == nil {
		return fs.ErrNotExist
	}
	e, b, m, err := t.d.at(to)
	if err != nil {
		return err
	}
	if m != nil {
		return fs.ErrExist
	}
	delete(d.kids, a)
	e.kids[b] = n
	n.ctime = t.d.time()
	t.d.changed()
	return nil
}

func (t memTree) swap(p, q string) error {
	if t.d.noSwap {
		return errors.ErrUnsupported
	}
	d, a, n, err := t.d.at(p)
	if err != nil {
		return err
	}
	e, b, m, err := t.d.at(q)
	if err != nil {
		return err
	}
	if n == nil || m == nil {
		return fs.ErrNotExist
	}
	d.kids[a], e.kids[b] = m, n
	n.ctime, m.ctime = t.d.time(), t.d.time()
	t.d.changed()
	return nil
}

func (t memTree) remove(p string) error {
	d, name, n, err := t.d.at(p)
	if err != nil {
		return err
	}
	if n == nil {
		return fs.ErrNotExist
	}
	if n.kind == kindDir {
		return syscall.EISDIR
	}
	delete(d.kids, name)
	if t.d.free >= 0 {
		t.d.free += int64(len(n.data.b))
	}
	t.d.changed()
	return nil
}

func (t memTree) mkdir(p string, perm fs.FileMode) error {
	d, name, n, err := t.d.at(p)
	if err != nil {
		return err
	}
	if n != nil {
		return fs.ErrExist
	}
	d.kids[name] = t.d.node(kindDir)
	t.d.changed()
	return nil
}

func (t memTree) rmdir(p string) error {
	d, name, n, err := t.d.at(p)
	if err != nil {
		return err
	}
	if n == nil {
		return fs.ErrNotExist
	}
	if n.kind != kindDir {
		return syscall.ENOTDIR
	}
	if len(n.kids) > 0 {
		return ErrNotEmpty
	}
	delete(d.kids, name)
	t.d.changed()
	return nil
}

func (t memTree) clock(string) (int64, error) { return t.d.time(), nil }

func (t memTree) syncDirs(dirs []string) []error {
	errs := make([]error, len(dirs))
	for i, p := range dirs {
		errs[i] = t.syncDir(p)
	}
	return errs
}

func (t memTree) syncDir(p string) error {
	n, err := t.d.walk(p)
	if err != nil {
		return err
	}
	if n.kind != kindDir {
		return syscall.ENOTDIR
	}
	t.d.settle()
	return nil
}

// What a user does. Each is durable at once.

func (d *memDisk) write(p, data string, inPlace bool) error {
	defer d.settle()
	dir, name, n, err := d.at(p)
	if err != nil {
		return err
	}
	if n != nil && n.kind != kindFile {
		return syscall.EISDIR
	}
	if n == nil || !inPlace {
		n = d.node(kindFile)
		dir.kids[name] = n
	}
	n.data = &memData{b: []byte(data), durable: true}
	n.mtime, n.ctime = d.time(), d.time()
	return nil
}

func (d *memDisk) mkdir(p string) error { defer d.settle(); return memTree{d}.mkdir(p, 0o755) }

func (d *memDisk) removeAll(p string) error {
	defer d.settle()
	dir, name, n, err := d.at(p)
	if err != nil || n == nil {
		return err
	}
	delete(dir.kids, name)
	return nil
}

// holds reports whether m is n or below it.
func (n *memNode) holds(m *memNode) bool {
	if n == m {
		return true
	}
	for _, k := range n.kids {
		if k.holds(m) {
			return true
		}
	}
	return false
}

func (d *memDisk) rename(p, q string) error {
	defer d.settle()
	if strings.HasPrefix(q+"/", p+"/") {
		return syscall.EINVAL
	}
	dir, name, n, err := d.at(p)
	if err != nil || n == nil {
		return err
	}
	e, b, m, err := d.at(q)
	if err != nil {
		return err
	}
	if m != nil && m != n {
		return fs.ErrExist
	}
	if n.holds(e) {
		return syscall.EINVAL
	}
	delete(dir.kids, name)
	if m == n {
		b = q[strings.LastIndexByte(q, '/')+1:]
	}
	e.kids[b] = n
	n.ctime = d.time()
	return nil
}

// files returns the content of every file by path, with "/" for folders,
// without our own files unless all. The marker is never among them; see marks.
func (d *memDisk) files(all bool) map[string]string {
	out := map[string]string{}
	var walk func(p string, n *memNode)
	walk = func(p string, n *memNode) {
		for name, k := range n.kids {
			if _, _, ok := cutMark(name); ok || isReserved(name) && !all {
				continue
			}
			q := join(p, name)
			switch k.kind {
			case kindFile:
				out[q] = string(k.data.b)
			case kindDir:
				out[q+"/"] = ""
				walk(q, k)
			}
		}
	}
	walk("", d.root)
	return out
}

// marks returns the paths of all markers.
func (d *memDisk) marks() (list []string) {
	var walk func(p string, n *memNode)
	walk = func(p string, n *memNode) {
		for name, k := range n.kids {
			if _, _, ok := cutMark(name); ok {
				list = append(list, join(p, name))
			}
			walk(join(p, name), k)
		}
	}
	walk("", d.root)
	return list
}

func show(m map[string]string) string {
	var ks []string
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	var b strings.Builder
	for _, k := range ks {
		fmt.Fprintf(&b, "    %s = %q\n", k, m[k])
	}
	return b.String()
}
