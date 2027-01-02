package proc

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/internal/winshell"
	"git.radon.win/radon/radgo/radlib/sys/win32"
)

var (
	kernel32 = win32.NewDLL("kernel32.dll")
	ntdll    = win32.NewDLL("ntdll.dll")
	user32   = win32.NewDLL("user32.dll")

	procQueryFullProcessImageNameW = kernel32.Proc("QueryFullProcessImageNameW")
	procK32GetProcessMemoryInfo    = kernel32.Proc("K32GetProcessMemoryInfo")
	procReadProcessMemory          = kernel32.Proc("ReadProcessMemory")
	procIsWow64Process             = kernel32.Proc("IsWow64Process")
	procCreateJobObjectW           = kernel32.Proc("CreateJobObjectW")
	procAssignProcessToJobObject   = kernel32.Proc("AssignProcessToJobObject")
	procTerminateJobObject         = kernel32.Proc("TerminateJobObject")
	procQueryInformationJobObject  = kernel32.Proc("QueryInformationJobObject")
	procGenerateConsoleCtrlEvent   = kernel32.Proc("GenerateConsoleCtrlEvent")
	procNtQueryInformationProcess  = ntdll.Proc("NtQueryInformationProcess")
	procNtResumeProcess            = ntdll.Proc("NtResumeProcess")
	procEnumWindows                = user32.Proc("EnumWindows")
	procGetWindowThreadProcessId   = user32.Proc("GetWindowThreadProcessId")
	procIsWindowVisible            = user32.Proc("IsWindowVisible")
	procPostMessageW               = user32.Proc("PostMessageW")
)

const (
	processTerminate               = 0x0001
	processVMRead                  = 0x0010
	processSetQuota                = 0x0100
	processQueryInformation        = 0x0400
	processSuspendResume           = 0x0800
	processQueryLimitedInformation = 0x1000

	createSuspended       = 0x00000004
	createNewProcessGroup = 0x00000200

	processBasicInformation       = 0
	processWow64Information       = 26
	processCommandLineInformation = 60
	statusInfoLengthMismatch      = 0xC0000004
	statusBufferOverflow          = 0x80000005
	statusBufferTooSmall          = 0xC0000023

	jobObjectBasicProcessIDList = 3
	ctrlBreakEvent              = 1
	wmClose                     = 0x0010

	errorInvalidParameter = syscall.Errno(87)
	errorMoreData         = syscall.Errno(234)

	ptrSize = int(unsafe.Sizeof(uintptr(0)))
)

// processMemoryCounters is PROCESS_MEMORY_COUNTERS.
type processMemoryCounters struct {
	cb                         uint32
	pageFaultCount             uint32
	peakWorkingSetSize         uintptr
	workingSetSize             uintptr
	quotaPeakPagedPoolUsage    uintptr
	quotaPagedPoolUsage        uintptr
	quotaPeakNonPagedPoolUsage uintptr
	quotaNonPagedPoolUsage     uintptr
	pagefileUsage              uintptr
	peakPagefileUsage          uintptr
}

// openProcess opens pid with the first access mask that works.
func openProcess(pid int, access ...uint32) (syscall.Handle, error) {
	var err error
	for _, a := range access {
		var h syscall.Handle
		h, err = syscall.OpenProcess(a, false, uint32(pid))
		if err == nil {
			return h, nil
		}
	}
	return 0, err
}

// snapshot returns the PID, parent and image name of every process.
func snapshot(ctx context.Context) ([]Process, error) {
	snap, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, fmt.Errorf("proc: list: %w", err)
	}
	defer syscall.CloseHandle(snap)
	var e syscall.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	var out []Process
	for err = syscall.Process32First(snap, &e); err == nil; err = syscall.Process32Next(snap, &e) {
		if ctx != nil {
			if err := ctx.Err(); err != nil {
				return nil, fmt.Errorf("proc: list: %w", err)
			}
		}
		out = append(out, Process{
			PID:  int(e.ProcessID),
			PPID: int(e.ParentProcessID),
			Name: syscall.UTF16ToString(e.ExeFile[:]),
			UID:  -1,
		})
	}
	return out, nil
}

// userNames caches SID to account name lookups for one listing.
type userNames map[string]string

