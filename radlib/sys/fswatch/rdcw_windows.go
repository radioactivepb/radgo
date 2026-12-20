//go:build windows

package fswatch

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// rdcw tells the scanner when something changed under a watched directory,
// through ReadDirectoryChangesW; the scanner works out what, as with
// kqueue. Every directory handle has one overlapped read pending on one I/O
// completion port, which one goroutine reads.
//
// A recursive root gets one handle that watches its whole subtree, and the
// directories below it, which the watcher adds as roots of their own, are
// served by that handle without one of their own: an open directory handle
// stops anyone renaming or deleting the directories above it. A directory
// given to Add gets a handle that does not watch its subtree; a file given
// to Add is served by a handle on its parent directory.
type rdcw struct {
	*scanner
	port syscall.Handle

	mu      sync.Mutex
	closed  bool
	nextKey uintptr
	byKey   map[uintptr]*dirHandle   // completion key -> handle, until its last completion
	byDir   map[handleKey]*dirHandle // open handles
	rootOf  map[string]*dirHandle    // scanner root -> the handle serving it
	polled  map[string]bool          // roots Windows cannot watch: polled
	failed  map[handleKey]int        // directory -> failed reads in a row

	// renamed holds the full names a batch reported renamed away
	// (FILE_ACTION_RENAMED_OLD_NAME). Only the loop goroutine uses it,
	// from the scanner's left hook.
	renamed map[string]bool
}

type handleKey struct {
	dir       string
	recursive bool
}

// notifyBufSize is the size of each handle's buffer: 64 KB, the most a
// network share accepts.
const notifyBufSize = 64 << 10

// dirHandle is one directory handle and its pending read. buf and ov must
// stay in place until the read completes, also after the handle is
// closed: the handle stays in byKey until its last completion arrives.
type dirHandle struct {
	key     uintptr
	hk      handleKey
	h       syscall.Handle
	ov      syscall.Overlapped
	buf     []uint32 // DWORD-aligned, as FILE_NOTIFY_INFORMATION must be
	roots   map[string]bool
	pending bool // a read is queued
	closing bool
}

var (
	kernel32                       = win32.NewDLL("kernel32.dll")
	procCreateIoCompletionPort     = kernel32.Proc("CreateIoCompletionPort")
	procGetQueuedCompletionStatus  = kernel32.Proc("GetQueuedCompletionStatus")
	procPostQueuedCompletionStatus = kernel32.Proc("PostQueuedCompletionStatus")
	procCancelIoEx                 = kernel32.Proc("CancelIoEx")
)

const (
	fileListDirectory = 0x0001 // FILE_LIST_DIRECTORY

	notifyFilter = syscall.FILE_NOTIFY_CHANGE_FILE_NAME | syscall.FILE_NOTIFY_CHANGE_DIR_NAME |
		syscall.FILE_NOTIFY_CHANGE_ATTRIBUTES | syscall.FILE_NOTIFY_CHANGE_SIZE |
		syscall.FILE_NOTIFY_CHANGE_LAST_WRITE | syscall.FILE_NOTIFY_CHANGE_CREATION

	errorInvalidFunction  syscall.Errno = 1
	errorNotSupported     syscall.Errno = 50
	errorInvalidParameter syscall.Errno = 87
	errorOperationAborted syscall.Errno = 995
	errorNotifyEnumDir    syscall.Errno = 1022
	waitTimeout           syscall.Errno = 258

	infinite = 0xFFFFFFFF

	// readFailLimit is how many reads in a row may fail on a handle
	// before its roots are polled instead.
	readFailLimit = 3
)

func newNative(w *Watcher) (backend, error) {
	r, _, err := procCreateIoCompletionPort.Call(uintptr(syscall.InvalidHandle), 0, 0, 1)
	if r == 0 {
		return nil, os.NewSyscallError("CreateIoCompletionPort", lastError(err))
	}
	b := &rdcw{
		scanner: newScanner(w),
		port:    syscall.Handle(r),
		nextKey: 1, // 0 wakes the loop to close
		byKey:   map[uintptr]*dirHandle{},
		byDir:   map[handleKey]*dirHandle{},
		rootOf:  map[string]*dirHandle{},
		polled:  map[string]bool{},
		failed:  map[handleKey]int{},
	}
	b.scanner.left = b.dirsLeft
	w.wg.Add(1)
	go b.loop()
	return b, nil
}

