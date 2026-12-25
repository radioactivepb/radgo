//go:build windows

package fswatch

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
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
	byKey   map[uintptr]*dirHandle     // completion key -> handle, until its last completion
	byDir   map[handleKey]*dirHandle   // open handles
	rootOf  map[string]*dirHandle      // scanner root -> the handle serving it
	polled  map[string]bool            // roots Windows cannot watch: polled
	reopen  map[string]retry           // polled roots whose handle failed to open
	failed  map[handleKey]int          // directory -> failed reads in a row
	index   map[string]map[string]bool // lower-case path -> roots in rootOf or polled
	dirID   map[string]fileID          // directory root -> its identity when attached

	// wrote holds, for a file reported written or created, its own
	// size and last-write time when it was reported, which can be ahead
	// of its listing. Only process uses it, on the loop's goroutine.
	wrote map[string]stamp
}

// stamp is a file's size and last-write time.
type stamp struct{ size, mtime int64 }

// maxWrote bounds rdcw.wrote; past it the map is cleared, which can only
// let one more Write through for a file.
const maxWrote = 4096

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
	kernel32                         = win32.NewDLL("kernel32.dll")
	procCreateIoCompletionPort       = kernel32.Proc("CreateIoCompletionPort")
	procGetQueuedCompletionStatus    = kernel32.Proc("GetQueuedCompletionStatus")
	procPostQueuedCompletionStatus   = kernel32.Proc("PostQueuedCompletionStatus")
	procCancelIoEx                   = kernel32.Proc("CancelIoEx")
	procOpenFileById                 = kernel32.Proc("OpenFileById")
	procGetFileInformationByHandleEx = kernel32.Proc("GetFileInformationByHandleEx")
)

const (
	fileListDirectory     = 0x0001 // FILE_LIST_DIRECTORY
	fileReadAttributes    = 0x0080 // FILE_READ_ATTRIBUTES
	fileStandardInfoClass = 1      // FileStandardInfo

	// The attributes stay in the filter for the read-only attribute
	// (Chmod). A change of the creation time is not asked for: the
	// listing does not show it, so it could only be a false Write.
	notifyFilter = syscall.FILE_NOTIFY_CHANGE_FILE_NAME | syscall.FILE_NOTIFY_CHANGE_DIR_NAME |
		syscall.FILE_NOTIFY_CHANGE_ATTRIBUTES | syscall.FILE_NOTIFY_CHANGE_SIZE |
		syscall.FILE_NOTIFY_CHANGE_LAST_WRITE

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
		reopen:  map[string]retry{},
		failed:  map[handleKey]int{},
		index:   map[string]map[string]bool{},
		dirID:   map[string]fileID{},
		wrote:   map[string]stamp{},
	}
	b.scanner.left = b.dirsLeft
	b.scanner.eventOnly = func(p string) bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		return !b.polled[p] // poll tries a polled root again
	}
	b.scanner.moved = func(d string) bool { return b.w.belowRecursive(d) && b.moved(d) }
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
// root above it, or a handle of its own (on its parent, for a file). A
// recursive root takes over the roots below it from the handles they had,
// so that no handle stays open below it: that would stop the user
// renaming the directories in between.
//
// A root that needs a handle of its own on a removable drive, or whose
// handle cannot be opened for any reason, is polled instead: the scanner
// could list it, and the 0.2 backend polled every root. Opening fails
// on a file system that cannot notify (some network and virtual drives),
// and on a directory the user may not list, such as the parent of a
// file root that can only be read. Except on a file system that cannot
// notify, opening is tried again later (retryOpen), since it can also
// fail for a moment (a virus scanner holding the directory). It returns
// only ErrClosed.
func (b *rdcw) attach(path string, dir, recursive bool) error {
	id := fileID{}
	if dir {
		id = b.idFor(path)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return ErrClosed
	}
	if b.polled[path] {
		return nil
	}
	if dir && id.valid() {
		b.dirID[path] = id
	}
	if h := b.covering(path); h != nil {
		b.setRootLocked(path, h)
		return nil
	}
	hk := handleKey{dir: path, recursive: recursive}
	if !dir {
		hk = handleKey{dir: filepath.Dir(path)}
	}
	if !recursive && b.rootOf[path] != nil {
		return nil
	}
	h := b.byDir[hk]
	if h == nil {
		if onRemovable(hk.dir) {
			b.setPolledLocked(path)
			delete(b.reopen, path)
			return nil
		}
		var err error
		if h, err = b.open(hk); err != nil {
			b.setPolledLocked(path)
			if cannotNotify(err) {
				delete(b.reopen, path)
			} else {
				b.scheduleLocked(path)
			}
			return nil
		}
	}
	b.setRootLocked(path, h)
	if recursive {
		for r, old := range b.rootOf {
			if old != h && below(r, path) {
				b.setRootLocked(r, h)
			}
		}
	}
	return nil
}

