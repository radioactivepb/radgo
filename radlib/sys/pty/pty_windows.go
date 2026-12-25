//go:build windows && go1.25

// The Windows backend needs Go 1.25, whose os.NewFile puts a handle
// opened for overlapped I/O on the runtime's poller: the controller is
// one *os.File that is read and written at the same time, which a
// handle opened for synchronous I/O serialises (a pending ReadFile
// would hold every WriteFile back). Built with Go 1.24, Windows uses
// pty_other.go.

package pty

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/internal/errs"
	"git.radon.win/radon/radgo/radlib/sys/win32"
)

var (
	kernel32                              = win32.NewDLL("kernel32.dll")
	procCreatePseudoConsole               = kernel32.Proc("CreatePseudoConsole")
	procResizePseudoConsole               = kernel32.Proc("ResizePseudoConsole")
	procClosePseudoConsole                = kernel32.Proc("ClosePseudoConsole")
	procCreateNamedPipeW                  = kernel32.Proc("CreateNamedPipeW")
	procInitializeProcThreadAttributeList = kernel32.Proc("InitializeProcThreadAttributeList")
	procUpdateProcThreadAttribute         = kernel32.Proc("UpdateProcThreadAttribute")
	procDeleteProcThreadAttributeList     = kernel32.Proc("DeleteProcThreadAttributeList")
	procCreateProcessW                    = kernel32.Proc("CreateProcessW")
	procLocalAlloc                        = kernel32.Proc("LocalAlloc")
	procLocalFree                         = kernel32.Proc("LocalFree")

	advapi32                                                 = win32.NewDLL("advapi32.dll")
	procConvertStringSecurityDescriptorToSecurityDescriptorW = advapi32.Proc("ConvertStringSecurityDescriptorToSecurityDescriptorW")
)

const (
	procThreadAttributePseudoconsole = 0x00020016
	extendedStartupinfoPresent       = 0x00080000
	createUnicodeEnvironment         = 0x00000400
	startfUseStdHandles              = 0x00000100

	pipeAccessDuplex           = 0x00000003
	fileFlagOverlapped         = 0x40000000
	fileFlagFirstPipeInstance  = 0x00080000
	pipeRejectRemoteClients    = 0x00000008
	pipeBufferSize             = 64 << 10
	maxCoord                   = 0x7fff // COORD fields are SHORT
	defaultCols, defaultRows   = 80, 24
	errorInsufficientBuffer    = syscall.Errno(122)
	invalidHandle              = ^uintptr(0)
	sOK                        = 0
	hresultFacilityWin32Prefix = 0x80070000
	lmemFixed                  = 0x0000
	sddlRevision1              = 1

	// Creation flags that would give the program a console of its own
	// (or none) in place of the pseudo console.
	detachedProcess  = 0x00000008
	createNewConsole = 0x00000010
	createNoWindow   = 0x08000000
	consoleFlags     = detachedProcess | createNewConsole | createNoWindow
)

// unsupported returns an error with text that matches ErrUnsupported
// (and so errors.ErrUnsupported).
func unsupported(text string) error { return errs.Kind(text, ErrUnsupported) }

// errEnded is returned by SetSize and Size once the pseudo console has
// ended, and for a Pty that Start did not make.
var errEnded = errs.Kind("pty: the pseudo console has ended", os.ErrInvalid)

// startupInfoEx is STARTUPINFOEXW.
type startupInfoEx struct {
	syscall.StartupInfo
	attrList uintptr
}

// conpty is the state behind one controller: the pseudo console and
// the size it was last given (ConPTY cannot be asked for its size).
type conpty struct {
	mu     sync.Mutex
	hpc    uintptr // 0 once closed
	size   Winsize
	closed bool // the Pty was closed
}

// close closes the pseudo console once. ClosePseudoConsole can block
// until conhost has written its last output, so it is only called on
// the relay goroutines, which keep draining that output.
func (p *conpty) close() {
	p.mu.Lock()
	h := p.hpc
	p.hpc = 0
	p.mu.Unlock()
	if h != 0 {
		procClosePseudoConsole.Call(h)
	}
}