// lastError makes sure a failed call reads as an error.
func lastError(err error) error {
	if e, ok := err.(syscall.Errno); ok && e == 0 {
		return syscall.EINVAL
	}
	return err
}

// unwatchable reports whether opening or reading a directory handle failed
// because the file system cannot notify (some network and virtual drives):
// such a root is polled.
func unwatchable(err error) bool {
	return errors.Is(err, errorInvalidFunction) || errors.Is(err, errorNotSupported) ||
		errors.Is(err, errorInvalidParameter)
}

func (b *rdcw) isRecursiveRoot(p string) bool {
	b.w.mu.Lock()
	defer b.w.mu.Unlock()
	return b.w.recursive[p]
}

func (b *rdcw) add(path string) error {
	b.scanner.mu.Lock()
	_, had := b.scanner.roots[path]
	b.scanner.mu.Unlock()
	if err := b.scanner.add(path); err != nil {
		return err
	}
	b.scanner.mu.Lock()
	r := b.scanner.roots[path]
	b.scanner.mu.Unlock()
	if r == nil {
		return nil // removed meanwhile
	}
	recursive := r.dir && b.isRecursiveRoot(path)
	err := b.attach(path, r.dir, recursive)
	if err != nil && !had {
		b.scanner.remove(path)
	}
	return err
}

// attach makes a handle serve the root path: the recursive handle of a
// root above it, or a handle of its own (on its parent, for a file).
func (b *rdcw) attach(path string, dir, recursive bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return ErrClosed
	}
	if b.rootOf[path] != nil || b.polled[path] {
		return nil
	}
	// A recursive handle above serves everything below it, files given
	// to Add included: another handle below it would stop the user
	// renaming the directories in between.
	if h := b.covering(path); h != nil {
		h.roots[path] = true
		b.rootOf[path] = h
		return nil
	}
	hk := handleKey{dir: path, recursive: recursive}
	if !dir {
		hk = handleKey{dir: filepath.Dir(path)}
	}
	if h := b.byDir[hk]; h != nil {
		h.roots[path] = true
		b.rootOf[path] = h
		return nil
	}
	h, err := b.open(hk)
	if err != nil {
		if unwatchable(err) {
			b.polled[path] = true
			b.wakeLocked() // start the poll timer
			return nil
		}
		return &os.PathError{Op: "fswatch watch", Path: hk.dir, Err: err}
	}
	h.roots[path] = true
	b.rootOf[path] = h
	return nil
}

// covering returns the open recursive handle on a directory above path
// (or, for a file, on its own directory).
func (b *rdcw) covering(path string) *dirHandle {
	for d := filepath.Dir(path); ; d = filepath.Dir(d) {
		if h := b.byDir[handleKey{dir: d, recursive: true}]; h != nil {
			return h
		}
		if filepath.Dir(d) == d {
			return nil
		}
	}
}

// open opens a directory handle, ties it to the port and queues its first
// read. b.mu is held.
func (b *rdcw) open(hk handleKey) (*dirHandle, error) {
	p, err := syscall.UTF16PtrFromString(hk.dir)
	if err != nil {
		return nil, err
	}
	var fh syscall.Handle
	err = retryTransient(func() (err error) {
		fh, err = syscall.CreateFile(p, fileListDirectory,
			syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE,
			nil, syscall.OPEN_EXISTING,
			syscall.FILE_FLAG_BACKUP_SEMANTICS|syscall.FILE_FLAG_OVERLAPPED, 0)
		return err
	})
	if err != nil {
		return nil, err
	}
	h := &dirHandle{key: b.nextKey, hk: hk, h: fh, buf: make([]uint32, notifyBufSize/4), roots: map[string]bool{}}
	b.nextKey++
	if r, _, err := procCreateIoCompletionPort.Call(uintptr(fh), uintptr(b.port), h.key, 0); r == 0 {
		syscall.CloseHandle(fh)
		return nil, os.NewSyscallError("CreateIoCompletionPort", lastError(err))
	}
	if err := b.read(h); err != nil {
		syscall.CloseHandle(fh)
		return nil, err
	}
	b.byKey[h.key] = h
	b.byDir[hk] = h
	return h, nil
}

