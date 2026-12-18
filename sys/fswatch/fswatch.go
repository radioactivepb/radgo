// Package fswatch reports changes to files and directories.
//
// On Linux it uses inotify, so events are immediate and exact. On macOS and
// the BSDs it uses kqueue to learn that something changed and compares
// directory listings to learn what. Anywhere else, and wherever inotify does
// not work (some network file systems), polling does the same comparison on
// a timer; Options.PollInterval selects it. Windows is one of the "anywhere
// else": its native backend polls every 500 ms. There, file permissions are
// only the read-only attribute, so a Chmod event is reported only when that
// changes.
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
// should wait for a short quiet period after the last event.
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
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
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
}

// Watcher watches paths and delivers events.
type Watcher struct {
	Events <-chan Event
	Errors <-chan error

	events chan Event
	errors chan error
	done   chan struct{}
	be     backend

	mu        sync.Mutex
	closed    bool
	recursive map[string]bool // roots added with AddRecursive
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
	return w.be.add(path)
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
	w.recursive[path] = true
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
			return w.be.add(p)
		}
		return nil
	})
	if err != nil {
		w.mu.Lock()
		delete(w.recursive, path)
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
	if wasRoot {
		// removeUnder ends the watches of recursive roots below path
		// too; their entries would go on adopting new directories
		// under them.
		for r := range w.recursive {
			if below(r, path) {
				delete(w.recursive, r)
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
	err := w.be.close()
	w.wg.Wait()
	close(w.events)
	close(w.errors)
	return err
}

// emit delivers an event, first extending recursive watches when a directory
// appears under one.
func (w *Watcher) emit(ev Event) {
	if ev.Op&Create != 0 && ev.IsDir && w.underRecursive(ev.Name) {
		w.adopt(ev.Name)
	}
	select {
	case w.events <- ev:
	case <-w.done:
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
	entries, err := os.ReadDir(dir)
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