// sysPty is what a Pty holds beside its file, which is only the caller's
// end of a pipe: the pseudo console.
type sysPty struct{ con *conpty }

// file is nil: the pipe would take none of the calls File is for.
func (p *Pty) file() *os.File { return nil }

// release is Close's last step. A pseudo console has no terminal side
// for Start to keep; it notes the Close, so that SetSize and Size answer
// as they do on the other systems.
func (p *Pty) release() {
	if p.con != nil {
		p.con.mu.Lock()
		p.con.closed = true
		p.con.mu.Unlock()
	}
}

func (p *Pty) readKept([]byte) (int, bool, error) { return 0, false, nil }

// isEnd: package os makes io.EOF of a pipe whose other end has closed.
func isEnd(error) bool { return false }

func open() (ptm, tty *os.File, err error) {
	return nil, nil, unsupported("pty: Open is not supported on Windows: a pseudo console has no terminal side; use Start")
}

func (p *Pty) canonical() (bool, error) { return false, ErrUnsupported }

func (p *Pty) foregroundPgrp() (int, error) {
	return 0, unsupported("pty: ForegroundPgrp is not supported on Windows")
}

func (p *Pty) setSize(ws Winsize) error {
	if p.con == nil {
		return errEnded
	}
	return p.con.setSize(ws)
}

func (p *conpty) setSize(ws Winsize) error {
	ws = fillSize(ws)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return os.ErrClosed
	}
	if p.hpc == 0 {
		return errEnded
	}
	r, _, err := procResizePseudoConsole.Call(p.hpc, coord(ws))
	if err := hresult("ResizePseudoConsole", r, err); err != nil {
		return err
	}
	p.size = ws
	return nil
}

func (p *Pty) size() (Winsize, error) {
	if p.con == nil {
		return Winsize{}, errEnded
	}
	p.con.mu.Lock()
	defer p.con.mu.Unlock()
	if p.con.closed {
		return Winsize{}, os.ErrClosed
	}
	if p.con.hpc == 0 {
		return Winsize{}, errEnded
	}
	return p.con.size, nil
}

// fillSize gives zero fields the 80 by 24 default (a pseudo console
// cannot be 0 by 0) and clamps the rest to what a COORD holds.
func fillSize(ws Winsize) Winsize {
	if ws.Col == 0 {
		ws.Col = defaultCols
	}
	if ws.Row == 0 {
		ws.Row = defaultRows
	}
	ws.Col = min(ws.Col, maxCoord)
	ws.Row = min(ws.Row, maxCoord)
	return ws
}

// coord packs a size into a COORD passed by value: X (columns) in the
// low 16 bits, Y (rows) in the high 16 bits.
func coord(ws Winsize) uintptr { return uintptr(uint32(ws.Col) | uint32(ws.Row)<<16) }

// hresult turns a failed HRESULT into an error. A missing function (no
// ConPTY before Windows 10 1809) comes back as ErrUnsupported.
func hresult(op string, r uintptr, callErr error) error {
	if _, ok := callErr.(syscall.Errno); !ok && callErr != nil {
		return findErr(op, callErr)
	}
	if int32(r) >= sOK {
		return nil
	}
	// An HRESULT is 32 bits; on 64-bit Windows the rest of r is not
	// part of it.
	hr := uint32(r)
	if hr&0xffff0000 == hresultFacilityWin32Prefix {
		return os.NewSyscallError(op, syscall.Errno(hr&0xffff))
	}
	return os.NewSyscallError(op, fmt.Errorf("HRESULT 0x%08X", hr))
}

// findErr reports a function that could not be found or loaded; a
// missing one means a Windows older than 10 1809.
func findErr(op string, err error) error {
	if errors.Is(err, win32.ErrProcNotFound) {
		return unsupported("pty: " + op + " is missing: pseudo consoles need Windows 10 1809 or later")
	}
	return err
}

