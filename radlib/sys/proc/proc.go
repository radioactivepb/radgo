// Package proc lists the system's processes and controls trees of them:
// what a system monitor shows, what a terminal emulator asks before it
// closes a tab ("a program is still running") or opens a new one in the
// shell's folder, and what an IDE's Run and Stop buttons or a service
// supervisor need to end a program together with everything it started.
//
//	// Start a build in its own group and stop it when the user asks.
//	cmd := exec.Command("make", "-j8")
//	g, err := proc.Start(cmd)
//	if err != nil {
//		return err
//	}
//	defer g.Close()
//	...
//	// Ask nicely, give it two seconds, then force it.
//	err = g.Stop(ctx, 2*time.Second)
//
// # Listing
//
// List returns a snapshot of every process the caller can see and Find
// one by PID, each as a Process: PID, parent, name, executable, command
// line, user, start time, CPU time and resident memory. Fields the
// system does not let the caller read (another user's command line on
// macOS, a protected process on Windows) are left at their zero value;
// that is not an error. Descendants and Ancestors walk the parent links
// of a snapshot, down and up. Cwd reads a process's working directory.
//
// A snapshot is not atomic: processes start and end while it is taken,
// so a parent may be missing and a PID may already belong to another
// process by the time the caller acts on it. Start time tells two
// processes with the same PID apart, and End, EndTree and Group check it
// before they signal.
//
// # Ending trees
//
// Start runs an exec.Cmd as the head of a group that holds everything it
// starts: a new process group on Linux and macOS (or the session it
// leads, when the command sets SysProcAttr.Setsid), a job object on
// Windows. Group.Stop ends the whole group gracefully, waits up to a
// grace period, then forces the rest and waits, with a context, until
// every member is gone. Group.Kill forces at once. EndTree does the same
// for a process not started with Start (another program's, or a shell
// started with sys/pty.Start), following parent links only. End ends one
// process from a snapshot, without its descendants, and only if it is
// still the same one. WaitExit waits for any process to end.
//
// Graceful means SIGTERM on Linux and macOS. On Windows, which has no
// such signal, it means WM_CLOSE to each process's visible top-level
// windows and, for a Group, CTRL_BREAK_EVENT to its console process
// group. A console program that has a console window of its own (one in
// the classic console host, not in Windows Terminal) gets WM_CLOSE on
// that window from Stop and EndTree, which closes the console: Windows
// then ends every program in it, also one that is not a descendant, such
// as a program that attached itself to that console. End leaves console
// windows alone. Console programs without a window only end when forced.
// Forced means SIGKILL, or TerminateProcess and TerminateJobObject with
// exit code 1.
//
// A process that leaves the group (setsid, setpgid, or a Windows job
// breakaway) is still found through its parent links while its parent
// lives; one whose parent has already exited and that also left the
// group is out of reach. Zombies (ended but not yet reaped) count as
// gone.
//
// # Starting apart
//
// StartDetached is the opposite of Start: the program belongs to nobody
// and keeps running when the caller ends. The call waits a moment, so
// that a program that fails at once is reported.
//
//	cmd := exec.Command(path, "--profile", dir)
//	err := proc.StartDetached(ctx, cmd, nil) // watched for DefaultDetachWait
//
// # Systems
//
//   - Linux: /proc, and pidfd_send_signal (Linux 5.3 and later, else
//     kill) so that a signal never reaches a recycled PID. Tested.
//   - macOS: libproc (proc_listallpids, proc_pidinfo, proc_pidpath) and
//     sysctl KERN_PROCARGS2 and KERN_PROC through sys/ffi, and kill.
//     Group waits use kqueue NOTE_EXIT. Tested on GitHub's Macs.
//     Another user's process, a setuid program the caller started (top)
//     and a zombie have PID, parent, group, user, start time, executable
//     and name, but no command line, CPU time or memory (ps is setuid
//     root and shows those). The system keeps only 16 bytes of the name
//     for them; when the executable's file name starts with those, Name
//     is that file name, up to the 31 bytes it has for the caller's own
//     processes, and else the 16 bytes (as for a zombie).
//   - Windows: Toolhelp snapshots, NtQueryInformationProcess for the
//     command line (Windows 8.1 and later), the process environment block
//     for the working directory, and job objects. Tested on GitHub's
//     Windows machines.
//   - Every other system: every function returns an error matching
//     errors.ErrUnsupported.
//
// The functions are safe for concurrent use, and so are Group's methods.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"). Names marked Experimental are outside it.
//
// Tested on Linux, macOS and Windows. The structure offsets the package reads
// (proc_taskallinfo, kinfo_proc, PROCESS_MEMORY_COUNTERS, the process
// environment block) are taken from the system headers. Stopping a console program
// gracefully is not tested on Windows.
package proc

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/errs"
)

