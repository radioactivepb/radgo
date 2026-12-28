//go:build linux && (amd64 || arm64)

package chelper

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/internal/restart"
	"git.radon.win/radon/radgo/radlib/sys/memfd"
)

// ErrEnded is what every call returns once the helper has ended, been
// ended for not answering, or been closed.
var ErrEnded = errors.New("the helper process has ended")

// Options for [Start]. The zero value is good.
type Options struct {
	// Memory is the size of the shared memory. It counts only where it is
	// used. Zero is 1 GiB.
	Memory int
	// Timeout is how long a batch may take that has none of its own. Zero
	// is 10 seconds.
	Timeout time.Duration
	// Log gets each line that the C libraries print. It is called from
	// another goroutine. Nil drops them.
	Log func(line string)
}

// Process is a running helper.
type Process struct {
	mem     *memory
	timeout time.Duration
	libc    struct{ dlopen, dlsym, dlerror, memcpy, strncpy, sendmsg, recvmsg, close Func }

	wordMu sync.Mutex
	words  int // used in the memory's first unit

	runMu   sync.Mutex // held during a batch
	sock    int        // batches and answers
	fdSock  int        // descriptors, both ways
	giving  sync.Mutex // held by GiveFD
	current time.Duration

	proc *os.Process
	done chan struct{} // closed when the helper has ended

	stopping sync.Once

	mu     sync.Mutex
	err    error
	closed bool
}

const (
	exitClash    = 101 // the code's exit status: its address range is taken
	defaultRoom  = 1 << 30
	defaultLimit = 10 * time.Second
	startLimit   = 10 * time.Second
)

// Start starts a helper. It takes a few milliseconds.
func Start(o Options) (*Process, error) {
	p, err := start(o)
	if err != nil {
		return nil, fmt.Errorf("chelper: %w", err)
	}
	return p, nil
}

func start(o Options) (*Process, error) {
	if raisedRights() {
		return nil, errors.New("not in a program with raised rights")
	}
	if o.Memory < 0 || o.Memory > maxMemory {
		return nil, fmt.Errorf("%d bytes of memory", o.Memory)
	}
	if o.Memory == 0 {
		o.Memory = defaultRoom
	}
	if o.Timeout <= 0 {
		o.Timeout = defaultLimit
	}
	interp, err := interpreter()
	if err != nil {
		return nil, fmt.Errorf("find the system's loader: %w", err)
	}
	mem, err := newMemory(max(o.Memory, 2*unit))
	if err != nil {
		return nil, err
	}
	for try := range 8 {
		// A helper may have no room where a closed one had it, so only
		// the first try takes a spare range.
		if try > 0 || !mem.reuse() {
			if err = mem.mapSomewhere(); err != nil {
				break
			}
		}
		var p *Process
		p, err = launch(o, mem, program(interp, uint64(mem.base), uint64(mem.size)))
		if err == nil {
			if err = p.findLibc(); err == nil {
				return p, nil
			}
			p.Close()
			return nil, err
		}
		if !errors.Is(err, errClash) {
			break
		}
	}
	mem.unmap()
	mem.close()
	return nil, err
}

// raisedRights reports whether the app has rights that its user doesn't,
// from a setuid bit or file capabilities. The user could then have their
// own code loaded into the helper, through LD_LIBRARY_PATH for one.
func raisedRights() bool {
	b, err := os.ReadFile("/proc/self/auxv")
	if err != nil {
		return true
	}
	const secure = 23 // AT_SECURE
	for ; len(b) >= 16; b = b[16:] {
		if binary.NativeEndian.Uint64(b) == secure {
			return binary.NativeEndian.Uint64(b[8:]) != 0
		}
	}
	return true
}

var errClash = errors.New("the helper has no room at the memory's address")

// Places for the program, best first. Systems that forbid programs in
// memory (vm.memfd_noexec=2) may still allow a file without a name.
var programFiles = func() []func() (*os.File, error) {
	places := []func() (*os.File, error){func() (*os.File, error) {
		const exec = 0x10 // MFD_EXEC
		fd, err := memfd.Open("chelper", memfd.Cloexec|memfd.AllowSealing|exec)
		if errors.Is(err, syscall.EINVAL) { // before Linux 6.3
			fd, err = memfd.Open("chelper", memfd.Cloexec|memfd.AllowSealing)
		}
		if err != nil {
			return nil, err
		}
		return os.NewFile(uintptr(fd), "chelper"), nil
	}}
	for _, dir := range []string{os.Getenv("XDG_RUNTIME_DIR"), "/dev/shm", os.TempDir()} {
		if filepath.IsAbs(dir) {
			places = append(places, func() (*os.File, error) {
				const tmpfile = 0x400000 | syscall.O_DIRECTORY
				return os.OpenFile(dir, tmpfile|os.O_RDWR|os.O_EXCL, 0o700) // O_EXCL: it can't get a name later
			})
		}
	}
	return places
}

