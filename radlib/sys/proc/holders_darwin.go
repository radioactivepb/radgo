package proc

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"slices"
	"sync"
	"syscall"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
)

// pidFDInfo is proc_pidfdinfo, which only Holders needs.
var pidFDInfo = sync.OnceValues(func() (uintptr, error) {
	l, err := ffi.Open("/usr/lib/libSystem.B.dylib", ffi.RTLD_LAZY)
	if err != nil {
		return 0, fmt.Errorf("proc: %w", err)
	}
	fn, err := l.Sym("proc_pidfdinfo")
	if err != nil {
		return 0, fmt.Errorf("proc: %w", err)
	}
	return fn, nil
})

type holderReader struct {
	f      *libcFuncs
	fdInfo uintptr
}

func findHolders(ctx context.Context, dir string) ([]Holder, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, fmt.Errorf("proc: holders: %w", err)
	}
	f, err := libc()
	if err != nil {
		return nil, false, err
	}
	fdInfo, err := pidFDInfo()
	if err != nil {
		return nil, false, err
	}
	r := holderReader{f, fdInfo}
	dir, err = resolveDir(dir)
	if err != nil {
		return nil, false, err
	}
	dir = r.kernelPath(dir)
	pids, err := r.allPids()
	if err != nil {
		return nil, false, err
	}

	euid := os.Geteuid()
	users := userNames{}
	var args []byte
	complete := true
	var out []Holder
	for _, pid := range pids {
		if err := ctx.Err(); err != nil {
			return nil, false, fmt.Errorf("proc: holders: %w", err)
		}
		if pid <= 0 || pid == os.Getpid() {
			continue
		}
		uid, running, ok := r.owner(pid)
		if !ok {
			// The system tells anyone whose a process is, so either it
			// has ended or this program may not look (a sandbox).
			if !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
				complete = false
			}
			continue
		}
		if uid != euid || !running {
			continue
		}
		set := &pathSet{dir: dir}
		if !r.readHeld(ctx, pid, set) {
			// A process that is ending refuses to be read.
			if _, running, ok := r.owner(pid); ok && running {
				complete = false
			}
		}
		if len(set.paths) == 0 {
			continue
		}
		p, err := read(f, pid, users, &args)
		if err != nil {
			continue // ended, so it holds nothing any more
		}
		out = append(out, Holder{Process: p, Paths: set.sorted()})
	}
	if err := ctx.Err(); err != nil {
		return nil, false, fmt.Errorf("proc: holders: %w", err)
	}
	return out, complete, nil
}

// allPids returns every PID, sorted.
func (r holderReader) allPids() ([]int, error) {
	n := int(int32(ffi.Call(r.f.listAllPids, 0, 0)))
	if n <= 0 {
		return nil, errors.New("proc: holders: proc_listallpids failed")
	}
	buf := make([]int32, n+64)
	n = int(int32(ffi.Call(r.f.listAllPids, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)*4))))
	if n <= 0 {
		return nil, errors.New("proc: holders: proc_listallpids failed")
	}
	out := make([]int, 0, min(n, len(buf)))
	for _, pid := range buf[:min(n, len(buf))] {
		out = append(out, int(pid))
	}
	slices.Sort(out)
	return out, nil
}

// owner returns a process's effective user ID and whether it is running
// (neither a zombie nor exiting).
func (r holderReader) owner(pid int) (uid int, running, ok bool) {
	var b [sizeofShortBSDInfo]byte
	// The argument 1 asks for zombies too.
	n := int32(ffi.Call(r.f.pidInfo, uintptr(pid), procPidTShortBSDInfo, 1, uintptr(unsafe.Pointer(&b[0])), sizeofShortBSDInfo))
	if n != sizeofShortBSDInfo {
		return 0, false, false
	}
	le := binary.LittleEndian
	uid = int(le.Uint32(b[offsetShortUID:]))
	running = le.Uint32(b[offsetShortStatus:]) != szomb && le.Uint32(b[offsetShortFlags:])&procFlagInExit == 0
	return uid, running, true
}