// read queues the handle's next read.
func (b *rdcw) read(h *dirHandle) error {
	h.ov = syscall.Overlapped{}
	err := syscall.ReadDirectoryChanges(h.h, (*byte)(unsafe.Pointer(&h.buf[0])), notifyBufSize,
		h.hk.recursive, notifyFilter, nil, &h.ov, 0)
	if err != nil {
		return os.NewSyscallError("ReadDirectoryChangesW", err)
	}
	h.pending = true
	return nil
}

// closeLocked closes a handle; its buffer stays referenced until the
// cancelled read completes. b.mu is held.
func (b *rdcw) closeLocked(h *dirHandle) {
	if h.closing {
		return
	}
	h.closing = true
	if b.byDir[h.hk] == h {
		delete(b.byDir, h.hk)
	}
	for r := range h.roots {
		if b.rootOf[r] == h {
			delete(b.rootOf, r)
		}
	}
	procCancelIoEx.Call(uintptr(h.h), 0)
	syscall.CloseHandle(h.h)
	if !h.pending {
		delete(b.byKey, h.key)
	}
}

// detach stops serving the given roots and closes the handles left
// serving none.
func (b *rdcw) detach(roots ...string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, r := range roots {
		delete(b.polled, r)
		h := b.rootOf[r]
		if h == nil {
			continue
		}
		delete(b.rootOf, r)
		delete(h.roots, r)
		if len(h.roots) == 0 {
			b.closeLocked(h)
		}
	}
}

func (b *rdcw) remove(path string) error {
	if err := b.scanner.remove(path); err != nil {
		return err
	}
	b.detach(path)
	return nil
}

func (b *rdcw) removeUnder(path string) { b.detach(b.dropUnder(path)...) }

// prune detaches the roots the scanner no longer has (gone from disk).
func (b *rdcw) prune() {
	b.mu.Lock()
	var watched []string
	for r := range b.rootOf {
		watched = append(watched, r)
	}
	for r := range b.polled {
		watched = append(watched, r)
	}
	b.mu.Unlock()
	b.scanner.mu.Lock()
	var gone []string
	for _, r := range watched {
		if b.scanner.roots[r] == nil {
			gone = append(gone, r)
		}
	}
	b.scanner.mu.Unlock()
	if len(gone) > 0 {
		b.detach(gone...)
	}
}

// dirsLeft follows directories that left the listing of a root. One below
// a recursive root that a batch reported renamed away was moved: the
// roots below it end without a word, and its new name, when it has one in
// the tree, is a Create that adds it afresh (as on kqueue). Otherwise it
// was deleted, moved out of the tree or replaced: its roots are rescanned,
// parents first, which reports them removed (with what was in them) when
// they are gone.
func (b *rdcw) dirsLeft(dirs []string) {
	for _, d := range dirs {
		if !b.w.belowRecursive(d) {
			continue
		}
		if b.renamed[d] {
			b.detach(b.dropTree(d)...)
			continue
		}
		var tree []string
		for _, p := range b.scanner.paths() {
			if p == d || below(p, d) {
				tree = append(tree, p)
			}
		}
		for _, p := range tree {
			b.scanner.rescan(p)
		}
	}
}

func (b *rdcw) close() error {
	b.mu.Lock()
	b.closed = true
	b.wakeLocked()
	b.mu.Unlock()
	return nil
}

// wakeLocked posts a completion with key 0 so the loop looks at its state
// again (to close, or to start polling).
func (b *rdcw) wakeLocked() {
	procPostQueuedCompletionStatus.Call(uintptr(b.port), 0, 0, 0)
}