// checkCmd rejects what Start cannot do on Windows: os/exec has no way
// to attach a pseudo console, so Start creates the process itself and
// supports only the parts of exec.Cmd it can honour.
func checkCmd(c *exec.Cmd) error {
	switch {
	case c.Err != nil:
		return c.Err
	case c.Process != nil:
		return errors.New("exec: already started")
	case c.Path == "":
		return errors.New("exec: no command")
	case c.Stdin != nil || c.Stdout != nil || c.Stderr != nil:
		return unsupported("pty: on Windows, c.Stdin, c.Stdout and c.Stderr must be nil: the program's standard streams are the pseudo console")
	case len(c.ExtraFiles) > 0:
		return unsupported("pty: c.ExtraFiles is not supported on Windows")
	case c.Cancel != nil:
		return unsupported("pty: exec.CommandContext and c.Cancel are not supported on Windows; kill c.Process instead")
	}
	if a := c.SysProcAttr; a != nil {
		if a.Token != 0 || a.ParentProcess != 0 || len(a.AdditionalInheritedHandles) > 0 {
			return unsupported("pty: SysProcAttr.Token, ParentProcess and AdditionalInheritedHandles are not supported on Windows")
		}
		if a.CreationFlags&consoleFlags != 0 {
			return unsupported("pty: SysProcAttr.CreationFlags CREATE_NEW_CONSOLE, DETACHED_PROCESS and CREATE_NO_WINDOW are not supported on Windows: the program's console is the pseudo console")
		}
	}
	return nil
}

func start(c *exec.Cmd, o Options) (ptm *Pty, err error) {
	if err := checkCmd(c); err != nil {
		return nil, err
	}
	for _, p := range []*win32.Proc{procCreatePseudoConsole, procResizePseudoConsole, procClosePseudoConsole} {
		if err := p.Find(); err != nil {
			return nil, findErr(p.Name, err)
		}
	}
	argv0, cmdLine, env, dir, err := processArgs(c)
	if err != nil {
		return nil, err
	}
	ws := fillSize(o.Size)

	// Registered first so that it runs last on failure: the pipes are
	// closed by then, so conhost cannot block writing output nobody
	// reads, and ClosePseudoConsole returns.
	var p *conpty
	defer func() {
		if err != nil && p != nil {
			p.close()
		}
	}()

	// The pseudo console reads its input from inR and writes its output
	// to outW; these must be synchronous handles.
	var inR, inW, outR, outW syscall.Handle
	if err := syscall.CreatePipe(&inR, &inW, nil, 0); err != nil {
		return nil, os.NewSyscallError("CreatePipe", err)
	}
	defer closeIfSet(&inR)
	defer closeIfSet(&inW)
	if err := syscall.CreatePipe(&outR, &outW, nil, 0); err != nil {
		return nil, os.NewSyscallError("CreatePipe", err)
	}
	defer closeIfSet(&outR)
	defer closeIfSet(&outW)

	var hpc uintptr
	r, _, callErr := procCreatePseudoConsole.Call(coord(ws), uintptr(inR), uintptr(outW), 0, uintptr(unsafe.Pointer(&hpc)))
	if err := hresult("CreatePseudoConsole", r, callErr); err != nil {
		return nil, err
	}
	p = &conpty{hpc: hpc, size: ws}

	srvH, cliH, name, err := pipePair()
	if err != nil {
		return nil, err
	}
	srv := os.NewFile(uintptr(srvH), name)
	cli := os.NewFile(uintptr(cliH), name)
	defer func() {
		if err != nil {
			srv.Close()
			cli.Close()
		}
	}()

	pi, err := createProcess(argv0, cmdLine, env, dir, c.SysProcAttr, hpc)
	if err != nil {
		return nil, err
	}
	syscall.CloseHandle(pi.Thread)
	// Our handle keeps the process id from being reused, so FindProcess
	// opens this process and no other.
	proc, err := os.FindProcess(int(pi.ProcessId))
	if err != nil {
		syscall.TerminateProcess(pi.Process, 1)
		syscall.CloseHandle(pi.Process)
		return nil, err
	}
	c.Process = proc

	// conhost holds its own copies of inR and outW; ours must be closed
	// so that outR ends when conhost does.
	closeIfSet(&inR)
	closeIfSet(&outW)
	in := os.NewFile(uintptr(inW), "conpty-input")
	out := os.NewFile(uintptr(outR), "conpty-output")
	inW, outR = 0, 0

	relay(srv, in, out, p, pi.Process)
	return &Pty{f: cli, sysPty: sysPty{con: p}}, nil
}