// readHeld adds to set what a process holds, and reports whether all of
// it could be read.
func (r holderReader) readHeld(ctx context.Context, pid int, set *pathSet) bool {
	ok := true

	vp := make([]byte, sizeofVnodePathInfo)
	if int32(ffi.Call(r.f.pidInfo, uintptr(pid), procPidVnodePathInfo, 0, uintptr(unsafe.Pointer(&vp[0])), sizeofVnodePathInfo)) == sizeofVnodePathInfo {
		set.add(cstr(vp[offsetCdirPath : offsetCdirPath+xnuMaxPathLen]))
	} else {
		ok = false
	}

	fds, listed := r.vnodeFDs(pid)
	ok = ok && listed
	var unread []int
	for _, fd := range fds {
		if path, got := r.fdPath(pid, fd); got {
			set.add(path)
		} else {
			unread = append(unread, fd)
		}
	}
	if len(unread) > 0 {
		// Closed meanwhile, unless it is still in the list.
		now, _ := r.vnodeFDs(pid)
		for _, fd := range unread {
			if slices.Contains(now, fd) {
				ok = false
			}
		}
	}

	// Mapped files: walk the regions upwards from address 0. The call
	// fails past the last one.
	buf := make([]byte, sizeofRegionWithPathInfo)
	var addr uint64
	for i := range 1 << 20 {
		if i%256 == 255 && ctx.Err() != nil {
			break // the caller reports ctx's error
		}
		if int32(ffi.Call(r.f.pidInfo, uintptr(pid), procPidRegionPathInfo, uintptr(addr), uintptr(unsafe.Pointer(&buf[0])), sizeofRegionWithPathInfo)) != sizeofRegionWithPathInfo {
			if i == 0 {
				ok = false
			}
			break
		}
		set.add(cstr(buf[offsetRegionPath : offsetRegionPath+xnuMaxPathLen]))
		le := binary.LittleEndian
		next := le.Uint64(buf[offsetRegionAddress:]) + le.Uint64(buf[offsetRegionSize:])
		if next <= addr {
			break
		}
		addr = next
	}
	return ok
}

// vnodeFDs returns a process's descriptors of files and folders, and
// whether the list could be read.
func (r holderReader) vnodeFDs(pid int) ([]int, bool) {
	// Without a buffer the call returns the bytes needed.
	n := int32(ffi.Call(r.f.pidInfo, uintptr(pid), procPidListFDs, 0, 0, 0))
	if n <= 0 {
		return nil, false
	}
	size := int(n) + 32*sizeofFDInfo
	for {
		buf := make([]byte, size)
		n = int32(ffi.Call(r.f.pidInfo, uintptr(pid), procPidListFDs, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf))))
		if n < 0 || int(n) > len(buf) {
			return nil, false
		}
		full := int(n)+sizeofFDInfo > len(buf)
		if full && size < 16<<20 {
			size *= 2 // more were opened meanwhile
			continue
		}
		le := binary.LittleEndian
		var out []int
		for off := 0; off+sizeofFDInfo <= int(n); off += sizeofFDInfo {
			if le.Uint32(buf[off+offsetFDType:]) == proxFDTypeVnode {
				out = append(out, int(int32(le.Uint32(buf[off:]))))
			}
		}
		return out, !full
	}
}

// fdPath returns the path of one descriptor of a file or folder.
func (r holderReader) fdPath(pid, fd int) (string, bool) {
	buf := make([]byte, sizeofVnodeFDInfoWithPath)
	if int32(ffi.Call(r.fdInfo, uintptr(pid), uintptr(fd), procPidFDVnodePathInfo, uintptr(unsafe.Pointer(&buf[0])), sizeofVnodeFDInfoWithPath)) != sizeofVnodeFDInfoWithPath {
		return "", false
	}
	return cstr(buf[offsetFDPath : offsetFDPath+xnuMaxPathLen]), true
}

// kernelPath returns dir as the system itself spells it, which is how it
// reports what others hold: in the case stored on the volume, and by the
// firmlinked name. It returns dir unchanged when it cannot tell.
func (r holderReader) kernelPath(dir string) string {
	// O_EVTONLY does not keep the volume from being unmounted.
	fd, err := syscall.Open(dir, syscall.O_EVTONLY|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return dir
	}
	defer syscall.Close(fd)
	if p, ok := r.fdPath(os.Getpid(), fd); ok && p != "" {
		return p
	}
	return dir
}