// MaxArgBytes is the most bytes of a process's command line that List
// and Find read, counting a NUL after each argument. A longer command
// line is cut at an argument boundary where possible and
// Process.ArgsTruncated is set. Linux allows command lines of several
// megabytes; a system monitor never needs them whole.
const MaxArgBytes = 256 << 10

// The errors this package returns. Each matches the standard error
// named beside it under errors.Is.
var (
	// ErrNotFound: no process has that PID (it has ended, or never
	// existed). Matches fs.ErrNotExist.
	ErrNotFound = errs.Kind("proc: no such process", fs.ErrNotExist)
	// ErrUnsupported: the system, or this kind of process on it, is not
	// supported. Matches errors.ErrUnsupported.
	ErrUnsupported = errs.Unsupported("proc: not supported on this system")
	// ErrClosed: the Group has been closed. Matches os.ErrClosed.
	ErrClosed = errs.Kind("proc: group closed", os.ErrClosed)
)

// Process is one process as a snapshot saw it. Fields the caller may not
// read are left at their zero value.
type Process struct {
	PID  int // process ID
	PPID int // parent's process ID; 0 when it has none
	// PGID is the process group on Linux and macOS; 0 on Windows.
	PGID int
	// Name is the system's short name for the process: the executable's
	// file name on Linux when it starts with the kernel's 15-byte comm
	// name (else comm itself), pbi_name on macOS (for another user's
	// process see the package doc), the image file name ("notepad.exe")
	// on Windows.
	Name string
	// Exe is the absolute path of the executable, or "" when unreadable.
	// On Linux an executable deleted or replaced since the process
	// started ends in " (deleted)", as the kernel reports it.
	Exe string
	// Args is the command line, program name first. On Windows it is
	// split by the rules of the Microsoft C runtime; the program decides
	// for itself how it splits its own. Nil when unreadable.
	Args []string
	// ArgsTruncated is set when Args stops at MaxArgBytes.
	ArgsTruncated bool
	// UID is the effective user ID on Linux and macOS; -1 on Windows and
	// when unknown.
	UID int
	// User is the user name ("DOMAIN\name" on Windows), or the decimal
	// UID when it has no name, or "" when unknown.
	User string
	// Start is when the process started; zero when unknown. On Linux it
	// is accurate to the kernel's clock tick (usually 10 ms).
	Start time.Time
	// CPU is the processor time used so far, user plus system.
	CPU time.Duration
	// RSS is the resident memory in bytes (the working set on Windows).
	RSS uint64
	// Zombie is set for a process that has ended but whose parent has not
	// yet collected its exit status (Linux and macOS). Exe, Args and RSS
	// are then empty.
	Zombie bool
}

// Descendants returns the processes in list that descend from pid,
// following PPID links, parents before their children and in PID order
// among siblings. pid itself is not included. list is not changed.
//
// A process that started before the parent its PPID names is not that
// parent's child: Windows does not update PPID when a parent exits, so
// the PID may since belong to an unrelated process. This check needs
// both start times; when either is unknown the link is followed.
func Descendants(list []Process, pid int) []Process {
	kids := make(map[int][]int, len(list))
	byPID := make(map[int]int, len(list))
	for i, p := range list {
		byPID[p.PID] = i
		if p.PID != p.PPID { // pid 0 on some systems is its own parent
			kids[p.PPID] = append(kids[p.PPID], i)
		}
	}
	var out []Process
	seen := map[int]bool{pid: true}
	queue := []int{pid}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		var parentStart time.Time
		if i, ok := byPID[cur]; ok {
			parentStart = list[i].Start
		}
		ks := kids[cur]
		sort.Slice(ks, func(a, b int) bool { return list[ks[a]].PID < list[ks[b]].PID })
		for _, i := range ks {
			p := list[i]
			if seen[p.PID] {
				continue
			}
			if !parentStart.IsZero() && !p.Start.IsZero() && p.Start.Before(parentStart) {
				continue
			}
			seen[p.PID] = true
			out = append(out, p)
			queue = append(queue, p.PID)
		}
	}
	return out
}

// List returns every process the caller can see, in PID order. It
// returns an error wrapping ctx.Err() if ctx ends first.
func List(ctx context.Context) ([]Process, error) {
	list, err := list(ctx)
	if err != nil {
		return nil, err
	}
	sort.Slice(list, func(i, j int) bool { return list[i].PID < list[j].PID })
	return list, nil
}

