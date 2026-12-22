//go:build darwin || freebsd || netbsd || openbsd || dragonfly

package fswatch

import (
	"os"
	"sort"
	"sync"
	"syscall"
)

// kqueue tells the scanner when something changed under a watched path; the
// scanner works out what. A directory's kqueue event says only that its
// entries changed, and a file's contents changing says nothing about its
// directory, so each file inside a watched directory is watched too.
//
// One path can matter to several roots: a recursive watch makes every
// directory a root of its own and also an entry of its parent's root. A
// single descriptor serves them all and an event rescans each of them.
type kqueue struct {
	*scanner
	kq   int
	wake [2]int // pipe to interrupt kevent on Close

	mu    sync.Mutex
	files map[string]*watched // watched path (roots and their entries)
	byFD  map[uintptr]*watched
}

func newNative(w *Watcher) (backend, error) {
	kq, err := syscall.Kqueue()
	if err != nil {
		return nil, os.NewSyscallError("kqueue", err)
	}
	syscall.CloseOnExec(kq)
	k := &kqueue{scanner: newScanner(w), kq: kq, files: map[string]*watched{}, byFD: map[uintptr]*watched{}}
	k.scanner.left = k.dirsLeft
	k.scanner.moved = func(d string) bool {
		moved, followed := k.moved(d)
		return moved && followed && k.w.belowRecursive(d)
	}
	if err := syscall.Pipe(k.wake[:]); err != nil {
		syscall.Close(kq)
		return nil, os.NewSyscallError("pipe", err)
	}
	syscall.CloseOnExec(k.wake[0])
	syscall.CloseOnExec(k.wake[1])
	var ev syscall.Kevent_t
	syscall.SetKevent(&ev, k.wake[0], syscall.EVFILT_READ, syscall.EV_ADD)
	if _, err := syscall.Kevent(kq, []syscall.Kevent_t{ev}, nil, nil); err != nil {
		syscall.Close(kq)
		return nil, os.NewSyscallError("kevent", err)
	}
	w.wg.Add(1)
	go k.loop()
	return k, nil
}

const vnodeNotes = syscall.NOTE_DELETE | syscall.NOTE_WRITE | syscall.NOTE_EXTEND |
	syscall.NOTE_ATTRIB | syscall.NOTE_LINK | syscall.NOTE_RENAME | syscall.NOTE_REVOKE

// watchFile starts watching one path on behalf of a root. id is the
// path's identity in the root's latest scan, or zero. A descriptor follows
// the file, not the name: when the name now stands for another file (it was
// replaced by rename, as editors save), the old descriptor is dropped and
// the new file opened (#371).
func (k *kqueue) watchFile(path, rootPath string, id fileID) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	roots := map[string]bool{rootPath: true}
	if wf, ok := k.files[path]; ok {
		if !id.valid() || !wf.id.valid() || wf.id == id {
			wf.roots[rootPath] = true
			return nil
		}
		roots = wf.roots
		roots[rootPath] = true
		delete(k.byFD, wf.f.Fd())
		delete(k.files, path)
		wf.f.Close()
	}
	f, err := os.OpenFile(path, openFlags, 0)
	if err != nil {
		return err
	}
	var ev syscall.Kevent_t
	syscall.SetKevent(&ev, int(f.Fd()), syscall.EVFILT_VNODE, syscall.EV_ADD|syscall.EV_CLEAR)
	ev.Fflags = vnodeNotes
	if _, err := syscall.Kevent(k.kq, []syscall.Kevent_t{ev}, nil, nil); err != nil {
		f.Close()
		return os.NewSyscallError("kevent", err)
	}
	wf := &watched{f: f, id: id, roots: roots}
	k.files[path] = wf
	k.byFD[f.Fd()] = wf
	return nil
}

// unwatchFile drops rootPath's interest in path, and the descriptor once
// no root needs it.
func (k *kqueue) unwatchFile(path, rootPath string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	wf, ok := k.files[path]
	if !ok {
		return
	}
	delete(wf.roots, rootPath)
	if len(wf.roots) > 0 {
		return
	}
	delete(k.byFD, wf.f.Fd())
	delete(k.files, path)
	wf.f.Close() // closing the descriptor drops its kevent
}

// owned lists the paths watched on behalf of rootPath.
func (k *kqueue) owned(rootPath string) []string {
	k.mu.Lock()
	defer k.mu.Unlock()
	var out []string
	for p, wf := range k.files {
		if wf.roots[rootPath] {
			out = append(out, p)
		}
	}
	return out
}

func (k *kqueue) add(path string) error {
	if err := k.scanner.add(path); err != nil {
		return err
	}
	return k.sync(path)
}

