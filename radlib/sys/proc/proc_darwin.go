package proc

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
)

// libproc and sysctl constants from <sys/proc_info.h> and <sys/sysctl.h>.
const (
	procPidTaskAllInfo     = 2
	procPidTBSDInfo        = 3
	procPidVnodePathInfo   = 9
	sizeofBSDInfo          = 136
	sizeofTaskInfo         = 96
	sizeofTaskAllInfo      = sizeofBSDInfo + sizeofTaskInfo
	sizeofVnodePathInfo    = 2352
	offsetCdirPath         = 152 // vnode_info_path.vip_path in pvi_cdir
	procPidPathInfoMaxSize = 4096
	ctlKern                = 1
	kernArgMax             = 8
	kernProc               = 14
	kernProcPID            = 1
	kernProcArgs2          = 49
)

// libc holds the libSystem functions, loaded once.
var libc = sync.OnceValues(func() (*libcFuncs, error) {
	l, err := ffi.Open("/usr/lib/libSystem.B.dylib", ffi.RTLD_LAZY)
	if err != nil {
		return nil, fmt.Errorf("proc: %w", err)
	}
	f := &libcFuncs{}
	for _, s := range []struct {
		p    *uintptr
		name string
	}{
		{&f.listAllPids, "proc_listallpids"},
		{&f.pidInfo, "proc_pidinfo"},
		{&f.pidPath, "proc_pidpath"},
		{&f.sysctl, "sysctl"},
		{&f.timebase, "mach_timebase_info"},
	} {
		if *s.p, err = l.Sym(s.name); err != nil {
			return nil, fmt.Errorf("proc: %w", err)
		}
	}
	var tb [2]uint32 // numer, denom
	ffi.Call(f.timebase, uintptr(unsafe.Pointer(&tb[0])))
	f.numer, f.denom = uint64(tb[0]), uint64(tb[1])
	if f.numer == 0 || f.denom == 0 {
		f.numer, f.denom = 1, 1
	}
	return f, nil
})

type libcFuncs struct {
	listAllPids, pidInfo, pidPath, sysctl, timebase uintptr
	numer, denom                                    uint64
}

func list(ctx context.Context) ([]Process, error) {
	f, err := libc()
	if err != nil {
		return nil, err
	}
	n := int(int32(ffi.Call(f.listAllPids, 0, 0)))
	if n <= 0 {
		return nil, errors.New("proc: list: proc_listallpids failed")
	}
	pids := make([]int32, n+64)
	n = int(int32(ffi.Call(f.listAllPids, uintptr(unsafe.Pointer(&pids[0])), uintptr(len(pids)*4))))
	if n <= 0 {
		return nil, errors.New("proc: list: proc_listallpids failed")
	}
	if n > len(pids) {
		n = len(pids)
	}
	users := userNames{}
	var args []byte
	out := make([]Process, 0, n)
	for _, pid := range pids[:n] {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("proc: list: %w", err)
		}
		if p, err := read(f, int(pid), users, &args); err == nil {
			out = append(out, p)
		}
	}
	return out, nil
}

func find(pid int) (Process, error) {
	f, err := libc()
	if err != nil {
		return Process{}, err
	}
	return read(f, pid, userNames{}, new([]byte))
}

// read reads one process. proc_pidinfo for another user's task info
// needs root, so it falls back to the BSD info alone. That is refused
// too unless the effective user matches (a setuid program the caller
// started does not), and it does not find zombies: those are read with
// sysctl KERN_PROC_PID, and only a process that refuses even that is
// returned with its PID alone. args is the buffer of procArgs.
func read(f *libcFuncs, pid int, users userNames, args *[]byte) (Process, error) {
	var buf [sizeofTaskAllInfo]byte
	r := int32(ffi.Call(f.pidInfo, uintptr(pid), procPidTaskAllInfo, 0, uintptr(unsafe.Pointer(&buf[0])), sizeofTaskAllInfo))
	haveTask := r == sizeofTaskAllInfo
	if !haveTask {
		r = int32(ffi.Call(f.pidInfo, uintptr(pid), procPidTBSDInfo, 0, uintptr(unsafe.Pointer(&buf[0])), sizeofBSDInfo))
		if r != sizeofBSDInfo {
			// kill(0, 0) and kill(-n, 0) address process groups, not pid.
			// PID 0, the kernel, stays out of List for a normal user.
			if pid > 0 {
				if k, ok := kinfoProc(f, pid); ok {
					return readKinfo(f, pid, k, users), nil
				}
				if err := syscall.Kill(pid, 0); err == nil || errors.Is(err, syscall.EPERM) {
					return Process{PID: pid, UID: -1}, nil
				}
			}
			return Process{}, fmt.Errorf("proc: %d: %w", pid, ErrNotFound)
		}
	}
	le := binary.LittleEndian // both macOS architectures
	u32 := func(off int) uint32 { return le.Uint32(buf[off:]) }
	u64 := func(off int) uint64 { return le.Uint64(buf[off:]) }
	p := Process{
		PID:    int(u32(12)),
		PPID:   int(u32(16)),
		UID:    int(u32(20)),
		PGID:   int(u32(100)),
		Zombie: u32(4) == szomb,
		Start:  time.Unix(int64(u64(120)), int64(u64(128))*1000),
	}
	p.User = users.name(p.UID)
	p.Name = cstr(buf[64:96])
	if p.Name == "" {
		p.Name = cstr(buf[48:64])
	}
	if haveTask {
		t := sizeofBSDInfo
		p.RSS = u64(t + 8)
		abs := u64(t+16) + u64(t+24) // pti_total_user + pti_total_system
		p.CPU = time.Duration(abs/f.denom*f.numer + abs%f.denom*f.numer/f.denom)
	}
	p.Exe = pidPath(f, pid)
	p.Args, p.ArgsTruncated = procArgs(f, pid, args)
	return p, nil
}

