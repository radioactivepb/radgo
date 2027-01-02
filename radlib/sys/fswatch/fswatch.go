// Package fswatch reports changes to files and directories.
//
// On Linux it uses inotify, so events are immediate and exact. On macOS and
// the BSDs it uses kqueue, and on Windows ReadDirectoryChangesW, to learn
// that something changed, and compares directory listings to learn what.
// Anywhere else, and wherever inotify does not work (some network file
// systems), polling does the same comparison on a timer;
// Options.PollInterval selects it.
//
//	w, err := fswatch.New(nil)
//	if err != nil { ... }
//	defer w.Close()
//	w.Add("/etc/myapp")
//	for {
//		select {
//		case ev := <-w.Events:
//			fmt.Println(ev)
//		case err := <-w.Errors:
//			log.Print(err)
//		}
//	}
//
// # What you get
//
// Watching a directory reports its entries being created, written, removed,
// renamed and having their permissions changed; it does not report changes
// inside subdirectories (use AddRecursive). Watching a file reports changes
// to that file. A watch ends when its path is removed. Names in events are
// the watched path joined with the entry's name.
//
// A rename within the watched tree is reported as an Op of Rename for the old
// name, followed by a Create for the new name with From set to the old name.
// A rename to somewhere not watched looks like Rename only, and from
// somewhere not watched like Create only.
//
// Editors and build tools often write a file as several operations (create a
// temporary file, write it, rename it over the target), and a single write can
// produce several Write events. Applications that want "the file changed"
// can set Options.Debounce, which waits for a quiet period on each path and
// reports the burst as one event (see "Debouncing" below).
//
// # Ignoring paths
//
// Watcher.Ignore drops the events of paths that match a pattern, such as
// ".git", "node_modules", "*~" or "build/**". Patterns use '/' on every
// system and the syntax of path.Match ('*', '?', '[...]' with '^' to
// negate, '\' to escape), plus "**" as a whole element, which matches any
// number of elements ("**/x", "a/**/b") and, at the end, everything inside
// ("x/**"). They follow .gitignore's placement rules, without its '!'
// negation:
//
//   - A pattern without a '/' (other than a trailing one) matches a name at
//     any depth: "*.tmp", ".git", "node_modules".
//   - Any other pattern is matched against the whole path relative to the
//     watched path the event is under (the closest path given to Add or
//     AddRecursive that contains it): "build/**", "/out", "docs/*.pdf". A
//     leading '/' only anchors.
//   - A trailing '/' matches directories only: "cache/".
//   - Inside a matching directory everything is ignored too: "node_modules"
//     ignores "node_modules/x/y.js".
//
// Matching is case sensitive on every system. A path given to Add or
// AddRecursive is never ignored. AddRecursive does not watch directories
// whose whole contents are ignored ("node_modules", ".git/**"), which saves
// watches on large trees. When a file is renamed from an ignored name to one
// that is not, the Create of the new name has no From, as if it came from
// somewhere not watched.
//
// # Debouncing
//
// With Options.Debounce, events are held per path until that path has had
// no new event for the Debounce duration, then delivered merged:
//
//   - writes and permission changes become one event (Op Write, Chmod or
//     both);
//   - a Create followed by writes is one Create;
//   - a path created and then removed or renamed away within the burst is
//     not reported at all;
//   - a file removed (or renamed away) and created again is one Write,
//     unless it was renamed there from a file that existed before the
//     burst (see below);
//   - a file written under another name and renamed over its final name
//     (the "write a temporary file, then rename" save) is one Write for the
//     final name, and nothing for the temporary name. A new file saved
//     this way, which did not exist before, is one Create, as is any file
//     created and renamed within the interval.
//
// So a debounced Write can mean that the file at that path was replaced by
// another one: a reader that keeps the file open, such as one that tails a
// log, must reopen it on Write rather than keep reading the old file.
//
// A rename of a file that existed before the burst keeps its pair: Rename
// for the old name and Create with From for the new one, also when it went
// through other names in the burst (a to b to c gives Rename a and Create c
// from a; a to b and back to a is one Write for a). A directory that
// is replaced, or a file replaced by a directory or the other way round, is
// reported as the removal and the Create. Files that traded names, such as
// two swapped through a temporary name, are reported as a Rename for each
// old name and then a Create with From for each new one, all together when
// the first of them is quiet. Events for different paths are
// delivered in the order in which those paths became quiet. At most 16384
// paths are held; past that, the longest-held is delivered early. Close
// discards events still held.
//
// # Own writes
//
// An application that writes a file it watches (a save, a settings file)
// usually does not want to hear about it. Call Suppress with the path just
// before writing: the watcher drops every event for that path that arrives
// within the given duration. On polling backends the event arrives up to one
// interval after the write, so the duration should cover the interval.
// Suppress works on the names events carry, so it cannot know the
// temporary file of an atomic save: combine it with Debounce, which drops
// the temporary file's events, or with an Ignore pattern for its name.
//
// # Differences between backends
//
// inotify reports every event the kernel does, including writes that leave
// the size and modification time unchanged. The comparing backends see only
// the difference between two listings: several changes between two looks
// become one event, a file created and deleted within one interval is not
// seen, and a write that changes neither size nor modification time is
// missed.
//
// A directory below an AddRecursive root that is renamed is reported under
// its new name from then on, on every backend; moved out of the tree, it is
// no longer watched. A directory given to Add or AddRecursive itself follows
// the backend: inotify keeps reporting it under the name it was added with,
// and the comparing backends report it removed and stop watching it.
//
// The kqueue backend passes the full test suite on macOS 27 (arm64); on
// the BSDs it compiles but has not been run.
//
// # Windows
//
// The Windows backend keeps one directory handle per watch with a
// ReadDirectoryChangesW read pending, and rescans the listing that holds
// each entry Windows names. So events have the meaning they have with
// kqueue, renames are paired by file ID, and they arrive as soon as
// Windows reports the change. One addition: a file reported modified
// whose listing did not change still gives Write when its own size or
// last-write time moved, because NTFS updates them in a directory entry
// only later while the writer keeps the file open. A change of other
// attributes (hidden, archive) gives no event. Writes to a file that is
// held open and not flushed (Sync) may not be reported until it is closed,
// so with Options.Debounce a save that writes that way for longer than
// Debounce arrives in parts: the temporary file's Create, then its Rename
// and a Create of the final name with From set. When
// more changes come at once than the 64 KB notification buffer holds,
// every listing of that handle is compared again, so nothing is lost
// beyond what comparing always merges; ErrOverflow is not sent.
//
// An open directory handle stops anyone renaming or deleting the
// directories above it: Explorer says the folder is in use. So an
// AddRecursive root holds a single handle, on the root, and the
// directories inside it can be renamed and deleted freely; a file given
// to Add uses a handle on its directory (or the recursive root above it);
// and each directory given to Add holds a handle of its own. The watched
// directory itself can be deleted, which is reported and ends the watch;
// when it is renamed, its removal is reported with the next change inside
// it. Reading the identity of a new entry opens it for a moment, as
// polling did, so a program that renames a directory just after creating
// something below it may, rarely, find it in use and have to retry, as
// it must with virus scanners and the search indexer.
//
// A watch is polled every 500 ms instead, as in 0.2, when its directory
// handle cannot be opened: on a file system that cannot notify (some
// network and virtual drives), or on a folder the user may not list
// (the parent of a file root that can only be read). Except on a file
// system that cannot notify, opening it is tried again after 10
// seconds, then at doubling intervals up to 5 minutes. Paths longer
// than MAX_PATH are opened in the \\?\ form, so they need no system
// setting.
//
// A file that is deleted while a virus scanner or another program holds
// it open cannot be read until that program closes it. Polling keeps the
// old listing meanwhile and sends the error on Errors, once, only when
// it has lasted 2 seconds. A watch with a directory handle is looked at
// again only when Windows reports a change, so it sends such an error at
// once.
//
// An open directory handle also stops the user ejecting the drive it is
// on ("This device is currently in use"). So a watch on a drive Windows
// calls removable (a USB stick, a memory card) or on an optical drive is
// polled and holds no handle. A USB hard disk or SSD usually counts as
// a fixed drive and is watched with a handle: Close the Watcher, or
// Remove the watches on it, before the drive is ejected.
//
// File permissions on Windows are only the read-only attribute, so a
// Chmod event is reported only when that changes.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"). The Windows backend (ReadDirectoryChangesW) is
// new in 0.3; the package's tests pass on GitHub's Windows machines and
// passed on a real Windows 11 PC. Options.PollInterval selects polling,
// as before, if it misbehaves.
//
// Options.Debounce, Watcher.Ignore and Watcher.Suppress (added in 0.3) work
// on the events of any backend. They are tested on Linux, macOS and
// Windows, and not on the BSDs.
package fswatch

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Op is a set of operations. An Event carries one or more.
type Op uint32

