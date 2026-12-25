// Package crash keeps what a desktop program printed when it crashed and
// hands it back as a Report on the next start, so a GUI program that
// panics no longer just disappears.
//
// A Go program that panics with no recover, or hits a fatal error such as
// a concurrent map write or a stack overflow, prints a stack trace to
// standard error and exits. A GUI program has no console, so the trace is
// lost. Init sends that output to a file in the program's state folder as
// well (with runtime/debug.SetCrashOutput, so panics in any goroutine are
// kept), and Pending on the next start returns what was kept:
//
//	func main() {
//		rec, err := crash.Init("myapp", &crash.Options{Version: version})
//		if err != nil {
//			log.Print(err) // run without crash reports
//		} else {
//			defer rec.Close() // a clean exit leaves nothing behind
//			slog.SetDefault(slog.New(rec.Handler(slog.Default().Handler())))
//			if reports, _ := rec.Pending(); len(reports) > 0 {
//				offerToSend(reports) // show, send, save, then Delete
//			}
//		}
//		run()
//	}
//
// A Report holds the panic message and stack trace, the build
// information (runtime/debug.BuildInfo), the program's version, the OS and
// architecture, when the run started and how long it ran, and the last log
// lines (Options.LogLines) from Recorder.Handler, a slog.Handler that
// keeps them on disk as they are logged. Home folder paths in a Report are
// replaced by "~", and Options.Redact can hide more. The package has no
// network code: the program decides whether a report is shown, sent,
// saved (Report.WriteTo) or deleted (Report.Delete).
//
// The runtime prints a panic value of a type with no Error or String
// method as its type and address only; Go starts a goroutine that also
// records the value as fmt's %+v prints it before the program dies.
//
// # How it works
//
// Each run has its own file, "<id>.crash", in Options.Dir: one header line
// written by Init (version, start time, build information), then whatever
// the runtime writes there when the process dies. The file is locked for
// the run's lifetime (flock on Unix; on Windows the open file itself,
// which another process cannot open without sharing), so Pending in a
// second running copy of the program leaves it alone. Log lines go to
// "<id>.log0" and "<id>.log1", which take turns holding the newest
// LogLines records, so the log tail survives a crash without being kept in
// memory. Close removes the run's files. A run that ended without Close
// and without a crash (os.Exit, a kill, a power cut) is removed by the
// next Init or Pending, and so is a ".crash-new" file, the name Init
// makes the file under on Unix before it is locked, that an Init which
// died in between left behind (once it is a minute old); a run that
// crashed stays until its Report is deleted. At most Options.MaxReports reports are kept, the newest.
//
// The runtime writes only the crashing goroutine's stack unless
// GOTRACEBACK (or runtime/debug.SetTraceback) asks for more. Build release
// binaries with -trimpath so that stack traces do not carry the build
// machine's folders. For fatal errors (a concurrent map write, a stack
// overflow, running out of memory) the runtime prints the "fatal error:
// ..." line to standard error only, before it starts copying its output
// to the crash file, so such a report starts at the stack trace (seen
// with Go 1.26).
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
//
// Tested on Linux (crashes in a child process:
// panics in goroutines, a fatal error, crash.Go). The same tests, the
// Windows file claim (CreateFile without sharing) among them, run on
// GitHub's Windows and macOS machines. They have also passed on a real
// Mac (Apple silicon, macOS 27); the Windows side has not been tried on
// a real PC. On AIX, Solaris (illumos has flock) and systems that are neither
// Unix nor Windows, Pending cannot tell a running copy's file from a
// finished one.
package crash

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/privilege"
	"git.radon.win/radon/radgo/radlib/sys/dirs"
)

// Defaults for Options fields left zero.
const (
	// DefaultLogLines is how many log records a Report keeps.
	DefaultLogLines = 100
	// DefaultMaxReports is how many crash reports are kept on disk.
	DefaultMaxReports = 10
	// DefaultMaxSize is the most of a crash's output, in bytes, that a
	// Report holds (Report.Stack); the rest is cut and Truncated set.
	DefaultMaxSize = 1 << 20
)

// Errors.
var (
	// ErrActive is returned by Init while another Recorder is active:
	// the runtime has only one crash output.
	ErrActive = errors.New("crash: a Recorder is already active")
	// ErrClosed is returned by Recorder.Pending after Close.
	ErrClosed = errors.New("crash: Recorder is closed")
)