// closeGrace is how long the started program has, after its controller
// is closed, to end by itself before it is terminated.
var closeGrace = 5 * time.Second

// child is the started process's handle, kept open until it has exited
// so that the input relay can still terminate it.
type child struct {
	mu     sync.Mutex
	h      syscall.Handle // 0 once closed
	exited chan struct{}
}

// terminate ends the process unless it has already exited.
func (c *child) terminate() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.h != 0 {
		syscall.TerminateProcess(c.h, 1)
	}
}

// relay starts the goroutines that join the caller's controller to the
// pseudo console:
//
//   - input: what the caller writes to cli arrives on srv and is copied
//     to the console's input. It ends when the caller closes cli (or srv
//     is closed), and then closes the pseudo console, which sends the
//     programs attached to it CTRL_CLOSE_EVENT. A started program that
//     has not exited closeGrace later is terminated (exit code 1), so
//     that closing the controller always ends it, as a hangup does on
//     Unix (lead's ruling on radgo #56: cmd.exe /k ignores the close).
//   - output: the console's output is copied to srv, for the caller to
//     read from cli. It ends when conhost exits and then closes srv, so
//     the caller reads what is left and then io.EOF. If the caller has
//     gone it keeps draining, so conhost can always exit.
//   - wait: when the started program exits, the pseudo console is
//     closed, since conhost would otherwise keep it open and reads
//     would never end.
func relay(srv, in, out *os.File, p *conpty, proc syscall.Handle) {
	ch := &child{h: proc, exited: make(chan struct{})}
	go func() {
		io.Copy(in, srv)
		in.Close()
		// Armed before ClosePseudoConsole, which can block until
		// conhost ends.
		kill := time.AfterFunc(closeGrace, ch.terminate)
		p.close()
		<-ch.exited
		kill.Stop()
	}()
	go func() {
		if _, err := io.Copy(srv, out); err != nil {
			io.Copy(io.Discard, out)
		}
		out.Close()
		srv.Close()
	}()
	go func() {
		syscall.WaitForSingleObject(proc, syscall.INFINITE)
		ch.mu.Lock()
		syscall.CloseHandle(proc)
		ch.h = 0
		ch.mu.Unlock()
		close(ch.exited)
		p.close()
	}()
}

// pipePair creates a duplex named pipe opened for overlapped I/O at
// both ends: srv for the relay, cli for the caller. Only one instance
// may exist and it refuses remote clients, so if another process
// connects first, our CreateFile fails (ERROR_PIPE_BUSY) instead of a
// stranger joining the conversation.
func pipePair() (srv, cli syscall.Handle, name string, err error) {
	var rnd [16]byte
	rand.Read(rnd[:])
	name = `\\.\pipe\radlib-pty-` + hex.EncodeToString(rnd[:])
	n16, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return 0, 0, "", err
	}
	sa, freeSA, err := ownerOnly()
	if err != nil {
		return 0, 0, "", err
	}
	h, _, e := procCreateNamedPipeW.Call(uintptr(unsafe.Pointer(n16)),
		pipeAccessDuplex|fileFlagOverlapped|fileFlagFirstPipeInstance,
		pipeRejectRemoteClients, // byte stream, byte reads, blocking
		1, pipeBufferSize, pipeBufferSize, 0, uintptr(unsafe.Pointer(sa)))
	freeSA()
	if h == invalidHandle || h == 0 {
		return 0, 0, "", os.NewSyscallError("CreateNamedPipe", lastErr(e))
	}
	srv = syscall.Handle(h)
	cli, err = syscall.CreateFile(n16, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil,
		syscall.OPEN_EXISTING, fileFlagOverlapped, 0)
	if err != nil {
		syscall.CloseHandle(srv)
		return 0, 0, "", &os.PathError{Op: "open", Path: name, Err: err}
	}
	// The client has connected, so the server end needs no
	// ConnectNamedPipe: it would only report ERROR_PIPE_CONNECTED.
	return srv, cli, name, nil
}

