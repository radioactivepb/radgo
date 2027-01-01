//go:build linux || windows || (darwin && arm64)

package remote

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"git.radon.win/radon/radgo/internal/restart"
)

// variable is the environment variable that makes the program a helper. It
// holds the numbers of the two pipes' ends.
const variable = "RADGO_GPU_HELPER"

const (
	helloLimit = 10 * time.Second // for the helper to start
	endLimit   = 2 * time.Second  // for it to end by itself
)

// ErrEnded is part of the error of a device whose helper has ended, or was
// ended because it hung: a driver has failed.
var ErrEnded = errors.New("the process with the graphics driver has ended")

var errChanged = errors.New("the program was changed since it was started")

// origin is the file that the app was started from.
var origin os.FileInfo

// Remember notes which file that is. It is for the start of the app.
func Remember() {
	if exe, err := os.Executable(); err == nil {
		origin = identify(exe)
	}
}

// identify describes the file that is at path now, or returns nil.
func identify(path string) os.FileInfo {
	fi, err := os.Stat(path)
	if err != nil {
		return nil
	}
	// On Windows, os.Stat notes only the path, and the first os.SameFile
	// looks which file is there. By then it may be another one.
	os.SameFile(fi, fi)
	return fi
}

// sameProgram reports whether now is the unchanged file that was describes.
func sameProgram(was, now os.FileInfo) bool {
	return os.SameFile(was, now) && was.Size() == now.Size() && was.ModTime().Equal(now.ModTime())
}

// ownProgram is program for an app that is its own helper.
func ownProgram() (path string, separate bool, err error) {
	if path, err = os.Executable(); err != nil {
		return "", false, err
	}
	// Another version of the program may not know of helpers, and would come
	// up as a second app.
	if now, err := os.Stat(path); err != nil {
		return "", false, err
	} else if origin != nil && !sameProgram(origin, now) {
		return "", false, errChanged
	}
	return path, false, nil
}

// version is what the app and the helper have to have in common. The
// program's file may be another one than the app was started from. Of a
// separate program only the first line has to be the same.
func version() string {
	i, _ := debug.ReadBuildInfo()
	return fmt.Sprintf("radgo gpu helper %d %s %s/%s %s\n%v", protocol, runtime.Version(), runtime.GOOS, runtime.GOARCH, radgo(i), i)
}

// radgo returns which version of this module a program was built with, as far
// as Go knows. In this module's own checkout, whether there are changes that
// aren't committed doesn't count: building the first program can be what
// makes one.
func radgo(i *debug.BuildInfo) string {
	if i == nil {
		return ""
	}
	for _, m := range append(i.Deps, &i.Main) {
		if m.Path != "git.radon.win/radon/radgo" {
			continue
		}
		if m.Replace != nil {
			m = m.Replace
		}
		return strings.TrimSuffix(m.Version, "+dirty")
	}
	return ""
}

// sameVersion reports whether the helper is one for this app.
func sameVersion(helper string, separate bool) bool {
	app := version()
	if separate {
		app, _, _ = strings.Cut(app, "\n")
		helper, _, _ = strings.Cut(helper, "\n")
	}
	return helper == app
}

// process is a running helper, as the app sees it.
type process struct {
	cmd      *exec.Cmd
	separate bool     // the helper isn't the app's own program
	in       *os.File // for orders
	out      *os.File // for what the helper says
	link     *link    // for memory and other things that aren't bytes
	text     *errorText
	ended    chan struct{}
	inEnd    sync.Once

	dismissed atomic.Bool // the app has ended it to start itself anew
}

// programToStart is program, which tests replace.
var programToStart = program