// launch starts the program and waits until it is ready.
func launch(o Options, mem *memory, prog []byte) (*Process, error) {
	var errs []error
	for _, place := range programFiles() {
		f, err := place()
		if err == nil {
			var p *Process
			p, err = launchFile(o, mem, prog, f)
			f.Close()
			if err == nil {
				return p, nil
			}
			if errors.Is(err, errClash) || !errors.Is(err, os.ErrPermission) {
				return nil, err
			}
		}
		errs = append(errs, err)
	}
	return nil, fmt.Errorf("the system lets no program start: %w", errors.Join(errs...))
}

func launchFile(o Options, mem *memory, prog []byte, f *os.File) (*Process, error) {
	if _, err := f.Write(prog); err != nil {
		return nil, err
	}
	// No other process may change the program from here on. Only a file
	// from memfd_create can be sealed; the others go without.
	const addSeals, sealSealShrinkGrowWrite = 1033, 1 | 2 | 4 | 8
	syscall.Syscall(sysFcntl, f.Fd(), addSeals, sealSealShrinkGrowWrite)
	// A file that is open for writing can't be run.
	ro, err := os.Open(fmt.Sprintf("/proc/self/fd/%d", f.Fd()))
	if err != nil {
		return nil, err
	}
	defer ro.Close()
	if err := f.Close(); err != nil {
		return nil, err
	}

	null, err := os.Open(os.DevNull)
	if err != nil {
		return nil, err
	}
	defer null.Close()
	out, outW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer outW.Close()
	bell, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_SEQPACKET|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		out.Close()
		return nil, os.NewSyscallError("socketpair", err)
	}
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_SEQPACKET|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		out.Close()
		syscall.Close(bell[0])
		syscall.Close(bell[1])
		return nil, os.NewSyscallError("socketpair", err)
	}
	p := &Process{mem: mem, timeout: o.Timeout, words: 16, sock: bell[0], fdSock: fds[0], done: make(chan struct{})}

	// The code knows these numbers: 3 for batches, 4 for descriptors, 5
	// the memory. It closes everything from 5 on.
	attr := &os.ProcAttr{
		Dir:   "/",
		Env:   environment(os.Environ()),
		Files: []*os.File{null, outW, outW, dup(bell[1]), dup(fds[1]), dup(mem.fd), ro},
		Sys: &syscall.SysProcAttr{
			Setpgid:   true, // Ctrl-C in a terminal is for the app
			Pdeathsig: syscall.SIGKILL,
		},
	}
	syscall.Close(bell[1])
	syscall.Close(fds[1])
	started := make(chan error, 1)
	lines := make(chan string, 1)
	go func() {
		// Linux sends Pdeathsig when the thread ends that started the
		// process. So this goroutine keeps its thread, which ends with it.
		runtime.LockOSThread()
		var proc *os.Process
		err := restart.Start(func() (err error) {
			proc, err = os.StartProcess("/proc/self/fd/6", []string{filepath.Base(os.Args[0]) + "-gpu"}, attr)
			return err
		}, func() { proc.Kill() }, p.done)
		for _, f := range attr.Files[3:6] {
			f.Close()
		}
		p.proc = proc
		started <- err
		if err != nil {
			return
		}
		state, err := proc.Wait()
		why := fmt.Sprint(state)
		if err != nil {
			why = err.Error()
		}
		select {
		case last := <-lines:
			if last != "" {
				why += ": " + last
			}
		case <-time.After(100 * time.Millisecond): // a program that the driver started holds the pipe
		}
		out.Close()
		if state != nil && state.ExitCode() == exitClash {
			p.setErr(fmt.Errorf("%w: %w", ErrEnded, errClash))
		}
		p.setErr(fmt.Errorf("%w: %s", ErrEnded, why))
		close(p.done)
	}()
	err = <-started
	outW.Close() // so that the log ends with the helper
	if err != nil {
		out.Close()
		p.closeSockets()
		return nil, err
	}
	go func() { lines <- readLog(out, o.Log) }()

	if _, err := p.receiveAnswer(startLimit); err != nil {
		err = p.end(err)
		p.closeSockets()
		return nil, err
	}
	return p, nil
}

// dup makes an *os.File of its own for a descriptor.
func dup(fd int) *os.File {
	n, _, e := syscall.Syscall(sysFcntl, uintptr(fd), syscall.F_DUPFD_CLOEXEC, 0)
	if e != 0 {
		return nil // StartProcess then closes that number, and the helper ends
	}
	return os.NewFile(n, "")
}