// ownerOnly returns security attributes whose DACL lets only the
// current user and SYSTEM open the object, in place of the default
// DACL (which can grant others access, such as Everyone read on a named
// pipe). free releases the security descriptor; call it once the
// object has been created.
func ownerOnly() (sa *syscall.SecurityAttributes, free func(), err error) {
	tok, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		return nil, nil, os.NewSyscallError("OpenProcessToken", err)
	}
	defer tok.Close()
	u, err := tok.GetTokenUser()
	if err != nil {
		return nil, nil, os.NewSyscallError("GetTokenInformation", err)
	}
	sid, err := u.User.Sid.String()
	if err != nil {
		return nil, nil, os.NewSyscallError("ConvertSidToStringSid", err)
	}
	// Protected DACL: generic all for the user and for SYSTEM, nothing
	// inherited, no one else.
	sddl, err := syscall.UTF16PtrFromString("D:P(A;;GA;;;" + sid + ")(A;;GA;;;SY)")
	if err != nil {
		return nil, nil, err
	}
	var sd uintptr
	if r, _, e := procConvertStringSecurityDescriptorToSecurityDescriptorW.Call(
		uintptr(unsafe.Pointer(sddl)), sddlRevision1, uintptr(unsafe.Pointer(&sd)), 0); r == 0 {
		return nil, nil, os.NewSyscallError("ConvertStringSecurityDescriptorToSecurityDescriptor", lastErr(e))
	}
	sa = &syscall.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(*sa))
	return sa, func() { procLocalFree.Call(sd) }, nil
}

// processArgs works out CreateProcess's arguments from c as os/exec
// does: the program path (relative to c.Dir), the quoted command line
// (or SysProcAttr.CmdLine), and the environment block.
func processArgs(c *exec.Cmd) (argv0, cmdLine *uint16, env []uint16, dir *uint16, err error) {
	path := c.Path
	if c.Dir != "" && !filepath.IsAbs(path) && filepath.VolumeName(path) == "" {
		path = filepath.Join(c.Dir, path)
	}
	if argv0, err = syscall.UTF16PtrFromString(path); err != nil {
		return
	}
	line := ""
	if c.SysProcAttr != nil && c.SysProcAttr.CmdLine != "" {
		line = c.SysProcAttr.CmdLine
	} else {
		args := c.Args
		if len(args) == 0 {
			args = []string{c.Path}
		}
		q := make([]string, len(args))
		for i, a := range args {
			q[i] = syscall.EscapeArg(a)
		}
		line = strings.Join(q, " ")
	}
	if cmdLine, err = syscall.UTF16PtrFromString(line); err != nil {
		return
	}
	if env, err = envBlock(c.Environ()); err != nil {
		return
	}
	if c.Dir != "" {
		if dir, err = syscall.UTF16PtrFromString(c.Dir); err != nil {
			return
		}
	}
	return
}

// envBlock builds a Unicode environment block: NUL-terminated
// "key=value" strings sorted by key without regard to case, then a
// final NUL.
func envBlock(env []string) ([]uint16, error) {
	env = slices.Clone(env)
	slices.SortStableFunc(env, func(a, b string) int {
		ka, _, _ := strings.Cut(a, "=")
		kb, _, _ := strings.Cut(b, "=")
		return strings.Compare(strings.ToUpper(ka), strings.ToUpper(kb))
	})
	var b []uint16
	for _, kv := range env {
		if strings.IndexByte(kv, 0) >= 0 {
			return nil, syscall.EINVAL
		}
		b = append(b, utf16.Encode([]rune(kv))...)
		b = append(b, 0)
	}
	if len(b) == 0 {
		b = append(b, 0)
	}
	return append(b, 0), nil
}