// idFor returns the identity of a directory root from its parent's
// listing, or reads it.
func (b *rdcw) idFor(path string) fileID {
	b.scanner.mu.Lock()
	if r := b.scanner.roots[filepath.Dir(path)]; r != nil && r.dir {
		if e, ok := r.snap[filepath.Base(path)]; ok && e.id.valid() {
			b.scanner.mu.Unlock()
			return e.id
		}
	}
	b.scanner.mu.Unlock()
	return idOf(path, nil)
}

// setRootLocked makes h serve root r, closing the handle r leaves if it
// serves nothing else. b.mu is held.
func (b *rdcw) setRootLocked(r string, h *dirHandle) {
	if old := b.rootOf[r]; old != nil && old != h {
		delete(old.roots, r)
		if len(old.roots) == 0 {
			b.closeLocked(old)
		}
	}
	delete(b.polled, r)
	delete(b.reopen, r)
	h.roots[r] = true
	b.rootOf[r] = h
	b.indexLocked(r, true)
}

// setPolledLocked polls root r instead of watching it. b.mu is held.
func (b *rdcw) setPolledLocked(r string) {
	if old := b.rootOf[r]; old != nil {
		delete(b.rootOf, r)
		delete(old.roots, r)
		if len(old.roots) == 0 {
			b.closeLocked(old)
		}
	}
	b.polled[r] = true
	b.indexLocked(r, true)
	b.wakeLocked() // start the poll timer
}

// indexLocked adds r to the case-insensitive index of roots, or takes it
// out. b.mu is held.
func (b *rdcw) indexLocked(r string, add bool) {
	k := strings.ToLower(r)
	if add {
		if b.index[k] == nil {
			b.index[k] = map[string]bool{}
		}
		b.index[k][r] = true
		return
	}
	delete(b.index[k], r)
	if len(b.index[k]) == 0 {
		delete(b.index, k)
	}
}