// sync makes the set of watched descriptors match the root's contents.
func (k *kqueue) sync(path string) error {
	k.scanner.mu.Lock()
	r := k.scanner.roots[path]
	var names []string
	var ids []fileID
	var self fileID // a watched file's own identity; a directory keeps its descriptor
	if r != nil && !r.dir {
		self = r.snap[""].id
	}
	if r != nil && r.dir {
		for n, e := range r.snap {
			names = append(names, n)
			ids = append(ids, e.id)
		}
	}
	k.scanner.mu.Unlock()
	if r == nil {
		// The root is gone (deleted, or removed meanwhile): drop every
		// descriptor it holds, so none leaks and a later Add of the same
		// path opens the new file (#371).
		for _, p := range k.owned(path) {
			k.unwatchFile(p, path)
		}
		return nil
	}
	if err := k.watchFile(path, path, self); err != nil {
		return err
	}
	want := map[string]bool{path: true}
	for i, n := range names {
		child := path + string(os.PathSeparator) + n
		want[child] = true
		k.watchFile(child, path, ids[i]) // a file that vanished already is not an error
	}
	for _, p := range k.owned(path) {
		if !want[p] {
			k.unwatchFile(p, path)
		}
	}
	return nil
}

func (k *kqueue) remove(path string) error {
	if err := k.scanner.remove(path); err != nil {
		return err
	}
	for _, p := range k.owned(path) {
		k.unwatchFile(p, path)
	}
	return nil
}

// removeUnder forgets the roots below path and closes the descriptors
// that only they needed, in one pass over the table.
func (k *kqueue) removeUnder(path string) { k.unroot(k.dropUnder(path)) }

// dirsLeft follows directories that left the listing of a root: renamed,
// moved away, removed or replaced. One below a recursive root was added
// by the watcher under the name it had. If it still exists somewhere, it
// was moved: the watch of that name and of every root below it ends, so
// no descriptor leaks and nothing is reported later under a name the
// directory no longer has, or from outside the tree (#564, #523 on
// kqueue). Its new name, when it has one in the tree, is a Create that
// adds it afresh. A deleted directory is left to its own watch, which
// reports it and what was in it removed, as before.
func (k *kqueue) dirsLeft(dirs []string) {
	for _, d := range dirs {
		if !k.w.belowRecursive(d) {
			continue
		}
		// One without a descriptor has no watch of its own to report it.
		if moved, followed := k.moved(d); moved || !followed {
			k.unroot(k.dropTree(d))
		}
	}
}

// moved reports whether the directory that was watched as path still
// exists, under another name, and whether it has a descriptor to tell by
// (followed). The descriptor follows it through a rename;
// one that was removed has no link left. On macOS the link count of a
// directory just removed can still be above zero, so there the name the
// system has for the descriptor must exist as well.
func (k *kqueue) moved(path string) (moved, followed bool) {
	k.mu.Lock() // held so that Remove cannot close the descriptor meanwhile
	defer k.mu.Unlock()
	wf := k.files[path]
	if wf == nil {
		return false, false
	}
	fd := wf.f.Fd()
	var st syscall.Stat_t
	if syscall.Fstat(int(fd), &st) != nil {
		return true, true
	}
	return st.Nlink != 0 && nameExists(fd), true
}

// unroot drops the interest of the given roots in every watched path and
// closes the descriptors that no root needs any more.
func (k *kqueue) unroot(roots []string) {
	if len(roots) == 0 {
		return
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	for _, wf := range unrootFiles(k.files, k.byFD, roots) {
		wf.f.Close() // closing the descriptor drops its kevent
	}
}

func (k *kqueue) close() error {
	syscall.Write(k.wake[1], []byte{1})
	return nil
}

func (k *kqueue) loop() {
	defer k.w.wg.Done()
	defer func() {
		syscall.Close(k.wake[0])
		syscall.Close(k.wake[1])
		syscall.Close(k.kq)
		k.mu.Lock()
		for _, wf := range k.files {
			wf.f.Close()
		}
		k.files, k.byFD = nil, nil
		k.mu.Unlock()
	}()
	evs := make([]syscall.Kevent_t, 64)
	for {
		n, err := syscall.Kevent(k.kq, nil, evs, nil)
		if err != nil {
			if err == syscall.EINTR {
				continue
			}
			k.w.fail(os.NewSyscallError("kevent", err))
			return
		}
		roots := map[string]bool{}
		for _, ev := range evs[:n] {
			if int(ev.Ident) == k.wake[0] {
				return
			}
			k.mu.Lock()
			if wf := k.byFD[uintptr(ev.Ident)]; wf != nil {
				for r := range wf.roots {
					roots[r] = true
				}
			}
			k.mu.Unlock()
		}
		// Parents first: a parent's rescan drops the roots of a
		// directory renamed away before their own events would report
		// the old name gone.
		order := make([]string, 0, len(roots))
		for root := range roots {
			order = append(order, root)
		}
		sort.Strings(order)
		for _, root := range order {
			k.scanner.rescan(root)
			k.sync(root)
		}
	}
}