// createProcess starts the program attached to the pseudo console hpc.
func createProcess(argv0, cmdLine *uint16, env []uint16, dir *uint16, a *syscall.SysProcAttr, hpc uintptr) (*syscall.ProcessInformation, error) {
	var size uintptr
	procInitializeProcThreadAttributeList.Call(0, 1, 0, uintptr(unsafe.Pointer(&size)))
	if size == 0 {
		return nil, os.NewSyscallError("InitializeProcThreadAttributeList", errorInsufficientBuffer)
	}
	// The list lives in LocalAlloc memory, not a Go slice: its address
	// is held as a uintptr across several calls (and inside si), and a
	// Go allocation that does not escape can sit on the goroutine
	// stack, which moves when it grows, leaving lp stale. LocalAlloc
	// memory never moves, and LMEM_FIXED is suitably aligned.
	lp, _, e := procLocalAlloc.Call(lmemFixed, size)
	if lp == 0 {
		return nil, os.NewSyscallError("LocalAlloc", lastErr(e))
	}
	defer procLocalFree.Call(lp)
	if r, _, e := procInitializeProcThreadAttributeList.Call(lp, 1, 0, uintptr(unsafe.Pointer(&size))); r == 0 {
		return nil, os.NewSyscallError("InitializeProcThreadAttributeList", lastErr(e))
	}
	defer procDeleteProcThreadAttributeList.Call(lp)
	// The attribute's value is the HPCON itself, not a pointer to it.
	if r, _, e := procUpdateProcThreadAttribute.Call(lp, 0, procThreadAttributePseudoconsole,
		hpc, unsafe.Sizeof(hpc), 0, 0); r == 0 {
		return nil, os.NewSyscallError("UpdateProcThreadAttribute", lastErr(e))
	}

	var si startupInfoEx
	si.Cb = uint32(unsafe.Sizeof(si))
	// Invalid standard handles make the program use the pseudo console
	// for all three; with none given it could instead inherit this
	// process's standard handles when they are redirected.
	si.Flags = startfUseStdHandles
	si.StdInput = syscall.InvalidHandle
	si.StdOutput = syscall.InvalidHandle
	si.StdErr = syscall.InvalidHandle
	si.attrList = lp

	flags := uint32(extendedStartupinfoPresent | createUnicodeEnvironment)
	var pa, ta *syscall.SecurityAttributes
	if a != nil {
		flags |= a.CreationFlags
		pa, ta = a.ProcessAttributes, a.ThreadAttributes
		if a.HideWindow {
			si.Flags |= syscall.STARTF_USESHOWWINDOW
			si.ShowWindow = syscall.SW_HIDE
		}
	}
	pi := new(syscall.ProcessInformation)
	r, _, e := procCreateProcessW.Call(
		uintptr(unsafe.Pointer(argv0)),
		uintptr(unsafe.Pointer(cmdLine)),
		uintptr(unsafe.Pointer(pa)),
		uintptr(unsafe.Pointer(ta)),
		0, // inherit no handles
		uintptr(flags),
		uintptr(unsafe.Pointer(&env[0])),
		uintptr(unsafe.Pointer(dir)),
		uintptr(unsafe.Pointer(&si)),
		uintptr(unsafe.Pointer(pi)),
	)
	if r == 0 {
		return nil, os.NewSyscallError("CreateProcess", lastErr(e))
	}
	return pi, nil
}

func closeIfSet(h *syscall.Handle) {
	if *h != 0 {
		syscall.CloseHandle(*h)
		*h = 0
	}
}

// lastErr turns the error a failed call left into a non-nil error.
func lastErr(err error) error {
	if e, ok := err.(syscall.Errno); ok && e == 0 {
		return syscall.EINVAL
	}
	return err
}