// Operations. Chmod covers any metadata change.
const (
	Create Op = 1 << iota
	Write
	Remove
	Rename
	Chmod
)

// String returns the Op as readable text.
func (o Op) String() string {
	if o == 0 {
		return "none"
	}
	var s []string
	for _, x := range []struct {
		op Op
		n  string
	}{{Create, "CREATE"}, {Write, "WRITE"}, {Remove, "REMOVE"}, {Rename, "RENAME"}, {Chmod, "CHMOD"}} {
		if o&x.op != 0 {
			s = append(s, x.n)
		}
	}
	return strings.Join(s, "|")
}

// Has reports whether o includes all of the operations in x.
func (o Op) Has(x Op) bool { return o&x == x }

// Event is a change to a file or directory.
type Event struct {
	Name  string // path of the entry
	Op    Op
	IsDir bool   // the entry is (or was) a directory
	From  string // for the Create that completes a rename: the old name
}

// String returns the Event as readable text.
func (e Event) String() string {
	s := e.Op.String() + " " + e.Name
	if e.From != "" {
		s += " (from " + e.From + ")"
	}
	return s
}

// ErrOverflow is sent on Errors when events were lost: the kernel queue
// overflowed, or the program did not read Events fast enough. Rescan what
// you are watching.
var ErrOverflow = errors.New("fswatch: events were lost")