// Find returns the process with the given PID, or an error matching
// ErrNotFound. A PID of zero or less is never found.
func Find(pid int) (Process, error) {
	if pid <= 0 {
		return Process{}, fmt.Errorf("proc: find %d: %w", pid, ErrNotFound)
	}
	return find(pid)
}

// Cwd returns the working directory of the process with the given PID.
// Reading another user's process usually needs administrator rights;
// the error then matches fs.ErrPermission. On Windows a 64-bit process
// cannot be read by a 32-bit program, and the error matches
// ErrUnsupported.
func Cwd(pid int) (string, error) {
	if pid <= 0 {
		return "", fmt.Errorf("proc: cwd %d: %w", pid, ErrNotFound)
	}
	return cwd(pid)
}

// WaitExit waits until the process with the given PID has ended (a
// zombie counts as ended), checking every 50 ms or so, and returns nil;
// or an error wrapping ctx.Err() if ctx ends first. A process that has
// already ended returns nil at once, and so does a PID of zero or less.
// A PID recycled by a new process while WaitExit polls is told apart by
// its start time. To wait for a child the caller started, prefer
// exec.Cmd.Wait or Group.Wait, which also collect its exit status.
//
// Experimental: it may take a Process, as End does, instead of a PID that
// may be reused.
func WaitExit(ctx context.Context, pid int) error {
	if pid <= 0 {
		return nil
	}
	first, err := find(pid)
	if errors.Is(err, ErrNotFound) || first.Zombie {
		return nil
	}
	if err != nil {
		return err
	}
	return pollUntil(ctx, func() bool {
		// A failure to read says nothing about the process: ask again.
		done, err := ended(first)
		return err == nil && done
	})
}

// EndTree ends the process with the given PID and its descendants: it
// signals them gracefully (see the package doc), waits up to grace for
// them to end, then forces whatever is left, including descendants
// started in the meantime, and waits until all are gone. A grace of
// zero forces at once. It returns nil when every process has ended, or
// an error wrapping ctx.Err() if ctx ends first (the processes may then
// still be running). A process that has already ended is not an error.
// A PID of zero or less names no process: EndTree returns nil without
// signalling anything (on Unix, kill(0) and kill(-n) would address whole
// process groups).
//
// On Windows only visible windows are asked, so a program that has none
// showing, such as one in the notification area, is forced after grace;
// ask it with sys/appctl.AskQuit first, which also lets it refuse. A
// console program's own console window is such a window: closing it ends
// every program in that console, also one outside the tree (see the
// package doc).
//
// EndTree takes the process that has pid when it is called. A PID that
// was noted earlier may be another program's by then: where that
// matters, keep the Process from Find, and End it, which checks that it
// is still the same one (End ends that process only, not its
// descendants). From then on EndTree checks each process's start time
// before it signals, so a PID recycled during the call is left alone. Ending another user's processes
// needs the rights to; those it may not signal are reported as an error
// matching fs.ErrPermission once the rest have ended.
//
// Experimental: it may take a Process, as End does, instead of a PID that
// may be reused.
func EndTree(ctx context.Context, pid int, grace time.Duration) error {
	if pid <= 0 {
		return nil
	}
	root, err := find(pid)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	t := &tree{known: map[ident]bool{identOf(root): true}}
	return t.end(ctx, grace)
}

// ident tells processes apart across PID reuse.
type ident struct {
	pid   int
	start time.Time
}

func identOf(p Process) ident { return ident{p.PID, p.Start} }

func sameStart(a, b Process) bool { return a.Start.Equal(b.Start) }

// tree is the state of one EndTree or Group.Stop: the processes found so
// far, and the hooks a Group adds.
type tree struct {
	known map[ident]bool
	// members, if set, adds the group's own members from a snapshot.
	members func(list []Process) []Process
	// group, if set, signals the whole group at once.
	group func(force bool)
	// done, if set, is closed once the group's head has been reaped.
	done <-chan struct{}
}

// alive returns the live (non-zombie) processes of the tree in list,
// adding newly found descendants and members to t.known.
func (t *tree) alive(list []Process) []Process {
	var live []Process
	seen := map[int]bool{}
	add := func(p Process) {
		if gone(p) || seen[p.PID] {
			return
		}
		seen[p.PID] = true
		t.known[identOf(p)] = true
		live = append(live, p)
	}
	for _, p := range list {
		if t.known[identOf(p)] {
			add(p)
		}
	}
	if t.members != nil {
		for _, p := range t.members(list) {
			add(p)
		}
	}
	for _, p := range append([]Process(nil), live...) {
		for _, d := range Descendants(list, p.PID) {
			add(d)
		}
	}
	return live
}

