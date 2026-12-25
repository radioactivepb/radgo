package proc

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// procRoot is where procfs is mounted; tests do not change it.
const procRoot = "/proc"

// sysInfo holds the boot time and clock tick rate, read once.
var sysInfo = sync.OnceValues(func() (time.Time, uint64) {
	return bootTime(), clockTicks()
})

// bootTime reads btime from /proc/stat.
func bootTime() time.Time {
	b, err := os.ReadFile(procRoot + "/stat")
	if err != nil {
		return time.Time{}
	}
	for _, line := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(line, "btime "); ok {
			if n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil {
				return time.Unix(n, 0)
			}
		}
	}
	return time.Time{}
}

// clockTicks reads AT_CLKTCK from the auxiliary vector (what
// sysconf(_SC_CLK_TCK) returns), defaulting to 100.
func clockTicks() uint64 {
	b, err := os.ReadFile(procRoot + "/self/auxv")
	if err == nil {
		w := int(unsafe.Sizeof(uintptr(0)))
		for len(b) >= 2*w {
			var k, v uint64
			if w == 8 {
				k, v = binary.NativeEndian.Uint64(b), binary.NativeEndian.Uint64(b[8:])
			} else {
				k, v = uint64(binary.NativeEndian.Uint32(b)), uint64(binary.NativeEndian.Uint32(b[4:]))
			}
			if k == 17 && v > 0 { // AT_CLKTCK
				return v
			}
			if k == 0 {
				break
			}
			b = b[2*w:]
		}
	}
	return 100
}

func list(ctx context.Context) ([]Process, error) {
	d, err := os.Open(procRoot)
	if err != nil {
		return nil, fmt.Errorf("proc: list: %w", err)
	}
	defer d.Close()
	names, err := d.Readdirnames(-1)
	if err != nil {
		return nil, fmt.Errorf("proc: list: %w", err)
	}
	users := userNames{}
	out := make([]Process, 0, len(names))
	for _, n := range names {
		pid, err := strconv.Atoi(n)
		if err != nil || pid <= 0 {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("proc: list: %w", err)
		}
		p, err := read(pid, users)
		if errors.Is(err, ErrNotFound) || errors.Is(err, fs.ErrPermission) {
			continue // ended while listing, or hidden from us (hidepid)
		}
		if err != nil {
			// Without it the list would pass for complete, and EndTree
			// would take a live process for an ended one.
			return nil, fmt.Errorf("proc: list: %w", err)
		}
		out = append(out, p)
	}
	return out, nil
}

func find(pid int) (Process, error) {
	p, err := read(pid, userNames{})
	if err != nil {
		return Process{}, err
	}
	return p, nil
}

// read reads one process from /proc. Only a missing or unparsable stat
// file is an error; the rest is best effort.
func read(pid int, users userNames) (Process, error) {
	dir := procRoot + "/" + strconv.Itoa(pid)
	b, err := readCapped(dir+"/stat", 4096)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ESRCH) {
			return Process{}, fmt.Errorf("proc: %d: %w", pid, ErrNotFound)
		}
		return Process{}, fmt.Errorf("proc: %d: %w", pid, err)
	}
	st, err := parseStat(b)
	if err != nil {
		return Process{}, fmt.Errorf("proc: %d: %w", pid, err)
	}
	boot, hz := sysInfo()
	p := Process{
		PID:    pid,
		PPID:   st.ppid,
		PGID:   st.pgrp,
		Name:   st.comm,
		UID:    -1,
		CPU:    ticks(st.utime+st.stime, hz),
		RSS:    uint64(st.rss) * uint64(os.Getpagesize()),
		Zombie: st.state == 'Z' || st.state == 'X',
	}
	if !boot.IsZero() {
		p.Start = boot.Add(ticks(st.starttime, hz))
	}
	if fi, err := os.Stat(dir); err == nil {
		if s, ok := fi.Sys().(*syscall.Stat_t); ok {
			p.UID = int(s.Uid)
			p.User = users.name(p.UID)
		}
	}
	if exe, err := os.Readlink(dir + "/exe"); err == nil {
		p.Exe = exe
		base := filepath.Base(strings.TrimSuffix(exe, " (deleted)"))
		if st.comm != "" && strings.HasPrefix(base, st.comm) {
			p.Name = base
		}
	}
	if cl, err := readCapped(dir+"/cmdline", MaxArgBytes+1); err == nil && len(cl) > 0 {
		p.Args, p.ArgsTruncated = splitNul(cl, MaxArgBytes)
	}
	return p, nil
}

func ticks(n, hz uint64) time.Duration {
	sec := n / hz
	rem := n % hz
	return time.Duration(sec)*time.Second + time.Duration(rem)*time.Second/time.Duration(hz)
}

// readCapped reads at most max bytes of a file.
func readCapped(name string, max int64) ([]byte, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, max))
}

func cwd(pid int) (string, error) {
	s, err := os.Readlink(procRoot + "/" + strconv.Itoa(pid) + "/cwd")
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			if _, e := os.Stat(procRoot + "/" + strconv.Itoa(pid)); e != nil {
				return "", fmt.Errorf("proc: cwd %d: %w", pid, ErrNotFound)
			}
		}
		var pe *fs.PathError
		if errors.As(err, &pe) {
			err = pe.Err
		}
		return "", fmt.Errorf("proc: cwd %d: %w", pid, err)
	}
	return s, nil
}

// Linux system call numbers. Since 5.1 new calls share one number on
// every architecture, except that MIPS adds its ABI's base (4000 for
// o32, 5000 for n64; Go has no n32 port).
var (
	sysPidfdSendSignal = mipsSyscallBase() + 424
	sysPidfdOpen       = mipsSyscallBase() + 434
)

func mipsSyscallBase() uintptr {
	switch runtime.GOARCH {
	case "mips", "mipsle":
		return 4000
	case "mips64", "mips64le":
		return 5000
	}
	return 0
}

// noPidfd is set once pidfd_open has returned ENOSYS.
var noPidfd struct {
	sync.Mutex
	set bool
}

// sendSignal sends SIGTERM or SIGKILL to p if it is still the process that
// started at p.Start. With pidfds the check and the signal cannot race
// with PID reuse; without them (before Linux 5.3) a small window
// remains.
func sendSignal(p Process, force bool) error {
	if p.PID <= 0 { // kill(0) and kill(-n) signal whole process groups
		return nil
	}
	sig := syscall.SIGTERM
	if force {
		sig = syscall.SIGKILL
	}
	noPidfd.Lock()
	skip := noPidfd.set
	noPidfd.Unlock()
	if !skip {
		fd, _, e := syscall.Syscall(sysPidfdOpen, uintptr(p.PID), 0, 0)
		switch {
		case e == 0:
			defer syscall.Close(int(fd))
			if !stillSame(p) {
				return nil
			}
			_, _, e = syscall.Syscall6(sysPidfdSendSignal, fd, uintptr(sig), 0, 0, 0, 0)
			return sigErr(p.PID, e)
		case e == syscall.ENOSYS:
			noPidfd.Lock()
			noPidfd.set = true
			noPidfd.Unlock()
		case e == syscall.ESRCH:
			return nil
		}
	}
	if !stillSame(p) {
		return nil
	}
	return sigErr(p.PID, syscall.Kill(p.PID, sig))
}

func stillSame(p Process) bool {
	q, err := find(p.PID)
	return err == nil && sameStart(p, q)
}

func sigErr(pid int, err error) error {
	if err == nil || err == syscall.Errno(0) || errors.Is(err, syscall.ESRCH) {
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