// ErrClosed is returned by operations on a closed Watcher.
var ErrClosed = errors.New("fswatch: watcher is closed")

var errNotDir = errors.New("not a directory")

// Options configure New.
type Options struct {
	// PollInterval, when positive, makes the watcher compare listings on a
	// timer instead of using the operating system's notifications.
	PollInterval time.Duration

	// Debounce, when positive, holds each path's events until the path
	// has had no event for this long and delivers them merged; see
	// "Debouncing" in the package doc. Zero delivers every event as it
	// comes. A few hundred milliseconds suits most applications.
	Debounce time.Duration
}

// Watcher watches paths and delivers events.
type Watcher struct {
	Events <-chan Event
	Errors <-chan error

	events chan Event
	errors chan error
	done   chan struct{}
	be     backend

	deb    *debouncer // nil without Options.Debounce
	merges bool       // Options.Debounce is set; known before the backend is made

	mu        sync.Mutex
	closed    bool
	ignore    []ignoreRule         // Ignore patterns, compiled; only appended to
	recursive map[string]bool      // roots added with AddRecursive
	roots     map[string]bool      // paths given to Add and AddRecursive
	suppress  map[string]time.Time // Suppress: path -> until
	wg        sync.WaitGroup
}

// backend is one way of watching.
type backend interface {
	add(path string) error
	remove(path string) error
	// removeUnder stops watching everything below path, not path itself.
	removeUnder(path string)
	close() error
}

// New creates a Watcher.
func New(o *Options) (*Watcher, error) {
	if o == nil {
		o = &Options{}
	}
	w := &Watcher{
		events:    make(chan Event, 128),
		errors:    make(chan error, 8),
		done:      make(chan struct{}),
		recursive: map[string]bool{},
		roots:     map[string]bool{},
		suppress:  map[string]time.Time{},
		merges:    o.Debounce > 0,
	}
	w.Events, w.Errors = w.events, w.errors
	var err error
	if o.PollInterval > 0 {
		w.be, err = newPoller(w, o.PollInterval)
	} else {
		w.be, err = newNative(w)
	}
	if err != nil {
		return nil, err
	}
	if o.Debounce > 0 {
		w.deb = newDebouncer(w, o.Debounce)
		w.wg.Add(1)
		go w.deb.run()
	}
	return w, nil
}

// Add watches a file or a directory (its entries, not its subdirectories).
// Two paths to the same file or directory, such as a symlink and its
// target, are watched separately: events are reported under each, and
// removing one leaves the other watched.
func (w *Watcher) Add(path string) error {
	path = filepath.Clean(path)
	if err := w.alive(); err != nil {
		return err
	}
	if err := w.be.add(path); err != nil {
		return err
	}
	w.mu.Lock()
	w.roots[path] = true
	w.mu.Unlock()
	return nil
}

// AddRecursive watches a directory and everything below it, including
// directories created later. Entries that already exist inside a directory
// created later are reported as Create events once it is being watched.
// path may be a symbolic link to a directory: events are reported under
// the link's name. Symbolic links below path are not followed. A path that
// is not a directory is an error.
func (w *Watcher) AddRecursive(path string) error {
	path = filepath.Clean(path)
	if err := w.alive(); err != nil {
		return err
	}
	fi, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return &fs.PathError{Op: "AddRecursive", Path: path, Err: errNotDir}
	}
	// filepath.WalkDir does not follow a symbolic link given as the root
	// (#372); with a trailing separator the link is resolved and the
	// entries keep the link's name.
	root := path
	if li, err := os.Lstat(path); err == nil && li.Mode()&fs.ModeSymlink != 0 {
		root = path + string(filepath.Separator)
	}
	w.mu.Lock()
	wasRoot := w.roots[path]
	w.recursive[path], w.roots[path] = true, true
	w.mu.Unlock()
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if p == root {
			p = path
		}
		if err != nil {
			if p == path {
				return err
			}
			return nil // vanished meanwhile
		}
		if d.IsDir() {
			if p != path && w.skipDir(p) {
				return filepath.SkipDir
			}
			return w.be.add(p)
		}
		return nil
	})
	if err != nil {
		w.mu.Lock()
		delete(w.recursive, path)
		if !wasRoot {
			delete(w.roots, path)
		}
		w.mu.Unlock()
	}
	return err
}

