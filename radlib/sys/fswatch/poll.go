package fswatch

import (
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// entry is what a scan remembers about a file.
type entry struct {
	size  int64
	mtime int64
	mode  fs.FileMode
	id    fileID
	dir   bool
}

// root is a watched path and its last known contents.
type root struct {
	path string
	dir  bool
	snap map[string]entry // by name; a watched file has one entry named ""

	// failing is since when scans have failed with a transient error,
	// zero while they do not; reported is set once that went to Errors.
	failing  time.Time
	reported bool
}

// fallbackPollInterval is how often the native backend polls where the
// system has no notification API it uses, and where Windows cannot watch
// a directory (some network and virtual drives).
const fallbackPollInterval = 500 * time.Millisecond

// transientReportAfter is how long a root that will be scanned again must
// keep failing with a transient error before that is reported (#170): a
// file deleted while a virus scanner holds it cannot be read until the
// scanner lets go. A variable so tests can change it.
var transientReportAfter = 2 * time.Second

// reuseIDs makes scans keep the identity of an entry whose name, size,
// modification time and mode are unchanged instead of reading it again. It
// is on where reading an identity costs opening the file (idCostly); a
// variable so tests on other systems can exercise it.
var reuseIDs = idCostly

// entryID is readID as scans call it, a variable so that tests can rename
// a file between its listing and the reading of its identity.
var entryID = readID

// statEntry describes the file at path. prev is what the last scan saw under
// the same name, if anything. gone reports that the name no longer named
// anything when its identity was to be read: the file was renamed or
// removed since it was listed, and e has no identity.
func statEntry(path string, info fs.FileInfo, prev entry, hadPrev bool) (e entry, gone bool) {
	e = entry{size: info.Size(), mtime: info.ModTime().UnixNano(), mode: info.Mode(), dir: info.IsDir()}
	if reuseIDs && hadPrev && prev.id.valid() && prev.size == e.size && prev.mtime == e.mtime &&
		prev.mode == e.mode && prev.dir == e.dir {
		e.id = prev.id
	} else {
		e.id, gone = entryID(path, info)
	}
	return e, gone
}

// scanRoot reads the current contents of a root. old is the previous scan,
// or nil. With once, a transient error is not tried again here: the
// caller has the next try.
func scanRoot(path string, wantDir bool, old map[string]entry, once bool) (map[string]entry, error) {
	try := retryTransient
	if once {
		try = func(op func() error) error { return op() }
	}
	if !wantDir {
		var info fs.FileInfo
		err := try(func() (err error) {
			info, err = os.Lstat(path)
			return err
		})
		if err != nil {
			return nil, err
		}
		prev, ok := old[""]
		e, gone := statEntry(path, info, prev, ok)
		if gone && ok {
			e.id = prev.id // the next look sees what became of it
		}
		return map[string]entry{"": e}, nil
	}
	return wholeScan(old, func() (map[string]entry, bool, error) {
		var des []os.DirEntry
		err := try(func() (err error) {
			des, err = scanDir(path)
			return err
		})
		if err != nil {
			return nil, false, err
		}
		m := make(map[string]entry, len(des))
		vanished := false
		for _, d := range des {
			info, err := d.Info()
			if err != nil {
				vanished = true // removed or renamed since the listing
				continue
			}
			prev, ok := old[d.Name()]
			e, gone := statEntry(filepath.Join(path, d.Name()), info, prev, ok)
			if gone {
				// Kept without its identity, the entry could not be
				// paired with its new name, and the rename would be
				// reported as a removal (#612).
				vanished = true
				if ok {
					e.id = prev.id
				}
			}
			m[d.Name()] = e
		}
		// A listing is read through a handle, which goes with its
		// directory when that is renamed: entries that had left it for
		// somewhere else by then are not listed. If the path is gone,
		// what was read says nothing about it (#612).
		if old != nil && !maps.Equal(old, m) {
			if _, err := os.Stat(path); os.IsNotExist(err) {
				return nil, false, err
			}
		}
		return m, vanished, nil
	})
}

// scanDir is listDir as scanRoot calls it, a variable so that tests can
// rename a directory while it is being listed.
var scanDir = listDir

// rescanRoot is scanRoot as rescan calls it, a variable so that tests can
// make it fail.
var rescanRoot = scanRoot

// maxRescans bounds how often wholeScan reads a directory again.
const maxRescans = 2

// wholeScan returns a scan of a directory that no rename cut in two, as far
// as it can tell. A scan is not atomic: a file renamed while it runs can
// show under its old name, under both names or under neither, and diff
// then sees a removal and a creation in different scans, not a rename. So
// a scan is made again, at most maxRescans times, when an entry vanished
// after it was listed (vanished) or when two names have become the same
// file. The latter is also what a new hard link looks like, which costs
// extra scans only when it is made. old is the previous scan, nil for the
// first one, which has no hard link to notice.
func wholeScan(old map[string]entry, scan func() (m map[string]entry, vanished bool, err error)) (map[string]entry, error) {
	for try := 0; ; try++ {
		m, vanished, err := scan()
		if err != nil || try == maxRescans || !vanished && (old == nil || !newlyShared(old, m)) {
			return m, err
		}
	}
}

// newlyShared reports whether two names in cur are one file and were not
// in old.
func newlyShared(old, cur map[string]entry) bool {
	names := make(map[fileID]string, len(cur))
	for n, e := range cur {
		if !e.id.valid() {
			continue
		}
		if m, ok := names[e.id]; ok && (old[n].id != e.id || old[m].id != e.id) {
			return true
		}
		names[e.id] = n
	}
	return false
}

// diff turns two snapshots into events, with names relative to the root.
func diff(old, cur map[string]entry) []Event {
	var removed, created []string
	var out []Event
	for n, o := range old {
		c, ok := cur[n]
		switch {
		case !ok:
			removed = append(removed, n)
		case o.id.valid() && c.id.valid() && o.id != c.id, o.dir != c.dir || o.mode&fs.ModeType != c.mode&fs.ModeType:
			removed = append(removed, n)
			created = append(created, n)
		default:
			var op Op
			if o.size != c.size || o.mtime != c.mtime {
				op |= Write
			}
			if o.mode != c.mode {
				op |= Chmod
			}
			if op != 0 && !c.dir {
				out = append(out, Event{Name: n, Op: op})
			} else if op&Chmod != 0 {
				out = append(out, Event{Name: n, Op: Chmod, IsDir: true})
			}
		}
	}
	for n := range cur {
		if _, ok := old[n]; !ok {
			created = append(created, n)
		}
	}
	sort.Strings(removed)
	sort.Strings(created)
	// Pair a disappearance and an appearance of the same file as a rename.
	byID := map[fileID]string{}
	for _, n := range removed {
		if id := old[n].id; id.valid() {
			byID[id] = n
		}
	}
	used := map[string]bool{}
	var creates []Event
	for _, n := range created {
		c := cur[n]
		if from, ok := byID[c.id]; ok && c.id.valid() && !used[from] && from != n {
			used[from] = true
			out = append(out, Event{Name: from, Op: Rename, IsDir: old[from].dir})
			creates = append(creates, Event{Name: n, Op: Create, IsDir: c.dir, From: from})
			continue
		}
		creates = append(creates, Event{Name: n, Op: Create, IsDir: c.dir})
	}
	for _, n := range removed {
		if !used[n] {
			out = append(out, Event{Name: n, Op: Remove, IsDir: old[n].dir})
		}
	}
	out = append(out, creates...)
	sort.SliceStable(out, func(i, j int) bool { return rank(out[i]) < rank(out[j]) })
	return out
}

// rank orders events so that a rename's old name comes before its new one and
// removals before creations.
func rank(e Event) int {
	switch {
	case e.Op&Rename != 0:
		return 0
	case e.Op&Remove != 0:
		return 1
	case e.Op&Create != 0:
		return 3
	}
	return 2
}

// leftDirs lists the directories of a root's old listing that are not in
// the new one under the same name: removed, renamed or moved away, or
// replaced by another file or directory. dir is the root's path; cur is
// nil when the root itself is gone.
func leftDirs(dir string, old, cur map[string]entry) []string {
	var out []string
	for n, o := range old {
		if !o.dir {
			continue
		}
		c, ok := cur[n]
		if !ok || !c.dir || (o.id.valid() && c.id.valid() && o.id != c.id) {
			out = append(out, filepath.Join(dir, n))
		}
	}
	sort.Strings(out)
	return out
}

// scanner holds the watched roots and compares them on demand.
type scanner struct {
	w     *Watcher
	mu    sync.Mutex
	roots map[string]*root

	// left, when set, is called by rescan with the directories that
	// left a root's listing (leftDirs), before the root's events are
	// emitted: a Create for a directory's new name then adds it to a
	// table that no longer has the old one.
	left func(dirs []string)

	// moved, when set, reports whether a watched directory that is gone
	// from its path was moved, not deleted. rescan asks it before it
	// reports a directory gone whose parent is watched too: the parent
	// can have been rescanned just before the move, and its next rescan
	// reports the rename and calls left.
	moved func(dir string) bool

	// eventOnly, when set, reports whether only an event of the system
	// gets the root rescanned. No next try is sure to come for such a
	// root, so rescan reports its transient errors at once.
	eventOnly func(path string) bool
}

func newScanner(w *Watcher) *scanner { return &scanner{w: w, roots: map[string]*root{}} }

func (s *scanner) add(path string) error {
	var info fs.FileInfo
	err := retryTransient(func() (err error) {
		info, err = os.Stat(path)
		return err
	})
	if err != nil {
		return err
	}
	snap, err := scanRoot(path, info.IsDir(), nil, false)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, dup := s.roots[path]; dup {
		return nil
	}
	s.roots[path] = &root{path: path, dir: info.IsDir(), snap: snap}
	return nil
}

func (s *scanner) remove(path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.roots[path]; !ok {
		return &fs.PathError{Op: "fswatch remove", Path: path, Err: fs.ErrNotExist}
	}
	delete(s.roots, path)
	return nil
}

// dropUnder forgets every root below path and returns their paths.
func (s *scanner) dropUnder(path string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for p := range s.roots {
		if below(p, path) {
			delete(s.roots, p)
			out = append(out, p)
		}
	}
	return out
}

// dropTree forgets the root dir and every root below it and returns
// their paths.
func (s *scanner) dropTree(dir string) []string {
	out := s.dropUnder(dir)
	s.mu.Lock()
	if _, ok := s.roots[dir]; ok {
		delete(s.roots, dir)
		out = append(out, dir)
	}
	s.mu.Unlock()
	return out
}

// listed reports whether the directory dir is in the last listing of its
// parent, so that the parent's next rescan sees it leave. A parent that is
// watched but never listed dir (it came and went between two listings)
// would not.
func (s *scanner) listed(dir string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.roots[filepath.Dir(dir)]
	return r != nil && r.dir && r.snap[filepath.Base(dir)].dir
}

// paths lists the watched roots.
func (s *scanner) paths() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.roots))
	for p := range s.roots {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// transientFailed notes that a scan of r failed with a transient error and
// reports whether to send it to Errors now: always with atOnce, else only
// the first time after r has been failing for transientReportAfter.
func (s *scanner) transientFailed(r *root, atOnce bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.roots[r.path] != r {
		return false // removed while scanning
	}
	if r.failing.IsZero() {
		r.failing = time.Now()
	}
	if !atOnce && (r.reported || time.Since(r.failing) < transientReportAfter) {
		return false
	}
	r.reported = true
	return true
}

// rescan compares one root with disk, emits what changed and returns the
// events it emitted. A transient error keeps the old listing and, unless
// the root is eventOnly, is reported only when it lasts (#170).
func (s *scanner) rescan(path string) []Event {
	s.mu.Lock()
	r := s.roots[path]
	if r == nil {
		s.mu.Unlock()
		return nil
	}
	old := r.snap
	failing := !r.failing.IsZero()
	s.mu.Unlock()
	eventOnly := s.eventOnly != nil && s.eventOnly(path)
	cur, err := rescanRoot(r.path, r.dir, old, failing && !eventOnly)
	if err != nil && isTransient(err) {
		if s.transientFailed(r, eventOnly) {
			s.w.fail(err)
		}
		return nil
	}
	s.mu.Lock()
	r.failing, r.reported = time.Time{}, false // any other outcome ends it
	s.mu.Unlock()
	var evs []Event
	gone := false
	if err != nil {
		if !os.IsNotExist(err) && !isNotDir(err) {
			s.w.fail(err)
			return nil
		}
		if r.dir && s.moved != nil && s.listed(r.path) && s.moved(r.path) {
			return nil // its parent's next rescan reports it
		}
		gone = true
		evs = []Event{{Name: r.path, Op: Remove, IsDir: r.dir}}
	} else {
		for _, e := range diff(old, cur) {
			if r.dir {
				e.Name = filepath.Join(r.path, e.Name)
				if e.From != "" {
					e.From = filepath.Join(r.path, e.From)
				}
			} else {
				e.Name = r.path
			}
			evs = append(evs, e)
		}
	}
	s.mu.Lock()
	if s.roots[path] != r {
		s.mu.Unlock()
		return nil // removed while scanning
	}
	if gone {
		delete(s.roots, path)
	} else {
		r.snap = cur
	}
	s.mu.Unlock()
	if s.left != nil && r.dir {
		if dirs := leftDirs(r.path, old, cur); len(dirs) > 0 {
			s.left(dirs)
		}
	}
	for _, e := range evs {
		s.w.emit(e)
	}
	return evs
}

// poller rescans every root on a timer.
type poller struct {
	*scanner
	every time.Duration
	stop  chan struct{}
}

func newPoller(w *Watcher, every time.Duration) (backend, error) {
	if every < 10*time.Millisecond {
		every = 10 * time.Millisecond
	}
	p := &poller{scanner: newScanner(w), every: every, stop: make(chan struct{})}
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				for _, path := range p.paths() {
					select {
					case <-p.stop:
						return // a scan that retries takes a while
					default:
					}
					p.rescan(path)
				}
			case <-p.stop:
				return
			}
		}
	}()
	return p, nil
}

func (p *poller) removeUnder(path string) { p.dropUnder(path) }

func (p *poller) close() error {
	close(p.stop)
	return nil
}