// signalAll signals the live processes and the group, and returns the
// first permission error, if any.
func (t *tree) signalAll(live []Process, force bool) error {
	var perm error
	for _, p := range live {
		if err := sendSignal(p, force); err != nil && errors.Is(err, fs.ErrPermission) && perm == nil {
			perm = err
		}
	}
	return perm
}

func (t *tree) headDone() bool {
	if t.done == nil {
		return true
	}
	select {
	case <-t.done:
		return true
	default:
		return false
	}
}

func (t *tree) end(ctx context.Context, grace time.Duration) error {
	force := grace <= 0
	signalled := map[ident]bool{}
	groupSignalled := false
	var permErr error
	step := func() (bool, error) {
		list, err := list(ctx)
		if err != nil {
			return false, err
		}
		live := t.alive(list)
		if len(live) == 0 && t.headDone() {
			return true, nil
		}
		var fresh []Process
		for _, p := range live {
			if !signalled[identOf(p)] {
				signalled[identOf(p)] = true
				fresh = append(fresh, p)
			}
		}
		if t.group != nil && !groupSignalled {
			groupSignalled = true
			t.group(force)
		}
		if err := t.signalAll(fresh, force); err != nil && permErr == nil {
			permErr = err
		}
		// Only processes we may not signal remain: report that rather
		// than waiting forever.
		if permErr != nil && force && len(live) > 0 && allDenied(live) {
			return true, permErr
		}
		return false, nil
	}
	run := func(deadline <-chan time.Time) (bool, error) {
		delay := 10 * time.Millisecond
		for {
			ok, err := step()
			if ok || err != nil {
				return ok, err
			}
			tm := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				tm.Stop()
				return false, fmt.Errorf("proc: end tree: %w", ctx.Err())
			case <-deadline:
				tm.Stop()
				return false, nil
			case <-t.done:
				tm.Stop()
				t.done = nil // closed: headDone is now true
			case <-tm.C:
			}
			if delay < 100*time.Millisecond {
				delay *= 2
			}
		}
	}
	if !force {
		tm := time.NewTimer(grace)
		defer tm.Stop()
		ok, err := run(tm.C)
		if ok || err != nil {
			return err
		}
		force = true
		signalled = map[ident]bool{} // force everything still there
		groupSignalled = false
	}
	_, err := run(nil)
	if err == nil && permErr != nil {
		err = permErr
	}
	return err
}

// allDenied reports whether every process in live refuses signals.
func allDenied(live []Process) bool {
	for _, p := range live {
		if err := signalCheck(p); err == nil || !errors.Is(err, fs.ErrPermission) {
			return false
		}
	}
	return true
}

func pollUntil(ctx context.Context, done func() bool) error {
	delay := 10 * time.Millisecond
	for !done() {
		tm := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			tm.Stop()
			return fmt.Errorf("proc: wait: %w", ctx.Err())
		case <-tm.C:
		}
		if delay < 50*time.Millisecond {
			delay += 10 * time.Millisecond
		}
	}
	return nil
}

// Group is a process the caller started with Start, together with
// everything it starts in turn. Its methods are safe for concurrent use.
type Group struct {
	cmd     *exec.Cmd
	done    chan struct{}
	waitErr error
	head    Process // the head as first seen, for its start time

	mu     sync.Mutex
	closed bool
	// exited is set by headExited once the head has exited. On Linux
	// and macOS this happens before the head is reaped (see waitHead),
	// while the zombie head still holds its PID and group ID; from then
	// on the group ID no longer tells who is a member (#548).
	exited bool
	sys    groupSys // per-system state (the Windows job object)
}