// batch is what one completed read asks for.
type batch struct {
	h        *dirHandle
	all      bool            // rescan every root of the handle
	roots    map[string]bool // roots to rescan
	modified []string        // entries reported modified
}

func (b *rdcw) loop() {
	defer b.w.wg.Done()
	defer b.shutdown()
	lastPoll := time.Now()
	for {
		b.mu.Lock()
		closed, polling := b.closed, len(b.polled) > 0
		b.mu.Unlock()
		if closed {
			return
		}
		timeout := uint32(infinite)
		if polling {
			wait := fallbackPollInterval - time.Since(lastPoll)
			if wait < 0 {
				wait = 0
			}
			timeout = uint32(wait / time.Millisecond)
		}
		var n uint32
		var key uintptr
		var ov *syscall.Overlapped
		ok, _, err := procGetQueuedCompletionStatus.Call(uintptr(b.port), uintptr(unsafe.Pointer(&n)),
			uintptr(unsafe.Pointer(&key)), uintptr(unsafe.Pointer(&ov)), uintptr(timeout))
		if ok == 0 && ov == nil {
			if errors.Is(err, waitTimeout) {
				b.poll()
				lastPoll = time.Now()
				continue
			}
			b.w.fail(os.NewSyscallError("GetQueuedCompletionStatus", lastError(err)))
			return
		}
		if polling && time.Since(lastPoll) >= fallbackPollInterval {
			b.poll()
			lastPoll = time.Now()
		}
		if key == 0 {
			continue // a wake-up
		}
		var ioErr error
		if ok == 0 {
			ioErr = lastError(err)
		}
		bt := b.complete(key, n, ioErr)
		if bt != nil {
			b.process(bt)
		}
	}
}

// complete takes a finished read: it parses the buffer, queues the next
// read at once (changes made meanwhile are kept by Windows) and returns
// what to rescan, or nil.
func (b *rdcw) complete(key uintptr, n uint32, ioErr error) *batch {
	b.mu.Lock()
	defer b.mu.Unlock()
	h := b.byKey[key]
	if h == nil {
		return nil
	}
	h.pending = false
	if h.closing {
		delete(b.byKey, key)
		return nil
	}
	bt := &batch{h: h, roots: map[string]bool{}}
	switch {
	case ioErr == nil && n > 0:
		delete(b.failed, h.hk)
		recs, _ := parseNotify(unsafe.Slice((*byte)(unsafe.Pointer(&h.buf[0])), notifyBufSize)[:min(n, notifyBufSize)])
		b.renamed = map[string]bool{}
		for _, rec := range recs {
			full := filepath.Join(h.hk.dir, syscall.UTF16ToString(rec.name))
			switch rec.action {
			case fileActionRenamedOldName:
				b.renamed[full] = true
			case fileActionModified:
				bt.modified = append(bt.modified, full)
			}
			roots, all := route(h.hk.dir, h.hk.recursive, full, b.isRoot)
			bt.all = bt.all || all
			for _, r := range roots {
				bt.roots[r] = true
			}
		}
	case ioErr == nil, errors.Is(ioErr, errorNotifyEnumDir):
		// Zero bytes: more changed than the buffer holds. Rescan all.
		bt.all = true
	default:
		// The directory was deleted (ERROR_ACCESS_DENIED), or the read
		// failed. Close the handle first, so a pending delete of the
		// directory can finish, rescan, and open it again for the roots
		// that are still there.
		b.failed[h.hk]++
		bt.all = true
		roots := make([]string, 0, len(h.roots))
		for r := range h.roots {
			roots = append(roots, r)
		}
		failed := b.failed[h.hk]
		b.closeLocked(h)
		for _, r := range roots {
			bt.roots[r] = true
			if failed >= readFailLimit {
				b.polled[r] = true
			}
		}
		bt.h = nil
		return bt
	}
	if err := b.read(h); err != nil {
		for r := range h.roots {
			b.polled[r] = true
		}
		b.closeLocked(h)
		bt.all = true
	}
	return bt
}