// start starts a helper and waits until it says that it is there.
func start(limit time.Duration) (*process, error) {
	exe, separate, err := programToStart()
	if err != nil {
		return nil, err
	}
	p := &process{separate: separate, text: &errorText{}, ended: make(chan struct{})}
	p.cmd = &exec.Cmd{
		Path: exe, Args: []string{exe, "gpu-helper"}, // for lists of processes
		Dir: filepath.Dir(exe), Stderr: p.text,
		// Whatever the app wants for itself, a helper that crashes only says
		// so.
		Env:       append(os.Environ(), "GOTRACEBACK=single"),
		WaitDelay: endLimit,
	}
	theirs, in, err := newPipe()
	if err != nil {
		return nil, err
	}
	out, theirs2, err := newPipe()
	if err != nil {
		theirs.Close()
		in.Close()
		return nil, err
	}
	p.in, p.out = in, out
	if p.link, err = prepare(p.cmd); err == nil {
		p.cmd.Env = append(p.cmd.Env, variable+"="+inherit(p.cmd, theirs, theirs2))
		if err = restart.Start(func() error { return p.link.start(p.cmd) }, p.dismiss, p.ended); err != nil {
			p.link.close()
		}
	}
	theirs.Close() // or the end of the helper isn't seen
	theirs2.Close()
	if err != nil {
		in.Close()
		out.Close()
		return nil, err
	}
	go func() {
		_ = p.cmd.Wait() // cmd.ProcessState has it
		p.link.close()
		close(p.ended)
	}()
	if err := p.hello(limit); err != nil {
		p.kill()
		p.out.Close()
		return nil, err
	}
	return p, nil
}

func (p *process) hello(limit time.Duration) error {
	until := time.Now().Add(limit)
	said := make(chan error, 1)
	go func() {
		op, body, err := readMessage(p.out, maxSaid)
		r := &Reader{b: body}
		if err != nil {
			err = fmt.Errorf("it ended at once: %s", p.how(err))
		} else if op != sayHello || !sameVersion(r.Text(), p.separate) {
			err = errChanged
			if p.separate {
				err = fmt.Errorf("%s was built with another version of radgo or of Go than the app", p.cmd.Path)
			}
		}
		said <- err
	}()
	t := time.NewTimer(limit)
	defer t.Stop()
	select {
	case err := <-said:
		if err != nil {
			return err
		}
	case <-t.C:
		return fmt.Errorf("it said nothing for %v", limit)
	}
	if err := p.link.connect(p.cmd.Process.Pid, time.Until(until)); err != nil {
		return fmt.Errorf("it didn't connect to the app: %s", p.how(err))
	}
	return nil
}

// stop tells the helper to end.
func (p *process) stop() { p.inEnd.Do(func() { p.in.Close() }) }

// kill ends the helper.
func (p *process) kill() {
	_ = p.cmd.Process.Kill() // it may have ended
	p.stop()
}

// dismiss ends the helper through no fault of the driver's.
func (p *process) dismiss() {
	p.dismissed.Store(true)
	p.kill()
}

// wait waits until the helper has ended. It may never if a driver hangs in
// the system's kernel.
func (p *process) wait(limit time.Duration) bool {
	t := time.NewTimer(limit)
	defer t.Stop()
	select {
	case <-p.ended:
		return true
	case <-t.C:
		return false
	}
}

// why returns why nothing can be read from the helper any more, which err
// is the error of.
func (p *process) why(err error) error {
	return fmt.Errorf("remote: %w: %s", ErrEnded, p.how(err))
}

// how says how the helper has ended.
func (p *process) how(err error) string {
	if !p.wait(endLimit) {
		return err.Error()
	}
	how := p.cmd.ProcessState.String()
	if s := p.text.reason(); s != "" {
		how += ": " + s
	}
	return how
}

// errorText keeps the last of what a helper writes to its standard error:
// Go says there why a program crashed.
type errorText struct {
	mu sync.Mutex
	b  []byte
}

func (t *errorText) Write(b []byte) (int, error) {
	const enough = 64 << 10
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, b...)
	if len(t.b) > 2*enough {
		t.b = append(t.b[:0], t.b[len(t.b)-enough:]...)
	}
	return len(b), nil
}

// reason returns the line that says it, or the last one.
func (t *errorText) reason() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	last := ""
	for line := range strings.Lines(string(t.b)) {
		line = strings.TrimSpace(line)
		for _, start := range []string{"panic: ", "fatal error: ", "Exception ", "SIG", "unexpected fault"} {
			if strings.HasPrefix(line, start) {
				return line
			}
		}
		if line != "" {
			last = line
		}
	}
	return last
}
