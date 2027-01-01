//go:build windows && go1.25

package elevate

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"runtime"
	"strings"
	"syscall"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/privilege"
	"git.radon.win/radon/radgo/radlib/sys/win32"
)

const (
	waitObject0 = 0 // WAIT_OBJECT_0
	stillActive = 259
)

// start runs the helper through UAC (design section 3, Windows channel
// detail, with SR0 B1, I2 and I3):
//  1. open the program and every folder above it, sharing read only, and
//     keep the handles until hello, so nothing on the path can be
//     replaced or renamed between the check and the start;
//  2. run the B1 rule on those handles;
//  3. create a private pipe with a random name, owned by this user, and
//     start waiting for its one client;
//  4. ShellExecuteEx "runas" with the checked path, never a class or an
//     association, on a COM thread;
//  5. check the started process's image is that path, its pid is the
//     pipe's client, and the hello frame's pid is that pid too.
func start(ctx context.Context, o *Options) (*Helper, error) {
	path := o.Path
	if path == "" {
		exe, err := os.Executable()
		if err != nil {
			return nil, err
		}
		path = exe
	}
	if err := visiblePath(path); err != nil {
		return nil, err
	}
	held, err := holdPath(path)
	if err != nil {
		return nil, err
	}
	heldOwned := true
	defer func() {
		if heldOwned {
			held.close()
		}
	}()
	if err := startHooks.check(held, path); err != nil {
		return nil, err
	}
	// Run the canonical final path (SR0 I2), not the caller's spelling.
	if fp, err := held.finalPath(path); err == nil {
		path = strings.TrimPrefix(fp, `\\?\`)
	}

	name, err := newPipeName()
	if err != nil {
		return nil, err
	}
	// Two one-way pipes, so no file is read and written at once (Go's
	// Windows file offset bookkeeping is not safe for that).
	pipes, err := listenPipes(name)
	if err != nil {
		return nil, err
	}
	pipesOwned := true
	defer func() {
		if pipesOwned {
			pipes.close()
		}
	}()

	if err := ctx.Err(); err != nil {
		return nil, err // no prompt for a request already given up
	}
	params := helperParams(channelArg(name, pipes.owner), o.Args)
	res := startHooks.runas(path, params, o.Window)
	var sr runasResult
	select {
	case sr = <-res:
	case <-ctx.Done():
		// The prompt cannot be taken down. Until it ends, the path stays
		// held and the pipes stay ours, so nobody else can take their
		// names (the helper may still connect, but nothing reads or
		// writes them); then letGo stops the process, if any.
		heldOwned, pipesOwned = false, false
		pipes.cancel()
		go func() {
			r := <-res
			letGo(r.proc, pipes, held)
		}()
		return nil, ctx.Err()
	}
	if sr.err != nil {
		if errors.Is(sr.err, syscall.Errno(win32.ERROR_CANCELLED)) {
			return nil, ErrCancelled
		}
		return nil, fmt.Errorf("elevate: starting the helper: %w", sr.err)
	}
	if sr.proc == 0 {
		return nil, errors.New("elevate: the shell started no process")
	}
	proc := sr.proc
	procOwned := true
	defer func() {
		switch {
		case procOwned && pipesOwned:
			// The helper may not have opened the pipes yet.
			heldOwned, pipesOwned = false, false
			go letGo(proc, pipes, held)
		case procOwned:
			syscall.TerminateProcess(proc, 1)
			syscall.CloseHandle(proc)
		}
	}()
	// SR0 I2: the process runs the program that was checked, so the
	// runas verb was not redirected to something else.
	img, err := startHooks.image(proc)
	if err != nil {
		return nil, fmt.Errorf("elevate: reading the helper's program path: %w", err)
	}
	if !strings.EqualFold(img, path) {
		return nil, fmt.Errorf("%w: the started process runs %q, not %q", errProtocol, img, path)
	}
	pid := win32.GetProcessId(win32.Handle(proc))

	// The prompt is over: the helper has helloTimeout to connect and
	// answer (SR0 I6).
	deadline := time.Now().Add(helloTimeout)
	for !pipes.connected() {
		switch {
		case pipes.err != nil:
			return nil, fmt.Errorf("elevate: waiting on the pipe: %w", pipes.err)
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case time.Now().After(deadline):
			return nil, errors.New("elevate: the helper did not answer in time")
		}
		if code, ok := exited(proc); ok {
			return nil, fmt.Errorf("elevate: the helper exited with status %d before it answered", code)
		}
	}
	for _, l := range pipes.l {
		client, err := win32.GetNamedPipeClientProcessId(win32.Handle(l.h))
		if err != nil || client != pid {
			return nil, fmt.Errorf("%w: pipe client is pid %d, started pid %d", errProtocol, client, pid)
		}
	}

	f := pipes.files(name)
	pipesOwned = false
	wait := func(timeout time.Duration) error {
		defer syscall.CloseHandle(proc)
		r, _ := syscall.WaitForSingleObject(proc, uint32(timeout/time.Millisecond))
		if r != waitObject0 {
			return errors.New("elevate: the helper did not exit in time")
		}
		code, _ := exited(proc)
		if code != 0 {
			return fmt.Errorf("elevate: the helper exited with status %d", code)
		}
		return nil
	}
	type hello struct {
		h   *Helper
		err error
	}
	got := make(chan hello, 1)
	go func() {
		h, err := handshake(f, f, o.MaxMessage, wait)
		got <- hello{h, err}
	}()
	var r hello
	select {
	case r = <-got:
	case <-ctx.Done():
		f.Close()
		return nil, ctx.Err()
	case <-time.After(time.Until(deadline)):
		f.Close()
		return nil, errors.New("elevate: the helper did not answer in time")
	}
	if r.err != nil {
		f.Close()
		return nil, r.err
	}
	if r.h.pid != int(pid) {
		f.Close()
		return nil, fmt.Errorf("%w: hello from pid %d, started pid %d", errProtocol, r.h.pid, pid)
	}
	procOwned = false
	return r.h, nil
}

// letGo gives up on a helper that was started, proc (0 for none), and
// then closes the pipes and the held path. Windows may refuse to let this
// process stop an elevated one, and the helper serves whoever answers at
// the pipe names it was given. So the names stay taken until it has
// exited or has opened both pipes: then it finds them closed and ends.
func letGo(proc syscall.Handle, pipes *pipeSet, held *heldPath) {
	if proc != 0 {
		syscall.TerminateProcess(proc, 1)
		pid := win32.GetProcessId(win32.Handle(proc))
		for !pipes.openedBy(pid) {
			if _, ok := exited(proc); ok {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		syscall.CloseHandle(proc)
	}
	pipes.close()
	held.close()
}

// exited reports a process's exit code once it has exited.
func exited(p syscall.Handle) (uint32, bool) {
	var code uint32
	if err := syscall.GetExitCodeProcess(p, &code); err != nil || code == stillActive {
		if r, _ := syscall.WaitForSingleObject(p, 0); r != waitObject0 {
			return 0, false
		}
	}
	return code, true
}

// helperParams is ShellExecuteEx's parameter string: HelperArg, the
// channel argument, then the app's arguments, each quoted with
// syscall.EscapeArg (no shell is involved).
func helperParams(channel string, args []string) string {
	q := []string{syscall.EscapeArg(HelperArg), syscall.EscapeArg(channel)}
	for _, a := range args {
		q = append(q, syscall.EscapeArg(a))
	}
	return strings.Join(q, " ")
}

// newPipeName is a pipe name with 128 random bits from crypto/rand.
func newPipeName() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return pipePrefix + hex.EncodeToString(b[:]), nil
}

// createPipe creates the one instance of pipe name: overlapped, byte
// mode, local clients only, and open to this user and BUILTIN\
// Administrators only (an administrator's account may run the helper
// when the user is a standard user). sid is this user and the pipe's
// owner, which the helper checks. It is set because Windows would
// otherwise take the token's default owner, which can be Administrators.
func createPipe(name, sid string, mode uint32) (syscall.Handle, error) {
	sd, err := win32.SecurityDescriptorFromString("O:" + sid + "D:P(A;;GA;;;" + sid + ")(A;;GA;;;BA)")
	if err != nil {
		return 0, fmt.Errorf("elevate: pipe security: %w", err)
	}
	h, err := win32.CreateNamedPipe(name, mode|win32.FILE_FLAG_OVERLAPPED|win32.FILE_FLAG_FIRST_PIPE_INSTANCE,
		win32.PIPE_TYPE_BYTE|win32.PIPE_READMODE_BYTE|win32.PIPE_WAIT|win32.PIPE_REJECT_REMOTE_CLIENTS,
		1, 64<<10, 64<<10, 0, sd)
	if err != nil {
		return 0, fmt.Errorf("elevate: creating the pipe: %w", err)
	}
	return syscall.Handle(h), nil
}

func currentUser() (string, error) {
	t, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		return "", err
	}
	defer t.Close()
	u, err := t.GetTokenUser()
	if err != nil {
		return "", err
	}
	return u.User.Sid.String()
}

type runasResult struct {
	proc syscall.Handle
	err  error
}

// runas starts path elevated through ShellExecuteEx on its own locked,
// COM-initialized thread, as the shell asks. The result comes once the
// user has answered the prompt.
func runas(path, params string, owner uintptr) <-chan runasResult {
	res := make(chan runasResult, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if win32.CoInitializeEx(win32.COINIT_APARTMENTTHREADED|win32.COINIT_DISABLE_OLE1DDE) == nil {
			defer win32.CoUninitialize()
		}
		verb, _ := syscall.UTF16PtrFromString("runas")
		file, err1 := syscall.UTF16PtrFromString(path)
		par, err2 := syscall.UTF16PtrFromString(params)
		win, err3 := win32.GetSystemWindowsDirectory()
		dir, err4 := syscall.UTF16PtrFromString(win + `\System32`)
		if err := errors.Join(err1, err2, err3, err4); err != nil {
			res <- runasResult{err: err}
			return
		}
		info := runasInfo(verb, file, par, dir, owner)
		err := win32.ShellExecuteEx(&info)
		res <- runasResult{proc: syscall.Handle(info.Process), err: err}
	}()
	return res
}

// runasInfo is the ShellExecuteEx request: the runas verb on a path,
// never a class or an association (Mask has no SEE_MASK_CLASSNAME or
// SEE_MASK_CLASSKEY), the process handle returned, no error dialogs,
// and System32 as the folder rather than the caller's, which the user
// can write.
func runasInfo(verb, file, params, dir *uint16, owner uintptr) win32.ShellExecuteInfo {
	return win32.ShellExecuteInfo{
		Mask:       win32.SEE_MASK_NOCLOSEPROCESS | win32.SEE_MASK_NOASYNC | win32.SEE_MASK_FLAG_NO_UI,
		Wnd:        win32.HWND(owner),
		Verb:       verb,
		File:       file,
		Parameters: params,
		Directory:  dir,
		Show:       win32.SW_HIDE,
	}
}

func processImage(p syscall.Handle) (string, error) {
	return win32.QueryFullProcessImageName(win32.Handle(p), 0)
}

// startHooks are the steps tests replace: no test starts a real prompt.
var startHooks = struct {
	check func(fsys winFS, p string) error
	runas func(path, params string, owner uintptr) <-chan runasResult
	image func(p syscall.Handle) (string, error)
}{checkWindows, runas, processImage}

// heldPath is winFS on handles opened once and held (SR0 I2): the
// program with read access, each folder up to the drive root with list
// access, all sharing read only. While they are open nobody can write,
// delete or rename any of them, so the B1 rule's answer stays true until
// the helper has started.
type heldPath struct{ h map[string]syscall.Handle }

const (
	fileReadData      = 0x0001 // FILE_LIST_DIRECTORY on a folder
	fileReadAttrs     = 0x0080
	readControl       = 0x00020000
	backupSemantics   = 0x02000000
	openReparsePoint  = 0x00200000
	synchronizeAccess = 0x00100000
)

func checkPath(p string) error {
	hp, err := holdPath(p)
	if err != nil {
		return err
	}
	defer hp.close()
	return checkWindows(hp, p)
}

func checkFolder(p string) error {
	if err := winDirForm(p); err != nil {
		return err
	}
	hp, err := hold("", p)
	if err != nil {
		return err
	}
	defer hp.close()
	return checkWinFolder(hp, p)
}

func init() { privilege.CheckMenuFolder = checkMenu }

// checkMenu is checkMenuFolder on this computer. This process must have
// administrator rights: its own account counts as an administrator's.
func checkMenu(dir string) error {
	if err := winDirForm(dir); err != nil {
		return err
	}
	self, err := currentUser()
	if err != nil {
		return err
	}
	data, err := win32.SHGetKnownFolderPath(&win32.FOLDERID_ProgramData, win32.KF_FLAG_DONT_VERIFY)
	if err != nil {
		return err
	}
	hp, err := hold("", dir)
	if err != nil {
		return err
	}
	defer hp.close()
	return checkMenuFolder(hp, dir, data, func(sid string) bool { return sid == self || builtinAdmin(sid) })
}

func holdPath(p string) (*heldPath, error) {
	if err := winPathForm(p); err != nil {
		return nil, err
	}
	return hold(p, winDir(p))
}

// hold opens the program p, unless it is empty, and dir with every folder
// above it.
func hold(p, dir string) (*heldPath, error) {
	hp := &heldPath{h: map[string]syscall.Handle{}}
	open := func(name string, flags uint32) error {
		n, err := syscall.UTF16PtrFromString(name)
		if err != nil {
			return err
		}
		h, err := syscall.CreateFile(n, fileReadData|fileReadAttrs|readControl|synchronizeAccess,
			syscall.FILE_SHARE_READ, nil, syscall.OPEN_EXISTING, flags|openReparsePoint, 0)
		if err != nil {
			return err
		}
		hp.h[name] = h
		return nil
	}
	held := func(name string, err error) error { return &PathError{name, "cannot be held open: " + err.Error()} }
	var beside []string
	if p != "" {
		if err := open(p, 0); err != nil {
			return nil, held(p, err)
		}
		beside = winSiblings(p)
	}
	// Files beside the program that change how Windows loads it, if
	// they exist: an external manifest and a DotLocal folder.
	for _, sib := range beside {
		if err := open(sib, backupSemantics); err != nil {
			if errors.Is(err, syscall.ERROR_FILE_NOT_FOUND) || errors.Is(err, syscall.ERROR_PATH_NOT_FOUND) {
				continue
			}
			hp.close()
			return nil, held(sib, err)
		}
	}
	for d := dir; ; d = winDir(d) {
		if err := open(d, backupSemantics); err != nil {
			hp.close()
			return nil, held(d, err)
		}
		if len(d) == 3 {
			return hp, nil
		}
	}
}

func (hp *heldPath) close() {
	for _, h := range hp.h {
		syscall.CloseHandle(h)
	}
	hp.h = nil
}

func (hp *heldPath) get(p string) (syscall.Handle, error) {
	h, ok := hp.h[p]
	if !ok {
		return 0, fs.ErrNotExist // a sibling that does not exist
	}
	return h, nil
}

func (hp *heldPath) driveType(root string) uint32 { return win32.GetDriveType(root) }

func (hp *heldPath) finalPath(p string) (string, error) {
	h, err := hp.get(p)
	if err != nil {
		return "", err
	}
	return win32.GetFinalPathNameByHandle(win32.Handle(h), 0)
}

func (hp *heldPath) object(p string) (winObject, error) {
	h, err := hp.get(p)
	if err != nil {
		return winObject{}, err
	}
	sd, err := win32.GetKernelObjectSecurity(win32.Handle(h), win32.OWNER_SECURITY_INFORMATION|win32.DACL_SECURITY_INFORMATION)
	if err != nil {
		return winObject{}, fmt.Errorf("security: %w", err)
	}
	o, err := parseSD(sd)
	if err != nil {
		return o, err
	}
	var fi syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(h, &fi); err != nil {
		return o, err
	}
	o.Attrs = fi.FileAttributes
	return o, nil
}

func (hp *heldPath) header(p string) (io.ReaderAt, error) {
	h, err := hp.get(p)
	if err != nil {
		return nil, err
	}
	return handleReader(h), nil
}

// handleReader reads a synchronous file handle at an offset.
type handleReader syscall.Handle

func (r handleReader) ReadAt(b []byte, off int64) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	ov := syscall.Overlapped{Offset: uint32(off), OffsetHigh: uint32(off >> 32)}
	var n uint32
	err := syscall.ReadFile(syscall.Handle(r), b, &n, &ov)
	if err == syscall.ERROR_HANDLE_EOF || err == nil && int(n) < len(b) {
		return int(n), io.EOF
	}
	return int(n), err
}

// pipeListener is one pipe's server end with its pending connect.
type pipeListener struct {
	h       syscall.Handle
	ev      syscall.Handle
	ov      *syscall.Overlapped
	pending bool
}

// pipeSet is the channel's two one-way pipes: name, which the caller
// writes and the helper reads, and replyName(name), the other way.
type pipeSet struct {
	l     [2]*pipeListener
	owner string // this user's SID, which owns both
	err   error
}

// replyName is the pipe the helper writes to. The helper derives it
// from the checked name itself, never from its arguments.
func replyName(name string) string { return name + "-r" }

func listenPipes(name string) (*pipeSet, error) {
	sid, err := currentUser()
	if err != nil {
		return nil, err
	}
	if !validSID(sid) { // the helper would refuse it, after the prompt
		return nil, fmt.Errorf("elevate: this user's SID %q has an unknown form", sid)
	}
	ps := &pipeSet{owner: sid}
	for i, n := range []string{name, replyName(name)} {
		mode := uint32(win32.PIPE_ACCESS_OUTBOUND)
		if i == 1 {
			mode = win32.PIPE_ACCESS_INBOUND
		}
		h, err := createPipe(n, sid, mode)
		if err != nil {
			ps.close()
			return nil, err
		}
		l := &pipeListener{h: h}
		ps.l[i] = l
		evh, err := win32.CreateEvent(true, false)
		if err != nil {
			ps.close()
			return nil, err
		}
		l.ev = syscall.Handle(evh)
		l.ov = &syscall.Overlapped{HEvent: l.ev}
		switch err := win32.ConnectNamedPipe(win32.Handle(h), l.ov); {
		case err == nil, err == syscall.Errno(win32.ERROR_PIPE_CONNECTED):
			win32.SetEvent(evh)
		case err == syscall.Errno(win32.ERROR_IO_PENDING):
			l.pending = true
		default:
			ps.close()
			return nil, fmt.Errorf("elevate: waiting on the pipe: %w", err)
		}
	}
	return ps, nil
}

// connected waits up to 100 ms and reports whether both pipes have
// their client. A failed connect is left in ps.err.
func (ps *pipeSet) connected() bool {
	all := true
	for _, l := range ps.l {
		if !l.pending {
			continue
		}
		if r, _ := syscall.WaitForSingleObject(l.ev, 50); r != waitObject0 {
			all = false
			continue
		}
		l.pending = false
		if _, err := win32.GetOverlappedResult(win32.Handle(l.h), l.ov, false); err != nil && ps.err == nil {
			ps.err = err
		}
	}
	return all && ps.err == nil
}

// openedBy reports whether process pid is the client of both pipes.
func (ps *pipeSet) openedBy(pid uint32) bool {
	for _, l := range ps.l {
		if c, err := win32.GetNamedPipeClientProcessId(win32.Handle(l.h)); err != nil || c != pid {
			return false
		}
	}
	return true
}

// cancel stops the pending connects; the pipes stay ours (and their
// names taken) until close.
func (ps *pipeSet) cancel() {
	for _, l := range ps.l {
		if l != nil && l.pending {
			syscall.CancelIoEx(l.h, l.ov)
			win32.GetOverlappedResult(win32.Handle(l.h), l.ov, true)
			l.pending = false
		}
	}
}

func (ps *pipeSet) close() {
	ps.cancel()
	for _, l := range ps.l {
		if l == nil {
			continue
		}
		if l.ev != 0 {
			syscall.CloseHandle(l.ev)
		}
		if l.h != 0 {
			syscall.CloseHandle(l.h)
		}
	}
}

// files hands both pipes to the Go runtime as one channel; the events
// are no longer needed.
func (ps *pipeSet) files(name string) *duplex {
	for _, l := range ps.l {
		syscall.CloseHandle(l.ev)
	}
	return &duplex{w: os.NewFile(uintptr(ps.l[0].h), name), r: os.NewFile(uintptr(ps.l[1].h), replyName(name))}
}

// duplex is a channel over two one-way pipe files.
type duplex struct{ r, w *os.File }

func (d *duplex) Read(b []byte) (int, error)         { return d.r.Read(b) }
func (d *duplex) Write(b []byte) (int, error)        { return d.w.Write(b) }
func (d *duplex) SetWriteDeadline(t time.Time) error { return d.w.SetWriteDeadline(t) }

// Close closes both pipes; the other side sees the channel end.
func (d *duplex) Close() error { return errors.Join(d.w.Close(), d.r.Close()) }