// readLog hands on what the helper prints and returns its last lines.
func readLog(r io.ReadCloser, log func(string)) string {
	defer r.Close()
	var last []string
	br := bufio.NewReaderSize(r, 4096)
	for {
		b, _, err := br.ReadLine() // long lines come in pieces
		if err != nil {
			return strings.Join(last, "; ")
		}
		line := strings.ToValidUTF8(string(b), "\uFFFD")
		if log != nil {
			log(line)
		}
		if line != "" {
			last = append(last[max(0, len(last)-2):], line[:min(len(line), 300)])
		}
	}
}

// Err returns nil while the helper runs, and later an [ErrEnded] that says
// why it doesn't.
func (p *Process) Err() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.err
}

// Done returns a channel that is closed when the helper has ended.
func (p *Process) Done() <-chan struct{} { return p.done }

// setErr keeps the first reason.
func (p *Process) setErr(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.err == nil {
		p.err = err
	}
}

// end ends the helper because of err and returns the reason to report.
func (p *Process) end(err error) error {
	if !errors.Is(err, io.EOF) { // else the exit status says more
		p.setErr(fmt.Errorf("%w: %w", ErrEnded, err))
	}
	// The caller has waited long enough: a helper that is stuck in the
	// kernel must not hold it up further.
	p.stop(err, 100*time.Millisecond)
	return p.Err()
}

// stop kills the helper unless it ends by itself: it may be about to say
// why. It waits for the end as long as patience says; a process stuck in
// the kernel is left behind.
func (p *Process) stop(err error, patience time.Duration) {
	if errors.Is(err, io.EOF) {
		select {
		case <-p.done:
			return
		case <-time.After(time.Second):
		}
	}
	p.proc.Kill()
	select {
	case <-p.done:
	case <-time.After(patience):
		p.setErr(fmt.Errorf("%w: %w", ErrEnded, err))
	}
}

// Close ends the helper and gives the shared memory back. A batch that is
// running is cut off, and later ones return [ErrEnded]. What a [Block] or
// a [Batch] still points to reads as zero from then on. Free the blocks and
// batches: only then can another process use their address range.
func (p *Process) Close() error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	if p.err == nil {
		p.err = fmt.Errorf("%w: closed", ErrEnded)
	}
	p.mu.Unlock()
	p.Stop()
	p.runMu.Lock()
	defer p.runMu.Unlock()
	p.closeSockets()
	p.mem.close()
	return nil
}

// Stop ends the helper as Close does, but the shared memory stays as it is
// until Close, for those who still read what the helper left there.
func (p *Process) Stop() {
	p.stopping.Do(func() {
		p.setErr(fmt.Errorf("%w: closed", ErrEnded))
		// An idle helper ends when it sees the end of the socket, and a batch
		// that is running stops waiting.
		syscall.Shutdown(p.sock, syscall.SHUT_RDWR)
		select {
		case <-p.done:
		case <-time.After(300 * time.Millisecond):
		}
		p.stop(nil, time.Second)
	})
}

func (p *Process) closeSockets() {
	syscall.Close(p.sock)
	syscall.Close(p.fdSock)
	p.sock, p.fdSock = -1, -1
}

// run has the helper make the calls at batch and returns how many it made.
func (p *Process) run(batch Ptr, timeout time.Duration, fds []*FD) (uint64, error) {
	p.runMu.Lock()
	defer p.runMu.Unlock()
	if err := p.Err(); err != nil {
		return 0, err
	}
	// No answer may be there before the question. It would be taken for
	// the answer to this batch, and none of its calls would have been made.
	if err := silent(p.sock); err != nil {
		return 0, p.end(err)
	}
	if len(fds) > 0 {
		if err := silent(p.fdSock); err != nil {
			return 0, p.end(err)
		}
	}
	var w [8]byte
	binary.NativeEndian.PutUint64(w[:], uint64(batch))
	const noSignal = 0x4000
	for {
		// The helper has read everything before, so there is room.
		_, err := syscall.SendmsgN(p.sock, w[:], nil, nil, noSignal|syscall.MSG_DONTWAIT)
		if err == nil {
			break
		}
		if err == syscall.EAGAIN {
			return 0, p.end(errNonsense)
		}
		if err != syscall.EINTR {
			return 0, p.end(io.EOF)
		}
	}
	done, err := p.receiveAnswer(timeout)
	if err != nil {
		return 0, p.end(err)
	}
	p.receive(fds)
	return done, nil
}

var errNonsense = errors.New("it answered nonsense")