// isRoot reports whether p is a root of the scanner. It is called with
// b.mu held and takes only the scanner's lock.
func (b *rdcw) isRoot(p string) bool {
	b.scanner.mu.Lock()
	defer b.scanner.mu.Unlock()
	return b.scanner.roots[p] != nil
}

// process rescans what a batch names and reports writes the listings did
// not show.
func (b *rdcw) process(bt *batch) {
	if bt.all && bt.h != nil {
		b.mu.Lock()
		for r := range bt.h.roots {
			bt.roots[r] = true
		}
		b.mu.Unlock()
	}
	order := make([]string, 0, len(bt.roots))
	for r := range bt.roots {
		order = append(order, r)
	}
	// Parents first: a parent's rescan drops the roots of a directory
	// renamed away before their own rescans would report the old name
	// gone.
	sort.Strings(order)
	seen := map[string]bool{}
	for _, r := range order {
		for _, ev := range b.scanner.rescan(r) {
			seen[ev.Name] = true
		}
	}
	// NTFS updates the size in a directory entry lazily while the writer
	// keeps the file open, so a write can leave the listing unchanged. A
	// FILE_ACTION_MODIFIED for a file the rescan reported nothing for is
	// still a Write.
	for _, p := range bt.modified {
		if !seen[p] && b.isFile(p) {
			seen[p] = true
			b.w.emit(Event{Name: p, Op: Write})
		}
	}
	b.renamed = nil
	b.prune()
	// Roots whose handle failed: open one again (or poll them).
	if bt.h == nil {
		for _, r := range order {
			b.scanner.mu.Lock()
			rt := b.scanner.roots[r]
			b.scanner.mu.Unlock()
			if rt != nil {
				if err := b.attach(r, rt.dir, rt.dir && b.isRecursiveRoot(r)); err != nil {
					b.mu.Lock()
					b.polled[r] = true
					b.mu.Unlock()
				}
			}
		}
	}
}

// isFile reports whether p is a file in the scanner's latest listing: a
// watched file, or a file entry of a watched directory.
func (b *rdcw) isFile(p string) bool {
	b.scanner.mu.Lock()
	defer b.scanner.mu.Unlock()
	if r := b.scanner.roots[p]; r != nil {
		return !r.dir
	}
	if r := b.scanner.roots[filepath.Dir(p)]; r != nil && r.dir {
		e, ok := r.snap[filepath.Base(p)]
		return ok && !e.dir
	}
	return false
}

// poll rescans the roots Windows cannot watch.
func (b *rdcw) poll() {
	b.mu.Lock()
	roots := make([]string, 0, len(b.polled))
	for r := range b.polled {
		roots = append(roots, r)
	}
	b.mu.Unlock()
	sort.Strings(roots)
	for _, r := range roots {
		b.scanner.rescan(r)
	}
	b.prune()
}

// shutdown closes every handle, waits (briefly) for the cancelled reads
// to complete so Windows no longer writes to their buffers, and closes
// the port.
func (b *rdcw) shutdown() {
	b.mu.Lock()
	b.closed = true
	for _, h := range b.byKey {
		b.closeLocked(h)
	}
	b.mu.Unlock()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		b.mu.Lock()
		left := len(b.byKey)
		b.mu.Unlock()
		if left == 0 {
			break
		}
		var n uint32
		var key uintptr
		var ov *syscall.Overlapped
		ok, _, _ := procGetQueuedCompletionStatus.Call(uintptr(b.port), uintptr(unsafe.Pointer(&n)),
			uintptr(unsafe.Pointer(&key)), uintptr(unsafe.Pointer(&ov)), 100)
		if ok == 0 && ov == nil {
			continue
		}
		b.mu.Lock()
		if h := b.byKey[key]; h != nil && key != 0 {
			h.pending = false
			delete(b.byKey, key)
		}
		b.mu.Unlock()
	}
	syscall.CloseHandle(b.port)
}