// Remove stops watching path and, for a recursive root, everything watched
// below it, including paths given to Add and recursive roots below it.
func (w *Watcher) Remove(path string) error {
	path = filepath.Clean(path)
	if err := w.alive(); err != nil {
		return err
	}
	w.mu.Lock()
	wasRoot := w.recursive[path]
	delete(w.recursive, path)
	delete(w.roots, path)
	if wasRoot {
		// removeUnder ends the watches of recursive roots below path
		// too; their entries would go on adopting new directories
		// under them.
		for r := range w.recursive {
			if below(r, path) {
				delete(w.recursive, r)
			}
		}
		for r := range w.roots {
			if below(r, path) {
				delete(w.roots, r)
			}
		}
	}
	w.mu.Unlock()
	if wasRoot {
		// What is watched below the root is in the backend's table. The
		// tree on disk may differ from it: a directory renamed or
		// removed a moment ago can still be watched under its old name
		// (#523).
		w.be.removeUnder(path)
	}
	return w.be.remove(path)
}

func (w *Watcher) alive() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return ErrClosed
	}
	return nil
}

// Close stops the watcher and closes Events and Errors.
func (w *Watcher) Close() error {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return nil
	}
	w.closed = true
	close(w.done)
	w.mu.Unlock()
	if w.deb != nil {
		w.deb.wake() // an emit waiting for room
	}
	err := w.be.close()
	w.wg.Wait()
	close(w.events)
	close(w.errors)
	return err
}

// emit delivers an event from a backend, first extending recursive watches
// when a directory appears under one. It applies Suppress and Ignore and
// hands the event to the debouncer, if there is one.
func (w *Watcher) emit(ev Event) { w.emitOver(ev, overNothing) }

// emitOver is emit for a Create that replaced what had its name.
func (w *Watcher) emitOver(ev Event, o over) {
	if ev.Op&Create != 0 && ev.IsDir && w.underRecursive(ev.Name) && !w.skipDir(ev.Name) {
		w.adopt(ev.Name)
	}
	if w.suppressed(ev.Name) {
		return
	}
	ign := w.ignored(ev.Name, ev.IsDir)
	fromIgn := ev.From != "" && w.ignored(ev.From, ev.IsDir)
	if w.deb != nil {
		w.deb.add(ev, o, ign, fromIgn)
		return
	}
	if ign {
		return
	}
	if fromIgn {
		ev.From = ""
	}
	w.send(ev)
}

// send puts an event on Events, or gives up when the watcher closes.
func (w *Watcher) send(ev Event) bool {
	select {
	case w.events <- ev:
		return true
	case <-w.done:
		return false
	}
}

func (w *Watcher) underRecursive(p string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	for r := range w.recursive {
		if p == r || below(p, r) {
			return true
		}
	}
	return false
}

// belowRecursive reports whether p lies below a recursive root and is not
// a recursive root itself: the watcher added p on its own account, or may
// do so, and keeps its name up to date.
func (w *Watcher) belowRecursive(p string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.recursive[p] {
		return false
	}
	for r := range w.recursive {
		if below(p, r) {
			return true
		}
	}
	return false
}

// below reports whether the cleaned path p lies below the directory dir.
func below(p, dir string) bool {
	if !strings.HasSuffix(dir, string(filepath.Separator)) {
		dir += string(filepath.Separator)
	}
	return len(p) > len(dir) && strings.HasPrefix(p, dir)
}

// adopt watches a new directory and reports what is already in it.
func (w *Watcher) adopt(dir string) {
	if w.be.add(dir) != nil {
		return
	}
	entries, err := readDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		p := filepath.Join(dir, e.Name())
		w.emit(Event{Name: p, Op: Create, IsDir: e.IsDir()})
	}
}

func (w *Watcher) fail(err error) {
	select {
	case w.errors <- err:
	case <-w.done:
	default:
		// Nobody is reading errors; the newest one is not worth blocking for.
	}
}

func (e Event) isZero() bool { return e.Name == "" && e.Op == 0 }

var _ = fmt.Sprint