// Options configure Init. A nil *Options means all defaults.
type Options struct {
	// Dir is the folder that holds crash files. Zero means "crash" in the
	// program's state folder: dirs.Default().App(name).StateDir(). Use
	// dirs.AppID's StateDir for a program known by a reverse domain name
	// on macOS. It is created (mode 0700) if missing.
	Dir string

	// Version is the program's version, kept in each Report.
	Version string

	// LogLines is how many of the newest log records Recorder.Handler
	// keeps for a Report. Zero means DefaultLogLines; a negative value
	// keeps none.
	LogLines int

	// LogLevel is the lowest level Recorder.Handler keeps for a Report,
	// whatever the next handler accepts. Nil means slog.LevelInfo.
	LogLevel slog.Leveler

	// MaxReports is how many crash reports Pending keeps on disk; older
	// ones are deleted. Zero or less means DefaultMaxReports.
	MaxReports int

	// MaxSize is the most of a crash's output Pending reads, in bytes.
	// Zero or less means DefaultMaxSize.
	MaxSize int

	// Redact, if set, is applied to every text in a Report (stack, panic
	// value, log lines, build information) after home folders are
	// replaced, to hide more: user names, server names, document titles.
	Redact func(string) string
}

// Recorder is the active crash capture of this process, made by Init.
// Its methods are safe for concurrent use.
type Recorder struct {
	dir      string
	id       string
	opt      Options
	f        *os.File // the run's .crash file, locked
	mu       sync.Mutex
	closed   bool
	panicked bool
	log      *ring
}

// active is the Recorder that owns the runtime's crash output, for Go.
var active atomic.Pointer[Recorder]

// initMu serializes Init and Close, so that the runtime's crash output
// and active always change together.
var initMu sync.Mutex

// header is the first line of a .crash file.
type header struct {
	Version   string    `json:"version,omitempty"`
	GoVersion string    `json:"go"`
	OS        string    `json:"os"`
	Arch      string    `json:"arch"`
	Start     time.Time `json:"start"`
	Build     string    `json:"build,omitempty"`
}

const (
	headerPrefix = "#crash-run "
	panicPrefix  = "#crash-panic "
	crashExt     = ".crash"
	newExt       = ".crash-new"
)

// Init starts crash capture for the program called name (the folder name
// in the state folder, as dirs.App takes it; it may be empty when
// Options.Dir is set). From now until Close, an unrecovered panic or a
// fatal error in any goroutine is kept for Pending on the next start.
// Init also removes the files of earlier runs that ended without a crash.
//
// Only one Recorder can be active in a process; Init returns ErrActive
// while one is. Init does not start goroutines.
//
// Inside a sys/elevate helper process Init returns an error: the helper
// runs with administrator rights and must not write to the user's
// folders (new in 0.3).
func Init(name string, opt *Options) (*Recorder, error) {
	if err := privilege.RefuseHelper("crash"); err != nil {
		return nil, err
	}
	initMu.Lock()
	defer initMu.Unlock()
	if active.Load() != nil {
		return nil, ErrActive
	}
	r, err := newRecorder(name, opt, time.Now())
	if err != nil {
		return nil, err
	}
	if err := debug.SetCrashOutput(r.f, debug.CrashOptions{}); err != nil {
		r.remove()
		return nil, fmt.Errorf("crash: %w", err)
	}
	active.Store(r)
	r.sweep()
	return r, nil
}