// Start starts cmd as the head of a new Group. On Linux and macOS it
// sets cmd.SysProcAttr.Setpgid, unless SysProcAttr.Setsid is set (the
// new session then serves as the group); it returns an error if
// SysProcAttr asks to join an existing process group. On Windows it
// adds CREATE_NEW_PROCESS_GROUP and CREATE_SUSPENDED to the creation
// flags, puts the process in a new job object, then resumes it, so
// that nothing it starts escapes the job. cmd must not have been
// started.
//
// Start collects cmd's exit status itself: call Group.Wait, not
// cmd.Wait. As with cmd.Wait, Group.Wait and Done wait for cmd's
// output copying to finish too; set cmd.WaitDelay when the group's
// processes may hold cmd's pipes open after the head exits. The wait
// begins at once, and it closes the pipes of cmd.StdoutPipe and
// cmd.StderrPipe when the head exits, read to the end or not: to read
// all of the output, set cmd.Stdout and cmd.Stderr to a writer or to
// the write end of an os.Pipe instead. Call Close when done with the
// group.
func Start(cmd *exec.Cmd) (*Group, error) {
	if cmd.Process != nil {
		return nil, errors.New("proc: start: command already started")
	}
	g := &Group{cmd: cmd, done: make(chan struct{})}
	if err := g.start(); err != nil {
		return nil, err
	}
	g.head, _ = find(cmd.Process.Pid)
	if g.head.PID == 0 {
		g.head = Process{PID: cmd.Process.Pid}
	}
	go func() {
		// Wait for the head to exit without reaping it where the system
		// allows, so that the zombie head keeps its PID, and with it the
		// group ID, while the last members are recorded. cmd.Wait reaps
		// the head first and may then wait long for output copying.
		early := waitHead(cmd.Process.Pid)
		if early {
			g.headExited()
		}
		err := cmd.Wait()
		if !early {
			g.headExited() // before done: Stop after Wait must see the members
		}
		g.waitErr = err
		close(g.done)
	}()
	return g, nil
}

// PID returns the process ID of the group's head.
func (g *Group) PID() int { return g.cmd.Process.Pid }

// Done returns a channel that is closed once the group's head has ended
// and Wait's result is ready. Other members may still be running.
func (g *Group) Done() <-chan struct{} { return g.done }

// Wait waits for the group's head to end and returns what exec.Cmd.Wait
// returned (an *exec.ExitError for a non-zero exit status), or an error
// wrapping ctx.Err() if ctx ends first; the processes are then left
// running. Wait may be called any number of times, from any goroutine.
// It does not wait for the head's descendants; Stop does.
func (g *Group) Wait(ctx context.Context) error {
	select {
	case <-g.done:
		return g.waitErr
	case <-ctx.Done():
		return fmt.Errorf("proc: wait: %w", ctx.Err())
	}
}

// Stop ends the group: it signals every member gracefully (see the
// package doc), waits up to grace for all to end, then forces those left
// and waits until every member has ended and the head has been reaped.
// A grace of zero forces at once. It returns nil when all are gone, or
// an error wrapping ctx.Err() if ctx ends first. Stopping a group whose
// processes have all ended returns nil. On Linux and macOS, once the head
// has exited, the members are the processes that were in its process
// group when it exited (taken before it is reaped, while its group ID
// cannot belong to anyone else), and what they start in turn: an
// unrelated group that later gets the same group ID is left alone. A
// member's child started after the head exited is missed if its parent
// has ended before Stop or Kill looks.
//
// On Windows a member's own console window is closed too, which ends
// every program in that console, also one that is not a member (see the
// package doc).
func (g *Group) Stop(ctx context.Context, grace time.Duration) error {
	if err := g.check(); err != nil {
		return err
	}
	t := &tree{
		known:   map[ident]bool{identOf(g.head): true},
		members: g.members,
		group:   g.signalGroup,
		done:    g.done,
	}
	if g.head.Start.IsZero() {
		t.known = map[ident]bool{}
		t.members = func(list []Process) []Process {
			out := g.members(list)
			if g.headHasExited() { // the PID may be reaped: no longer ours
				return out
			}
			for _, p := range list {
				if p.PID == g.head.PID {
					out = append(out, p)
				}
			}
			return out
		}
	}
	return t.end(ctx, grace)
}

// Kill forces every member of the group to end, without waiting. Call
// Wait or Stop to wait for them.
func (g *Group) Kill() error {
	if err := g.check(); err != nil {
		return err
	}
	g.signalGroup(true)
	l, err := list(context.Background())
	if err != nil {
		return err
	}
	t := &tree{known: map[ident]bool{identOf(g.head): true}, members: g.members}
	for _, p := range t.alive(l) {
		sendSignal(p, true)
	}
	return nil
}

// Close releases what the group holds (the job object on Windows). It
// does not end any process. After Close, Stop and Kill return ErrClosed;
// Wait and Done still work. Close is safe to call more than once.
func (g *Group) Close() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return nil
	}
	g.closed = true
	return g.sys.close()
}

// headHasExited reports whether headExited has run.
func (g *Group) headHasExited() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.exited
}

func (g *Group) check() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return ErrClosed
	}
	return nil
}

// gone reports whether p has ended and only waits to be collected. macOS
// says nothing but the PID about such a process.
func gone(p Process) bool {
	return p.Zombie || (runtime.GOOS == "darwin" && p.Start.IsZero())
}