// rootsLocked returns the scanner's roots whose path is p without regard
// to case. b.mu is held.
func (b *rdcw) rootsLocked(p string) []string {
	var out []string
	for r := range b.index[strings.ToLower(p)] {
		if b.isRoot(r) {
			out = append(out, r)
		}
	}
	return out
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

// cannotNotify reports whether opening or reading a directory handle
// failed because the file system cannot notify (some network and
// virtual drives), which trying again does not change.
func cannotNotify(err error) bool {
	return errors.Is(err, errorInvalidFunction) || errors.Is(err, errorNotSupported) ||
		errors.Is(err, errorInvalidParameter)
}

// openFault, when set by a test, makes open fail with its error.
var openFault func(dir string) error

// open opens a directory handle, ties it to the port and queues its first
// read. b.mu is held.
func (b *rdcw) open(hk handleKey) (*dirHandle, error) {
	if openFault != nil {
		if err := openFault(hk.dir); err != nil {
			return nil, err
		}
	}
	p, err := syscall.UTF16PtrFromString(longPath(hk.dir))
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
// serving none. With onlyGone, a root the scanner has again (added back
// meanwhile) is kept.
func (b *rdcw) detach(onlyGone bool, roots ...string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, r := range roots {
		if onlyGone && b.isRoot(r) {
			continue
		}
		b.indexLocked(r, false)
		delete(b.polled, r)
		delete(b.reopen, r)
		delete(b.dirID, r)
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
	// A directory that nothing watches any more starts afresh if it is
	// added again, and one that was deleted is not remembered for ever.
	for hk := range b.failed {
		if !b.usedLocked(hk) {
			delete(b.failed, hk)
		}
	}
}

// usedLocked reports whether a root is, or may again be, served by a
// handle for hk. b.mu is held.
func (b *rdcw) usedLocked(hk handleKey) bool {
	if b.byDir[hk] != nil || len(b.rootsLocked(hk.dir)) > 0 {
		return true
	}
	for _, rs := range b.index {
		for r := range rs {
			if filepath.Dir(r) == hk.dir && b.isRoot(r) {
				return true
			}
		}
	}
	return false
}

func (b *rdcw) remove(path string) error {
	if err := b.scanner.remove(path); err != nil {
		return err
	}
	b.detach(false, path)
	return nil
}

func (b *rdcw) removeUnder(path string) { b.detach(false, b.dropUnder(path)...) }

// prune detaches the roots the scanner no longer has (gone from disk, or
// dropped).
func (b *rdcw) prune() {
	b.mu.Lock()
	var watched []string
	for _, rs := range b.index {
		for r := range rs {
			watched = append(watched, r)
		}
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
		b.detach(true, gone...)
	}
}

// dirsLeft follows directories that left the listing of a root. One below
// a recursive root that still exists somewhere (its file ID opens) was
// moved: the roots below it end without a word, and its new name, when it
// has one in the tree, is a Create that adds it afresh (as on kqueue).
// Otherwise it was deleted, or cannot be found: its roots are rescanned,
// parents first, which reports them removed (with what was in them) when
// they are gone.
func (b *rdcw) dirsLeft(dirs []string) {
	for _, d := range dirs {
		if !b.w.belowRecursive(d) {
			continue
		}
		if b.moved(d) {
			b.detach(false, b.dropTree(d)...)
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

// moved reports whether the directory that was the root d still exists,
// under another name: OpenFileById finds it on the volume of the handle
// that served it, and it is not being deleted.
func (b *rdcw) moved(d string) bool {
	b.mu.Lock()
	id, h := b.dirID[d], b.rootOf[d]
	var hint syscall.Handle
	if h != nil && !h.closing {
		hint = h.h
	}
	if hint == 0 || !id.valid() {
		b.mu.Unlock()
		return false
	}
	// The hint is used under b.mu, so that the handle cannot be closed
	// meanwhile.
	defer b.mu.Unlock()
	desc := fileIDDescriptor{size: uint32(unsafe.Sizeof(fileIDDescriptor{})), id: int64(id.idx)}
	r, _, _ := procOpenFileById.Call(uintptr(hint), uintptr(unsafe.Pointer(&desc)), fileReadAttributes,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE, 0,
		syscall.FILE_FLAG_BACKUP_SEMANTICS)
	if syscall.Handle(r) == syscall.InvalidHandle || r == 0 {
		return false
	}
	fh := syscall.Handle(r)
	defer syscall.CloseHandle(fh)
	var info fileStandardInfo
	if ok, _, _ := procGetFileInformationByHandleEx.Call(uintptr(fh), fileStandardInfoClass,
		uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info)); ok == 0 {
		return false
	}
	return info.deletePending == 0
}

// fileIDDescriptor is FILE_ID_DESCRIPTOR with Type FileIdType: a 64-bit
// file ID in a 16-byte union.
type fileIDDescriptor struct {
	size uint32
	typ  uint32
	id   int64
	_    [8]byte
}

// fileStandardInfo is FILE_STANDARD_INFO.
type fileStandardInfo struct {
	allocationSize int64
	endOfFile      int64
	numberOfLinks  uint32
	deletePending  byte
	directory      byte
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
	if ioErr == nil && n > 0 {
		delete(b.failed, h.hk)
		recs, ok := parseNotify(unsafe.Slice((*byte)(unsafe.Pointer(&h.buf[0])), notifyBufSize)[:min(n, notifyBufSize)])
		if !ok {
			// A record did not fit: what it and those after it named is
			// unknown, so compare everything, as for an overflow.
			bt.all = true
		}
		for _, rec := range recs {
			full := filepath.Join(h.hk.dir, syscall.UTF16ToString(rec.name))
			if rec.action == fileActionModified {
				bt.modified = append(bt.modified, full)
			}
			roots, all := route(h.hk.dir, h.hk.recursive, full, b.rootsLocked)
			bt.all = bt.all || all
			for _, r := range roots {
				bt.roots[r] = true
			}
		}
	} else if ioErr == nil || errors.Is(ioErr, errorNotifyEnumDir) {
		// Zero bytes: more changed than the buffer holds.
		bt.all = true
	} else {
		return b.failLocked(h, bt)
	}
	if err := b.read(h); err != nil {
		return b.failLocked(h, bt)
	}
	return bt
}

// failLocked handles a read that failed, or could not be queued again:
// the directory was deleted (ERROR_ACCESS_DENIED), is being deleted, or
// the file system gave up. The handle is closed first, so that a pending
// delete of the directory can finish; then every root it served is
// rescanned, and process opens a handle again for the roots still there.
// After readFailLimit failures in a row on one directory its roots are
// polled instead. b.mu is held.
func (b *rdcw) failLocked(h *dirHandle, bt *batch) *batch {
	b.failed[h.hk]++
	failed := b.failed[h.hk]
	roots := make([]string, 0, len(h.roots))
	for r := range h.roots {
		roots = append(roots, r)
	}
	b.closeLocked(h)
	for _, r := range roots {
		bt.roots[r] = true
		if failed >= readFailLimit {
			b.setPolledLocked(r)
		}
	}
	if failed >= readFailLimit {
		delete(b.failed, h.hk)
	}
	bt.h, bt.all = nil, true
	return bt
}

// failDeleted fails the own handles of the batch's roots that are being
// deleted, the batch's own handle included. Without POSIX delete
// semantics (FAT, exFAT, SMB, older Windows builds) a deleted directory
// stays, and cannot be listed (ERROR_ACCESS_DENIED), until its last
// handle closes, and the rescan can come before the handle's own failed
// read. Failing the handle now, as that read would, lets the delete
// finish before the rescan, which then reports the removal instead of an
// error. The handle itself says whether a delete is pending, so a folder
// the user may not read the attributes of is not taken for one.
func (b *rdcw) failDeleted(bt *batch) *batch {
	// The queries can be slow on a network share: make them on
	// duplicates of the handles, without b.mu, so a handle closed
	// meanwhile is never used. A duplicate keeps its directory open for
	// the length of one query, which can hold up that directory's delete
	// by as long; accepted.
	type cand struct {
		root string
		h    *dirHandle
		dup  syscall.Handle
	}
	var cands []cand
	self, _ := syscall.GetCurrentProcess()
	b.mu.Lock()
	for r := range bt.roots {
		h := b.rootOf[r]
		if h == nil || h.hk.dir != r || h.closing {
			continue
		}
		var dup syscall.Handle
		if syscall.DuplicateHandle(self, h.h, self, &dup, 0, false, syscall.DUPLICATE_SAME_ACCESS) == nil {
			cands = append(cands, cand{r, h, dup})
		}
	}
	b.mu.Unlock()
	for _, c := range cands {
		pending := deletePending(c.dup)
		syscall.CloseHandle(c.dup)
		if !pending {
			continue
		}
		b.mu.Lock()
		if b.rootOf[c.root] == c.h && !c.h.closing {
			// failLocked clears bt.h, so process opens handles again for
			// the batch's roots still there (attach keeps the ones that
			// have one).
			bt = b.failLocked(c.h, bt)
		}
		b.mu.Unlock()
	}
	return bt
}

// deletePending reports whether the file or directory open as h is being
// deleted (FILE_STANDARD_INFO.DeletePending, which needs no access
// rights).
func deletePending(h syscall.Handle) bool {
	var info fileStandardInfo
	ok, _, _ := procGetFileInformationByHandleEx.Call(uintptr(h), fileStandardInfoClass,
		uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info))
	return ok != 0 && info.deletePending != 0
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
	bt = b.failDeleted(bt)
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
			b.rememberStamp(ev)
		}
	}
	// NTFS updates the size in a directory entry lazily while the writer
	// keeps the file open, so a write can leave the listing unchanged. A
	// FILE_ACTION_MODIFIED for a file the rescan reported nothing for is
	// still a Write, if the file's own size or last-write time moved:
	// Windows sends the same record for a change of other attributes
	// (hidden, archive), and often two records for one save.
	for _, p := range bt.modified {
		b.mu.Lock()
		names := b.rootsLocked(p)
		b.mu.Unlock()
		if len(names) == 0 {
			names = []string{p}
		}
		for _, name := range names {
			if seen[name] {
				continue
			}
			seen[name] = true
			if e, ok := b.fileEntry(name); ok && b.wroteSince(name, stamp{e.size, e.mtime}) {
				b.w.emit(Event{Name: name, Op: Write})
			}
		}
	}
	b.prune()
	// Roots whose handle failed: open one again (or poll them).
	if bt.h == nil {
		for _, r := range order {
			b.scanner.mu.Lock()
			rt := b.scanner.roots[r]
			b.scanner.mu.Unlock()
			if rt != nil {
				b.attach(r, rt.dir, rt.dir && b.isRecursiveRoot(r)) // fails only when closed
			}
		}
	}
}

// fileEntry returns p's entry in the scanner's latest listing, if p is a
// file there: a watched file, or a file entry of a watched directory.
func (b *rdcw) fileEntry(p string) (entry, bool) {
	b.mu.Lock()
	roots := b.rootsLocked(p)
	b.mu.Unlock()
	b.scanner.mu.Lock()
	defer b.scanner.mu.Unlock()
	for _, rp := range roots {
		if r := b.scanner.roots[rp]; r != nil {
			e, ok := r.snap[""]
			return e, ok && !r.dir
		}
	}
	if r := b.scanner.roots[filepath.Dir(p)]; r != nil && r.dir {
		e, ok := r.snap[filepath.Base(p)]
		return e, ok && !e.dir
	}
	return entry{}, false
}

// rememberStamp keeps, for a file the rescan reported written or created,
// its current size and last-write time, which can be ahead of its
// listing: a later modified record of the same save is then no Write.
// Called on the loop's goroutine only.
func (b *rdcw) rememberStamp(ev Event) {
	delete(b.wrote, ev.Name)
	if ev.IsDir || !ev.Op.Has(Write) && !ev.Op.Has(Create) {
		return
	}
	if info, err := os.Lstat(ev.Name); err == nil && !info.IsDir() {
		if len(b.wrote) >= maxWrote {
			clear(b.wrote)
		}
		b.wrote[ev.Name] = stamp{info.Size(), info.ModTime().UnixNano()}
	}
}

// wroteSince reports whether the file at p has another size or
// last-write time than when it was last reported written or created,
// or, if it was not, than listed, and remembers the current ones. os.Lstat reads them from the file itself
// (GetFileAttributesEx), not from its directory entry. Called on the
// loop's goroutine only.
func (b *rdcw) wroteSince(p string, listed stamp) bool {
	info, err := os.Lstat(p)
	if err != nil {
		return false // gone: its rescan reports it
	}
	cur := stamp{info.Size(), info.ModTime().UnixNano()}
	ref, ok := b.wrote[p]
	if !ok {
		ref = listed
	}
	if cur == ref {
		return false
	}
	if len(b.wrote) >= maxWrote {
		clear(b.wrote)
	}
	b.wrote[p] = cur
	return true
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
	b.retryOpen()
}

// reopenAfter is how long a root whose handle could not be opened is
// polled before opening it is tried again; the wait doubles after each
// failed try, up to reopenMax. Variables for tests.
var (
	reopenAfter = 10 * time.Second
	reopenMax   = 5 * time.Minute
)

// retry is when to try opening a polled root's handle again, and how
// long the last wait was.
type retry struct {
	at   time.Time
	wait time.Duration
}

// scheduleLocked sets when to try opening root r's handle again: after
// reopenAfter the first time, then twice the last wait. b.mu is held.
func (b *rdcw) scheduleLocked(r string) {
	wait := reopenAfter
	if prev, ok := b.reopen[r]; ok {
		wait = min(max(2*prev.wait, reopenAfter), reopenMax)
	}
	b.reopen[r] = retry{at: time.Now().Add(wait), wait: wait}
}

// retryOpen tries again to open a handle for the roots attach polled
// because opening failed, once their time has come. It tries each
// directory once, without b.mu and without retryTransient's pauses,
// and attaches only the roots whose directory opened, so a root that
// keeps failing costs one open per try. A root that gets a handle is
// rescanned at once, so that nothing changed between its last poll and
// the open is missed. Called on the loop's goroutine.
func (b *rdcw) retryOpen() {
	now := time.Now()
	b.mu.Lock()
	var due []string
	for r, t := range b.reopen {
		if !now.Before(t.at) {
			due = append(due, r)
		}
	}
	b.mu.Unlock()
	sort.Strings(due)
	opens := map[string]bool{} // directory -> it opened, for this round
	for _, r := range due {
		b.scanner.mu.Lock()
		rt := b.scanner.roots[r]
		b.scanner.mu.Unlock()
		if rt == nil {
			continue // prune drops it
		}
		dir := r
		if !rt.dir {
			dir = filepath.Dir(r)
		}
		b.mu.Lock()
		covered := b.covering(r) != nil || b.byDir[handleKey{dir: dir}] != nil
		b.mu.Unlock()
		if !covered {
			ok, tried := opens[dir]
			if !tried {
				ok = canOpen(dir)
				opens[dir] = ok
			}
			if !ok {
				b.mu.Lock()
				if _, ok := b.reopen[r]; ok {
					b.scheduleLocked(r)
				}
				b.mu.Unlock()
				continue
			}
		}
		b.mu.Lock()
		if !b.polled[r] || b.closed {
			delete(b.reopen, r)
			b.mu.Unlock()
			continue
		}
		delete(b.polled, r) // else attach keeps polling it
		b.mu.Unlock()
		b.attach(r, rt.dir, rt.dir && b.isRecursiveRoot(r)) // polls it again on failure
		b.mu.Lock()
		native := b.rootOf[r] != nil
		if !native && !b.polled[r] && !b.closed {
			b.setPolledLocked(r) // attach did nothing (closing): keep the state whole
		}
		gone := !b.isRoot(r) // removed while attaching
		b.mu.Unlock()
		if gone {
			b.detach(true, r)
		} else if native {
			b.scanner.rescan(r)
		}
	}
}

// canOpen reports whether the directory opens now, in one try.
func canOpen(dir string) bool {
	if openFault != nil && openFault(dir) != nil {
		return false
	}
	p, err := syscall.UTF16PtrFromString(longPath(dir))
	if err != nil {
		return false
	}
	h, err := syscall.CreateFile(p, fileListDirectory,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE,
		nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return false
	}
	syscall.CloseHandle(h)
	return true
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
	// A read that has not completed by now (a stuck network redirector)
	// may still be written to by Windows: its handle is kept for the
	// life of the process rather than handed back to the garbage
	// collector.
	b.mu.Lock()
	for _, h := range b.byKey {
		if h.pending {
			leakedMu.Lock()
			leaked = append(leaked, h)
			leakedMu.Unlock()
		}
	}
	b.mu.Unlock()
	syscall.CloseHandle(b.port)
}

// leaked keeps the buffers of reads that never completed.
var (
	leakedMu sync.Mutex
	leaked   []*dirHandle
)