func (u userNames) of(h syscall.Handle) string {
	var tok syscall.Token
	if syscall.OpenProcessToken(h, syscall.TOKEN_QUERY, &tok) != nil {
		return ""
	}
	defer tok.Close()
	tu, err := tok.GetTokenUser()
	if err != nil {
		return ""
	}
	sid, err := tu.User.Sid.String()
	if err != nil {
		return ""
	}
	if n, ok := u[sid]; ok {
		return n
	}
	n := sid
	if acc, dom, _, err := tu.User.Sid.LookupAccount(""); err == nil {
		n = acc
		if dom != "" {
			n = dom + `\` + acc
		}
	}
	u[sid] = n
	return n
}

// fill adds what an open handle tells about p. It returns false when p has
// ended: a snapshot can still hold a process for a moment after its end.
func fill(p *Process, users userNames) bool {
	if p.PID == 0 {
		return true // the System Idle Process cannot be opened
	}
	h, err := openProcess(p.PID,
		processQueryLimitedInformation|processVMRead|syscall.SYNCHRONIZE,
		processQueryLimitedInformation|syscall.SYNCHRONIZE,
		processQueryLimitedInformation)
	if err != nil {
		return !errors.Is(err, errorInvalidParameter) // that says there is none
	}
	defer syscall.CloseHandle(h)
	// Its exit code would come too early: a process has one while it is still
	// ending and has its files open.
	if r, err := syscall.WaitForSingleObject(h, 0); err == nil && r == syscall.WAIT_OBJECT_0 {
		return false
	}
	var creation, exit, kernel, user syscall.Filetime
	if syscall.GetProcessTimes(h, &creation, &exit, &kernel, &user) == nil {
		p.Start = time.Unix(0, creation.Nanoseconds())
		p.CPU = time.Duration(ftTicks(kernel)+ftTicks(user)) * 100
	}
	p.Exe = imagePath(h)
	var mc processMemoryCounters
	mc.cb = uint32(unsafe.Sizeof(mc))
	if r, _, _ := procK32GetProcessMemoryInfo.Call(uintptr(h), uintptr(unsafe.Pointer(&mc)), uintptr(mc.cb)); r != 0 {
		p.RSS = uint64(mc.workingSetSize)
	}
	p.User = users.of(h)
	if cl, ok := commandLine(h); ok {
		p.Args, p.ArgsTruncated = capArgs(splitCommandLine(cl), MaxArgBytes)
	}
	return true
}

// imagePath returns the path of the process's program, or "". Few need the
// 64 KiB that the longest path takes.
func imagePath(h syscall.Handle) string {
	for _, size := range [...]int{512, 32768} {
		buf := make([]uint16, size)
		n := uint32(size)
		r, _, err := procQueryFullProcessImageNameW.Call(uintptr(h), 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n)))
		if r != 0 {
			return syscall.UTF16ToString(buf[:n])
		}
		if err != syscall.ERROR_INSUFFICIENT_BUFFER {
			break
		}
	}
	return ""
}

func ftTicks(f syscall.Filetime) uint64 { return uint64(f.HighDateTime)<<32 | uint64(f.LowDateTime) }

// commandLine reads the process's command line with
// ProcessCommandLineInformation (Windows 8.1 and later).
func commandLine(h syscall.Handle) ([]rune, bool) {
	size := uint32(4096)
	for tries := 0; tries < 3; tries++ {
		buf := make([]uintptr, (int(size)+ptrSize-1)/ptrSize)
		var ret uint32
		st, _, _ := procNtQueryInformationProcess.Call(uintptr(h), processCommandLineInformation,
			uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)*ptrSize), uintptr(unsafe.Pointer(&ret)))
		switch uint32(st) {
		case 0:
			b := unsafe.Slice((*byte)(unsafe.Pointer(&buf[0])), len(buf)*ptrSize)
			// UNICODE_STRING: Length, MaximumLength, (padding), Buffer.
			length := int(binary.LittleEndian.Uint16(b))
			ptr := buf[1]
			base := uintptr(unsafe.Pointer(&buf[0]))
			if ptr < base || ptr-base+uintptr(length) > uintptr(len(b)) {
				return nil, false
			}
			off := int(ptr - base)
			return utf16Runes(b[off : off+length]), true
		case statusInfoLengthMismatch, statusBufferOverflow, statusBufferTooSmall:
			if ret <= size || ret > 1<<20 {
				return nil, false
			}
			size = ret
		default:
			return nil, false
		}
	}
	return nil, false
}

func utf16Runes(b []byte) []rune {
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	return utf16.Decode(u)
}

func list(ctx context.Context) ([]Process, error) {
	all, err := snapshot(ctx)
	if err != nil {
		return nil, err
	}
	users := userNames{}
	out := all[:0]
	for _, p := range all {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("proc: list: %w", err)
		}
		if fill(&p, users) {
			out = append(out, p)
		}
	}
	return out, nil
}

func find(pid int) (Process, error) {
	all, err := snapshot(nil)
	if err != nil {
		return Process{}, err
	}
	for _, p := range all {
		if p.PID == pid && fill(&p, userNames{}) {
			return p, nil
		}
	}
	return Process{}, fmt.Errorf("proc: %d: %w", pid, ErrNotFound)
}

func openErr(op string, pid int, err error) error {
	if errors.Is(err, errorInvalidParameter) {
		return fmt.Errorf("proc: %s %d: %w", op, pid, ErrNotFound)
	}
	return fmt.Errorf("proc: %s %d: %w", op, pid, err)
}

// cwd reads RTL_USER_PROCESS_PARAMETERS.CurrentDirectory.DosPath from
// the process environment block. A 64-bit program reads both 64-bit and
// 32-bit (WOW64) processes; a 32-bit program only 32-bit ones.
func cwd(pid int) (string, error) {
	h, err := openProcess(pid, processQueryInformation|processVMRead, processQueryLimitedInformation|processVMRead)
	if err != nil {
		return "", openErr("cwd", pid, err)
	}
	defer syscall.CloseHandle(h)
	var peb uint64
	wide := ptrSize == 8
	if wide {
		var peb32 uintptr
		st, _, _ := procNtQueryInformationProcess.Call(uintptr(h), processWow64Information,
			uintptr(unsafe.Pointer(&peb32)), unsafe.Sizeof(peb32), 0)
		if st == 0 && peb32 != 0 {
			wide = false
			peb = uint64(peb32)
		}
	} else if isWow64(syscall.Handle(^uintptr(0))) && !isWow64(h) {
		return "", fmt.Errorf("proc: cwd %d: 64-bit process from a 32-bit program: %w", pid, ErrUnsupported)
	}
	if peb == 0 {
		// PROCESS_BASIC_INFORMATION: ExitStatus, PebBaseAddress, ...
		var pbi [6]uintptr
		st, _, _ := procNtQueryInformationProcess.Call(uintptr(h), processBasicInformation,
			uintptr(unsafe.Pointer(&pbi[0])), unsafe.Sizeof(pbi), 0)
		if st != 0 || pbi[1] == 0 {
			return "", fmt.Errorf("proc: cwd %d: NtQueryInformationProcess status %#x", pid, st)
		}
		peb = uint64(pbi[1])
	}
	var paramsOff, dirOff, bufOff, word uint64 = 0x10, 0x24, 4, 4
	if wide {
		paramsOff, dirOff, bufOff, word = 0x20, 0x38, 8, 8
	}
	params, err := readWord(h, peb+paramsOff, word)
	if err != nil {
		return "", fmt.Errorf("proc: cwd %d: %w", pid, err)
	}
	var us [16]byte
	if err := readMem(h, params+dirOff, us[:bufOff+word]); err != nil {
		return "", fmt.Errorf("proc: cwd %d: %w", pid, err)
	}
	length := int(binary.LittleEndian.Uint16(us[:]))
	var pb [8]byte
	copy(pb[:], us[bufOff:bufOff+word])
	ptr := binary.LittleEndian.Uint64(pb[:])
	if length == 0 || length%2 != 0 || ptr == 0 {
		return "", fmt.Errorf("proc: cwd %d: no current directory", pid)
	}
	b := make([]byte, length)
	if err := readMem(h, ptr, b); err != nil {
		return "", fmt.Errorf("proc: cwd %d: %w", pid, err)
	}
	s := string(utf16Runes(b))
	if len(s) > 3 {
		s = strings.TrimSuffix(s, `\`)
	}
	return s, nil
}

func isWow64(h syscall.Handle) bool {
	var b int32
	r, _, _ := procIsWow64Process.Call(uintptr(h), uintptr(unsafe.Pointer(&b)))
	return r != 0 && b != 0
}

func readMem(h syscall.Handle, addr uint64, b []byte) error {
	if uint64(uintptr(addr)) != addr {
		return ErrUnsupported
	}
	var n uintptr
	r, _, err := procReadProcessMemory.Call(uintptr(h), uintptr(addr), uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)), uintptr(unsafe.Pointer(&n)))
	if r == 0 {
		return err
	}
	if int(n) != len(b) {
		return errors.New("short read")
	}
	return nil
}

func readWord(h syscall.Handle, addr, size uint64) (uint64, error) {
	var b [8]byte
	if err := readMem(h, addr, b[:size]); err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint64(b[:]), nil
}

// windows enumerates visible top-level windows. EnumWindows needs a
// callback, and syscall.NewCallback slots are never freed, so one
// callback serves every call, under a lock.
var windows struct {
	sync.Mutex
	pid   uint32
	found []uintptr
}

var enumCallback = sync.OnceValue(func() uintptr {
	return syscall.NewCallback(func(hwnd, _ uintptr) uintptr {
		var pid uint32
		procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
		if pid == windows.pid {
			if r, _, _ := procIsWindowVisible.Call(hwnd); r != 0 {
				windows.found = append(windows.found, hwnd)
			}
		}
		return 1
	})
})

// closeWindows posts WM_CLOSE to pid's visible top-level windows, to that
// of a console only if consoles is set.
func closeWindows(pid int, consoles bool) {
	cb := enumCallback()
	windows.Lock()
	windows.pid, windows.found = uint32(pid), nil
	procEnumWindows.Call(cb, 0)
	found := windows.found
	windows.found = nil
	windows.Unlock()
	for _, w := range found {
		if !consoles && winshell.IsConsole(win32.HWND(w)) {
			continue
		}
		procPostMessageW.Call(w, wmClose, 0, 0)
	}
}

// sendSignal is endSignal for EndTree and Group, which look at what is
// left afterwards: a process that is exiting answers "access is denied".
// They end what a console program started too, so they close its console.
func sendSignal(p Process, force bool) error {
	err := signalOne(p, force, true)
	if errors.Is(err, syscall.ERROR_ACCESS_DENIED) && force {
		var opening *openError
		if !errors.As(err, &opening) {
			return nil
		}
	}
	return err
}

// openError is a failure to open a process, before anything was done to it.
type openError struct{ err error }

func (e *openError) Error() string { return e.err.Error() }
func (e *openError) Unwrap() error { return e.err }

// endSignal is what End signals with. It leaves a console's window alone:
// closing it would end everything in the console, not only p.
func endSignal(p Process, force bool) error { return signalOne(p, force, false) }

// signalOne closes p's windows (see closeWindows), or terminates it, if it
// is still the process that started at p.Start. The open handle keeps the
// PID from being reused between the check and the action.
func signalOne(p Process, force, consoles bool) error {
	if p.PID <= 0 { // the System Idle Process, or no process
		return nil
	}
	h, err := openProcess(p.PID, processTerminate|processQueryLimitedInformation)
	if err != nil {
		if errors.Is(err, errorInvalidParameter) {
			return nil
		}
		return &openError{fmt.Errorf("proc: signal %d: %w", p.PID, err)}
	}
	defer syscall.CloseHandle(h)
	if !p.Start.IsZero() {
		var creation, exit, kernel, user syscall.Filetime
		if syscall.GetProcessTimes(h, &creation, &exit, &kernel, &user) == nil &&
			!time.Unix(0, creation.Nanoseconds()).Equal(p.Start) {
			return nil
		}
	}
	if !force {
		closeWindows(p.PID, consoles)
		return nil
	}
	if err := syscall.TerminateProcess(h, 1); err != nil {
		return fmt.Errorf("proc: terminate %d: %w", p.PID, err)
	}
	return nil
}

func signalCheck(p Process) error {
	if p.PID <= 0 {
		return fmt.Errorf("proc: signal %d: %w", p.PID, ErrNotFound)
	}
	h, err := openProcess(p.PID, processTerminate)
	if err != nil {
		if errors.Is(err, errorInvalidParameter) {
			return nil
		}
		return fmt.Errorf("proc: signal %d: %w", p.PID, err)
	}
	syscall.CloseHandle(h)
	return nil
}

// groupSys holds the job and a handle to the head. Windows gives a
// process's ID to no other process while a handle to it is open, and
// cmd.Wait closes its own as soon as the head ends, so this one keeps
// signalGroup's CTRL_BREAK from reaching a stranger.
type groupSys struct{ job, head syscall.Handle }

func (s *groupSys) close() error {
	if s.head != 0 {
		syscall.CloseHandle(s.head)
		s.head = 0
	}
	if s.job == 0 {
		return nil
	}
	err := syscall.CloseHandle(s.job)
	s.job = 0
	return err
}

func (g *Group) start() error {
	a := g.cmd.SysProcAttr
	if a == nil {
		a = &syscall.SysProcAttr{}
		g.cmd.SysProcAttr = a
	}
	a.CreationFlags |= createSuspended | createNewProcessGroup
	job, _, err := procCreateJobObjectW.Call(0, 0)
	if job == 0 {
		return fmt.Errorf("proc: start: CreateJobObject: %w", err)
	}
	g.sys.job = syscall.Handle(job)
	if err := g.cmd.Start(); err != nil {
		g.sys.close()
		return fmt.Errorf("proc: start: %w", err)
	}
	fail := func(err error) error {
		g.cmd.Process.Kill()
		g.cmd.Wait()
		g.sys.close()
		return fmt.Errorf("proc: start: %w", err)
	}
	h, err := syscall.OpenProcess(processSetQuota|processTerminate|processSuspendResume, false, uint32(g.cmd.Process.Pid))
	if err != nil {
		return fail(err)
	}
	g.sys.head = h // closed by g.sys.close
	if r, _, err := procAssignProcessToJobObject.Call(job, uintptr(h)); r == 0 {
		return fail(fmt.Errorf("AssignProcessToJobObject: %w", err))
	}
	if st, _, _ := procNtResumeProcess.Call(uintptr(h)); st != 0 {
		return fail(fmt.Errorf("NtResumeProcess status %#x", st))
	}
	return nil
}

// jobPIDs returns the PIDs in the job.
func (g *Group) jobPIDs() map[int]bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.sys.job == 0 {
		return nil
	}
	for n := 1024; n <= 1<<20; n *= 4 {
		// JOBOBJECT_BASIC_PROCESS_ID_LIST: two DWORDs, then ULONG_PTRs.
		buf := make([]uintptr, 8/ptrSize+n)
		r, _, err := procQueryInformationJobObject.Call(uintptr(g.sys.job), jobObjectBasicProcessIDList,
			uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)*ptrSize), 0)
		if r == 0 {
			if errors.Is(err, errorMoreData) {
				continue
			}
			return nil
		}
		hdr := unsafe.Slice((*uint32)(unsafe.Pointer(&buf[0])), 2)
		count := int(hdr[1])
		if count > n {
			count = n
		}
		out := make(map[int]bool, count)
		for _, pid := range buf[8/ptrSize : 8/ptrSize+count] {
			out[int(pid)] = true
		}
		return out
	}
	return nil
}

// headExited only marks the head ended on Windows: members come from the
// job object, not from an ID that can be reused.
func (g *Group) headExited() {
	g.mu.Lock()
	g.exited = true
	g.mu.Unlock()
}

// waitHead returns false: Windows needs no snapshot before cmd.Wait.
func waitHead(int) bool { return false }

func (g *Group) members(list []Process) []Process {
	in := g.jobPIDs()
	var out []Process
	for _, p := range list {
		if in[p.PID] {
			out = append(out, p)
		}
	}
	return out
}

// signalGroup terminates the job, or sends CTRL_BREAK_EVENT to the
// head's console process group while the head runs (it only arrives if
// the head shares the caller's console).
func (g *Group) signalGroup(force bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.sys.job == 0 {
		return
	}
	if force {
		procTerminateJobObject.Call(uintptr(g.sys.job), 1)
		return
	}
	select {
	case <-g.done:
	default:
		procGenerateConsoleCtrlEvent.Call(ctrlBreakEvent, uintptr(g.head.PID))
	}
}