// silent returns an error if there is something to read or the other side
// is gone.
func silent(sock int) error {
	var b [1]byte
	for {
		const peek = syscall.MSG_DONTWAIT | syscall.MSG_PEEK // PEEK: a descriptor must not get lost
		n, _, e := syscall.RawSyscall6(syscall.SYS_RECVFROM, uintptr(sock), uintptr(unsafe.Pointer(&b[0])), 1, peek, 0, 0)
		switch {
		case e == syscall.EAGAIN:
			return nil
		case e == syscall.EINTR:
			continue
		case e != 0 || n == 0:
			return io.EOF
		}
		return errNonsense
	}
}

// receiveAnswer waits in the system call rather than in Go's poller: an
// answer usually comes within microseconds.
func (p *Process) receiveAnswer(timeout time.Duration) (uint64, error) {
	end := time.Now().Add(timeout)
	if p.current != timeout {
		tv := syscall.NsecToTimeval(max(int64(timeout), 1000))
		if err := syscall.SetsockoptTimeval(p.sock, syscall.SOL_SOCKET, syscall.SO_RCVTIMEO, &tv); err != nil {
			return 0, os.NewSyscallError("setsockopt", err)
		}
		p.current = timeout
	}
	var w [16]byte
	for {
		n, err := syscall.Read(p.sock, w[:])
		switch {
		case err == syscall.EINTR && time.Now().Before(end):
			continue
		case err == syscall.EINTR || err == syscall.EAGAIN:
			return 0, fmt.Errorf("no answer in %v", timeout)
		case err != nil || n == 0:
			return 0, io.EOF
		case n != 8:
			return 0, errNonsense
		}
		return binary.NativeEndian.Uint64(w[:]), nil
	}
}

// newWord returns a word that lives as long as the process.
func (p *Process) newWord() (Ptr, *uint64, error) {
	p.wordMu.Lock()
	defer p.wordMu.Unlock()
	if err := p.Err(); err != nil {
		return 0, nil, err
	}
	if p.words+8 > unit {
		return 0, nil, errors.New("chelper: too many functions")
	}
	at := p.words
	p.words += 8
	return p.mem.base + Ptr(at), (*uint64)(unsafe.Pointer(&p.mem.data[at])), nil
}

func (p *Process) findLibc() error {
	c := &p.libc
	// The code has put these two into the first words.
	c.dlopen = Func{"dlopen", p.mem.base, (*uint64)(p.mem.at(p.mem.base))}
	c.dlsym = Func{"dlsym", p.mem.base + 8, (*uint64)(p.mem.at(p.mem.base + 8))}
	f, err := (&Library{p: p, name: "the C library"}).Funcs("dlerror", "memcpy", "strncpy", "sendmsg", "recvmsg", "close")
	if err != nil {
		return err
	}
	c.dlerror, c.memcpy, c.strncpy, c.sendmsg, c.recvmsg, c.close = f[0], f[1], f[2], f[3], f[4], f[5]
	return nil
}

// Memcpy is C's memcpy, for memory that only the helper can see.
func (p *Process) Memcpy() Func { return p.libc.memcpy }

// Library is a C library that the helper has loaded.
type Library struct {
	p      *Process
	name   string
	handle uint64
}

// Open loads a library as dlopen does, by its name or path. It stays
// loaded.
func (p *Process) Open(name string) (*Library, error) {
	b := p.NewBatch()
	defer b.Free()
	const now = 2 // RTLD_NOW
	h := b.Call(p.libc.dlopen, uint64(b.String(name)), now)
	if err := b.Run(); err != nil {
		return nil, err
	}
	if h.Uint64() != 0 {
		return &Library{p, name, h.Uint64()}, nil
	}
	// The message is in memory that only the helper sees.
	msg := b.Call(p.libc.dlerror)
	buf, text := Slice[byte](b, 1024)
	b.Call(p.libc.strncpy, uint64(buf), 0, uint64(len(text)-1)).Load(1, msg.Ptr())
	if err := b.Run(); err != nil {
		return nil, err
	}
	return nil, fmt.Errorf("chelper: %s", strings.ToValidUTF8(cString(text), "\uFFFD"))
}

func cString(b []byte) string {
	s, _, _ := strings.Cut(string(b), "\x00")
	return s
}

// Funcs looks functions up. It is an error if one is missing.
func (l *Library) Funcs(names ...string) ([]Func, error) {
	b := l.p.NewBatch()
	defer b.Free()
	fs := make([]Func, len(names))
	for i, n := range names {
		f, err := l.p.NewFunc(n)
		if err != nil {
			return nil, err
		}
		b.Call(l.p.libc.dlsym, l.handle, uint64(b.String(n))).Into(f)
		fs[i] = f
	}
	if err := b.Run(); err != nil {
		return nil, err
	}
	for _, f := range fs {
		if !f.Found() {
			if err := l.p.Err(); err != nil {
				return nil, err // Close has cleared the memory since
			}
			return nil, fmt.Errorf("chelper: %s has no function %s", l.name, f.Name)
		}
	}
	return fs, nil
}