// newRecorder makes the run's file without touching the runtime.
func newRecorder(name string, opt *Options, start time.Time) (*Recorder, error) {
	r := &Recorder{}
	if opt != nil {
		r.opt = *opt
	}
	o := &r.opt
	if o.LogLines == 0 {
		o.LogLines = DefaultLogLines
	}
	if o.MaxReports <= 0 {
		o.MaxReports = DefaultMaxReports
	}
	if o.MaxSize <= 0 {
		o.MaxSize = DefaultMaxSize
	}
	r.dir = o.Dir
	if r.dir == "" {
		if name == "" {
			return nil, errors.New("crash: no program name and no Options.Dir")
		}
		state := dirs.Default().App(name).StateDir()
		if state == "" {
			return nil, errors.New("crash: no state folder (home folder unknown)")
		}
		r.dir = filepath.Join(state, "crash")
	}
	if _, err := dirs.Ensure(r.dir); err != nil {
		return nil, fmt.Errorf("crash: %w", err)
	}
	var b [4]byte
	rand.Read(b[:])
	r.id = start.UTC().Format("20060102T150405Z") + "-" + hex.EncodeToString(b[:])

	h := header{
		Version:   o.Version,
		GoVersion: runtime.Version(),
		OS:        runtime.GOOS,
		Arch:      runtime.GOARCH,
		Start:     start.UTC(),
	}
	if bi, ok := debug.ReadBuildInfo(); ok {
		h.Build = bi.String()
	}
	line, err := json.Marshal(h)
	if err != nil {
		return nil, fmt.Errorf("crash: %w", err)
	}
	// Where a lock is taken after the file is made (flock), the file is
	// made under another name and renamed once locked, so that Pending in
	// another process never sees it unlocked and takes it for a finished
	// run.
	path := filepath.Join(r.dir, r.id+crashExt)
	made := path
	if lockAfterOpen {
		made = filepath.Join(r.dir, r.id+newExt)
	}
	f, err := os.OpenFile(made, os.O_CREATE|os.O_EXCL|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, fmt.Errorf("crash: %w", err)
	}
	r.f = f
	if err := lockOwn(f); err != nil {
		r.remove()
		return nil, fmt.Errorf("crash: lock %s: %w", made, err)
	}
	if _, err := f.Write(append(append([]byte(headerPrefix), line...), '\n')); err != nil {
		r.remove()
		return nil, fmt.Errorf("crash: %w", err)
	}
	if made != path {
		if err := os.Rename(made, path); err != nil {
			r.remove()
			return nil, fmt.Errorf("crash: %w", err)
		}
	}
	if o.LogLines > 0 {
		r.log = &ring{base: filepath.Join(r.dir, r.id), lines: o.LogLines}
	}
	return r, nil
}

// Close stops crash capture and removes this run's files: call it when
// the program exits normally. Close is safe to call more than once.
//
// The run's files are removed even if the runtime's crash output cannot
// be reset; Close then returns that error too.
func (r *Recorder) Close() error {
	initMu.Lock()
	var err error
	if active.Load() == r {
		active.Store(nil)
		if e := debug.SetCrashOutput(nil, debug.CrashOptions{}); e != nil {
			err = fmt.Errorf("crash: %w", e)
		}
	}
	initMu.Unlock()
	return errors.Join(err, r.remove())
}

// remove closes and deletes the run's files.
func (r *Recorder) remove() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil
	}
	r.closed = true
	err := r.f.Close()
	if r.log != nil {
		r.log.close()
	}
	if e := removeRun(r.dir, r.id); err == nil {
		err = e
	}
	if err != nil {
		return fmt.Errorf("crash: %w", err)
	}
	return nil
}

// Dir returns the folder that holds the crash files.
func (r *Recorder) Dir() string { return r.dir }

// Go runs fn in a new goroutine. If fn panics, the panic value is
// recorded, formatted with %+v (an error's details, a struct's fields),
// for the active Recorder's report, and the panic goes on as before, so
// the program still crashes. With no active Recorder, Go is a plain go
// statement.
//
// Only the first value recorded is kept. If another goroutine panics at
// about the same time, the runtime may crash on that goroutine's panic
// while the value kept is the one from Go's: Report.Panic then belongs to
// a panic other than the one in Report.Stack, whose "panic:" line is
// the one the program died of.
func Go(fn func()) {
	go func() {
		defer func() {
			if v := recover(); v != nil {
				if r := active.Load(); r != nil {
					r.recordPanic(v)
				}
				panic(v)
			}
		}()
		fn()
	}()
}

// maxPanic bounds the recorded panic value, in bytes.
const maxPanic = 64 << 10

func (r *Recorder) recordPanic(v any) {
	s := fmt.Sprintf("%+v", v)
	if len(s) > maxPanic {
		s = truncUTF8(s, maxPanic) + "..."
	}
	line, _ := json.Marshal(s)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.panicked {
		return // keep the first one: it is the crash the runtime reports
	}
	r.panicked = true
	r.f.Write(append(append([]byte(panicPrefix), line...), '\n'))
}

// truncUTF8 cuts s to at most n bytes without splitting a character.
func truncUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && s[n]&0xC0 == 0x80 {
		n--
	}
	return s[:n]
}

// removeRun deletes the files of run id, ignoring those that are gone.
func removeRun(dir, id string) error {
	var first error
	for _, ext := range []string{crashExt, newExt, ".log0", ".log1"} {
		if err := removeFile(filepath.Join(dir, id+ext)); err != nil && !errors.Is(err, os.ErrNotExist) && first == nil {
			first = err
		}
	}
	return first
}