// readKinfo completes a process of which only kinfo_proc can be read.
// The kernel refuses its task info (CPU time, resident memory) and
// command line, but not the path of its executable.
func readKinfo(f *libcFuncs, pid int, k kinfoFields, users userNames) Process {
	p := Process{
		PID:    pid,
		PPID:   k.ppid,
		PGID:   k.pgid,
		Name:   k.comm,
		UID:    k.uid,
		User:   users.name(k.uid),
		Start:  k.start,
		Zombie: k.zombie,
	}
	if p.Zombie {
		return p
	}
	exe := pidPath(f, pid)
	// The path was asked for by PID: keep it only if the same process
	// still has the PID, so that one that ended in between does not get
	// the path of the next.
	if again, ok := kinfoProc(f, pid); ok && again.start.Equal(k.start) {
		p.Exe = exe
		p.Name = longName(k.comm, exe)
	}
	return p
}

// kinfoProc asks sysctl KERN_PROC_PID for one process.
func kinfoProc(f *libcFuncs, pid int) (kinfoFields, bool) {
	var buf [sizeofKinfoProc]byte
	mib := [4]int32{ctlKern, kernProc, kernProcPID, int32(pid)}
	size := uintptr(len(buf))
	if int32(ffi.Call(f.sysctl, uintptr(unsafe.Pointer(&mib[0])), 4, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0, 0)) != 0 || size > uintptr(len(buf)) {
		return kinfoFields{}, false
	}
	return parseKinfoProc(buf[:size], pid)
}

// pidPath returns the path of a process's executable, or "".
func pidPath(f *libcFuncs, pid int) string {
	var path [procPidPathInfoMaxSize]byte
	n := int32(ffi.Call(f.pidPath, uintptr(pid), uintptr(unsafe.Pointer(&path[0])), procPidPathInfoMaxSize))
	if n <= 0 || n > procPidPathInfoMaxSize {
		return ""
	}
	return cstr(path[:n])
}

func cstr(b []byte) string {
	for i, c := range b {
		if c == 0 {
			return string(b[:i])
		}
	}
	return string(b)
}

// procArgs reads a process's arguments with sysctl KERN_PROCARGS2. That
// wants a buffer of ARG_MAX, 1 MiB, so *keep has it for the next process:
// one for each of several hundred was garbage of several hundred MiB every
// time a Group was started or ended.
func procArgs(f *libcFuncs, pid int, keep *[]byte) ([]string, bool) {
	if *keep == nil {
		argMax := int32(0)
		mib := [2]int32{ctlKern, kernArgMax}
		size := uintptr(4)
		if ffi.Call(f.sysctl, uintptr(unsafe.Pointer(&mib[0])), 2, uintptr(unsafe.Pointer(&argMax)), uintptr(unsafe.Pointer(&size)), 0, 0) != 0 || argMax <= 0 {
			return nil, false
		}
		*keep = make([]byte, min(argMax, 4<<20))
	}
	buf := *keep
	mib := [3]int32{ctlKern, kernProcArgs2, int32(pid)}
	size := uintptr(len(buf))
	if int32(ffi.Call(f.sysctl, uintptr(unsafe.Pointer(&mib[0])), 3, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0, 0)) != 0 {
		return nil, false
	}
	if size > uintptr(len(buf)) {
		size = uintptr(len(buf))
	}
	_, args, trunc, ok := parseProcArgs(buf[:size], MaxArgBytes, true)
	if !ok {
		return nil, false
	}
	return args, trunc
}

func cwd(pid int) (string, error) {
	f, err := libc()
	if err != nil {
		return "", err
	}
	buf := make([]byte, sizeofVnodePathInfo)
	r := int32(ffi.Call(f.pidInfo, uintptr(pid), procPidVnodePathInfo, 0, uintptr(unsafe.Pointer(&buf[0])), sizeofVnodePathInfo))
	if r != sizeofVnodePathInfo {
		if err := syscall.Kill(pid, 0); err != nil && !errors.Is(err, syscall.EPERM) {
			return "", fmt.Errorf("proc: cwd %d: %w", pid, ErrNotFound)
		}
		return "", fmt.Errorf("proc: cwd %d: %w", pid, fs.ErrPermission)
	}
	return cstr(buf[offsetCdirPath : offsetCdirPath+1024]), nil
}

// sendSignal sends SIGTERM or SIGKILL to p if it is still the process that
// started at p.Start. macOS has no pidfd, so a small window remains
// between the check and the signal.
func sendSignal(p Process, force bool) error {
	if p.PID <= 0 { // kill(0) and kill(-n) signal whole process groups
		return nil
	}
	sig := syscall.SIGTERM
	if force {
		sig = syscall.SIGKILL
	}
	q, err := find(p.PID)
	if err != nil || !sameStart(p, q) {
		return nil
	}
	return sigErr(p.PID, syscall.Kill(p.PID, sig))
}

func sigErr(pid int, err error) error {
	if err == nil || errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return fmt.Errorf("proc: signal %d: %w", pid, err)
}

func signalCheck(p Process) error {
	if p.PID <= 0 {
		return fmt.Errorf("proc: signal %d: %w", p.PID, ErrNotFound)
	}
	return sigErr(p.PID, syscall.Kill(p.PID, 0))
}
