//go:build darwin || freebsd || netbsd || openbsd || dragonfly

package fswatch

import (
	"os"
	"sync"
	"syscall"
)

// kqueue tells the scanner when something changed under a watched path; the
// scanner works out what. A directory's kqueue event says only that its
// entries changed, and a file's contents changing says nothing about its
// directory, so each file inside a watched directory is watched too.
type kqueue struct {
	*scanner
	kq   int
	wake [2]int // pipe to interrupt kevent on Close

	mu    sync.Mutex
	files map[string]*os.File // watched path (roots and their entries) -> open file
	owner map[uintptr]string  // fd -> the root to rescan
}

func newNative(w *Watcher) (backend, error) {
	kq, err := syscall.Kqueue()
	if err != nil {
		return nil, os.NewSyscallError("kqueue", err)
	}
	syscall.CloseOnExec(kq)
	k := &kqueue{scanner: newScanner(w), kq: kq, files: map[string]*os.File{}, owner: map[uintptr]string{}}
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

// watchFile starts watching one path on behalf of a root.
func (k *kqueue) watchFile(path, rootPath string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if _, ok := k.files[path]; ok {
		return nil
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
	k.files[path] = f
	k.owner[f.Fd()] = rootPath
	return nil
}

func (k *kqueue) unwatchFile(path string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if f, ok := k.files[path]; ok {
		delete(k.owner, f.Fd())
		delete(k.files, path)
		f.Close() // closing the descriptor drops its kevent
	}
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
	if r != nil && r.dir {
		for n := range r.snap {
			names = append(names, n)
		}
	}
	k.scanner.mu.Unlock()
	if r == nil {
		return nil
	}
	if err := k.watchFile(path, path); err != nil {
		return err
	}
	want := map[string]bool{path: true}
	for _, n := range names {
		child := path + string(os.PathSeparator) + n
		want[child] = true
		k.watchFile(child, path) // a file that vanished already is not an error
	}
	k.mu.Lock()
	var stale []string
	for p := range k.files {
		if k.ownerPath(p) == path && !want[p] {
			stale = append(stale, p)
		}
	}
	k.mu.Unlock()
	for _, p := range stale {
		k.unwatchFile(p)
	}
	return nil
}

func (k *kqueue) ownerPath(p string) string {
	if f, ok := k.files[p]; ok {
		return k.owner[f.Fd()]
	}
	return ""
}

func (k *kqueue) remove(path string) error {
	if err := k.scanner.remove(path); err != nil {
		return err
	}
	k.mu.Lock()
	var drop []string
	for p := range k.files {
		if k.ownerPath(p) == path {
			drop = append(drop, p)
		}
	}
	k.mu.Unlock()
	for _, p := range drop {
		k.unwatchFile(p)
	}
	return nil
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
		for _, f := range k.files {
			f.Close()
		}
		k.files = nil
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
			root, ok := k.owner[uintptr(ev.Ident)]
			k.mu.Unlock()
			if ok {
				roots[root] = true
			}
		}
		for root := range roots {
			k.scanner.rescan(root)
			k.sync(root)
		}
	}
}
