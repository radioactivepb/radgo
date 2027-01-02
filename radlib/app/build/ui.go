package build

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

// errCanceled marks a step stopped because the build was cancelled
// (another step failed, or an interrupt), not a failure of its own.
var errCanceled = errors.New("build: canceled")

// maxLog is how much of a step's output is kept for showing when it
// fails: the last 4 MiB.
const maxLog = 4 << 20

// runStep runs one step, consulting and updating the cache, and
// reports it to the UI. It returns an error wrapping errCanceled when
// the step stopped because ctx was cancelled.
func (b *Builder) runStep(ctx context.Context, s *Step, u *ui) error {
	if s.action == nil {
		return nil
	}
	cacheable := s.cacheable()
	if cacheable && !b.force {
		key, err := b.cacheKey(s)
		if err != nil {
			return err
		}
		if b.upToDate(s, key) {
			u.skip(s.name)
			return nil
		}
	}
	if cacheable {
		// Until the step succeeds its outputs are not to be trusted.
		if err := os.Remove(b.keyFile(s)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	u.begin(s.name)
	b.active.Add(1)
	var out, errw io.Writer
	var log *tailBuffer
	var lines []*lineWriter
	if b.verbose {
		lo := &lineWriter{b: b, w: b.stdout, prefix: s.name + " | "}
		le := &lineWriter{b: b, w: b.stderr, prefix: s.name + " | "}
		out, errw, lines = lo, le, []*lineWriter{lo, le}
	} else {
		log = &tailBuffer{}
		out, errw = log, log
	}
	start := time.Now()
	err := s.action(ctx, &Run{b: b, step: s, Stdout: out, Stderr: errw})
	for _, l := range lines {
		l.flush()
	}
	b.active.Add(-1)
	if err == nil && cacheable {
		// The key is taken after the run, so a step that rewrites its
		// own inputs (go generate) is not rerun next time.
		var key string
		if key, err = b.cacheKey(s); err == nil {
			err = b.storeKey(s, key)
		}
	}
	if err != nil && ctx.Err() != nil {
		u.end(s.name, stepCanceled, time.Since(start), nil, nil)
		return fmt.Errorf("%w: %w", errCanceled, err)
	}
	var logBytes []byte
	if log != nil {
		logBytes = log.Bytes()
	}
	if err != nil {
		u.end(s.name, stepFailed, time.Since(start), logBytes, err)
		return err
	}
	u.end(s.name, stepOK, time.Since(start), nil, nil)
	return nil
}

// tailBuffer keeps the last maxLog bytes written to it.
type tailBuffer struct {
	mu      sync.Mutex
	buf     []byte
	dropped bool
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > 2*maxLog {
		t.buf = append(t.buf[:0], t.buf[len(t.buf)-maxLog:]...)
		t.dropped = true
	}
	return len(p), nil
}

// Bytes returns the kept output.
func (t *tailBuffer) Bytes() []byte {
	t.mu.Lock()
	defer t.mu.Unlock()
	b := t.buf
	if len(b) > maxLog {
		b = b[len(b)-maxLog:]
	}
	if t.dropped || len(b) < len(t.buf) {
		return append([]byte("[earlier output dropped]\n"), b...)
	}
	return append([]byte(nil), b...)
}

type stepStatus int

const (
	stepOK stepStatus = iota
	stepFailed
	stepCanceled
)

// ui reports progress on stderr. On a terminal (not Windows, TERM not
// "dumb") it keeps one live line per running step below the finished
// ones; otherwise it prints a line as each step ends. With -v it prints
// a line as each step starts too, and the steps' output streams by.
type ui struct {
	b       *Builder
	live    bool
	start   time.Time
	running []runningStep
	drawn   int // live lines on screen now
	done    []timing
	skipped int
	stop    chan struct{}
	stopped chan struct{}
}

type runningStep struct {
	name  string
	start time.Time
}

type timing struct {
	name string
	d    time.Duration
}

func (b *Builder) newUI() *ui {
	u := &ui{b: b, start: time.Now()}
	u.live = !b.verbose && isTerminal(b.stderr) && runtime.GOOS != "windows" && os.Getenv("TERM") != "dumb"
	if u.live {
		u.stop, u.stopped = make(chan struct{}), make(chan struct{})
		go u.tick()
	}
	return u
}

func isTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

// tick redraws the live lines so their times advance.
func (u *ui) tick() {
	defer close(u.stopped)
	t := time.NewTicker(200 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-u.stop:
			return
		case <-t.C:
			u.print("")
		}
	}
}

// printOut writes text to the builder's stdout, keeping the live lines
// on stderr below it.
func (u *ui) printOut(text string) {
	b := u.b
	b.outMu.Lock()
	if u.drawn > 0 {
		fmt.Fprintf(b.stderr, "\x1b[%dA\x1b[J", u.drawn)
		u.drawn = 0
	}
	b.write(b.stdout, []byte(text))
	b.outMu.Unlock()
	if u.live {
		u.print("")
	}
}

// print writes permanent text (may be empty) above the live lines and
// redraws them, all under the builder's output lock.
func (u *ui) print(text string) {
	b := u.b
	b.outMu.Lock()
	defer b.outMu.Unlock()
	var sb strings.Builder
	if u.drawn > 0 {
		fmt.Fprintf(&sb, "\x1b[%dA\x1b[J", u.drawn)
		u.drawn = 0
	}
	sb.WriteString(text)
	if u.live && !b.holding {
		now := time.Now()
		for _, r := range u.running {
			fmt.Fprintf(&sb, "  ▸ %s %s\n", r.name, round(now.Sub(r.start)))
			u.drawn++
		}
	}
	b.write(b.stderr, []byte(sb.String()))
}

func round(d time.Duration) string {
	if d < 10*time.Second {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	return d.Round(time.Second).String()
}

func (u *ui) begin(name string) {
	u.b.outMu.Lock()
	u.running = append(u.running, runningStep{name: name, start: time.Now()})
	u.b.outMu.Unlock()
	if u.b.verbose {
		u.print("• " + name + "\n")
	} else if u.live {
		u.print("")
	}
}

func (u *ui) skip(name string) {
	u.b.outMu.Lock()
	u.skipped++
	u.b.outMu.Unlock()
	u.print("✓ " + name + " (up to date)\n")
}

// end reports a finished step: a line with its time, and for a failure
// its error and the output it wrote.
func (u *ui) end(name string, st stepStatus, d time.Duration, log []byte, err error) {
	u.b.outMu.Lock()
	for i, r := range u.running {
		if r.name == name {
			u.running = append(u.running[:i], u.running[i+1:]...)
			break
		}
	}
	if st == stepOK {
		u.done = append(u.done, timing{name, d})
	}
	u.b.outMu.Unlock()
	var sb strings.Builder
	switch st {
	case stepOK:
		fmt.Fprintf(&sb, "✓ %s %s\n", name, round(d))
	case stepCanceled:
		fmt.Fprintf(&sb, "- %s canceled after %s\n", name, round(d))
	case stepFailed:
		fmt.Fprintf(&sb, "✗ %s failed after %s\n", name, round(d))
		if len(log) > 0 {
			sb.Write(log)
			if !bytes.HasSuffix(log, []byte("\n")) {
				sb.WriteByte('\n')
			}
		}
	}
	u.print(sb.String())
}

// finish stops the live lines and prints a summary: the number of
// steps, the total time and the slowest steps.
func (u *ui) finish(failures int) {
	if u.live {
		close(u.stop)
		<-u.stopped
	}
	u.b.outMu.Lock()
	done := append([]timing(nil), u.done...)
	skipped := u.skipped
	u.b.outMu.Unlock()
	if len(done) == 0 && skipped == 0 && failures == 0 {
		u.print("")
		return
	}
	sort.SliceStable(done, func(i, j int) bool { return done[i].d > done[j].d })
	var sb strings.Builder
	fmt.Fprintf(&sb, "build: %d ran", len(done))
	if skipped > 0 {
		fmt.Fprintf(&sb, ", %d up to date", skipped)
	}
	if failures > 0 {
		fmt.Fprintf(&sb, ", %d failed", failures)
	}
	fmt.Fprintf(&sb, " in %s", round(time.Since(u.start)))
	if len(done) > 1 {
		sb.WriteString("; slowest:")
		for i, t := range done[:min(3, len(done))] {
			if i > 0 {
				sb.WriteByte(',')
			}
			fmt.Fprintf(&sb, " %s %s", t.name, round(t.d))
		}
	}
	sb.WriteByte('\n')
	u.print(sb.String())
}

// lineWriter writes whole lines, so parallel steps' output does not
// interleave mid-line, and prefixes them while several steps run.
type lineWriter struct {
	b      *Builder
	w      io.Writer
	prefix string
	mu     sync.Mutex
	buf    []byte
}

func (l *lineWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.buf = append(l.buf, p...)
	if i := bytes.LastIndexByte(l.buf, '\n'); i >= 0 {
		l.emit(l.buf[:i+1])
		l.buf = append(l.buf[:0], l.buf[i+1:]...)
	}
	return len(p), nil
}

func (l *lineWriter) flush() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.buf) > 0 {
		l.emit(append(l.buf, '\n'))
		l.buf = l.buf[:0]
	}
}

func (l *lineWriter) emit(lines []byte) {
	prefix := ""
	if l.b.active.Load() > 1 {
		prefix = l.prefix
	}
	var out []byte
	for len(lines) > 0 {
		i := bytes.IndexByte(lines, '\n')
		out = append(out, prefix...)
		out = append(out, lines[:i+1]...)
		lines = lines[i+1:]
	}
	l.b.outMu.Lock()
	l.b.write(l.w, out)
	l.b.outMu.Unlock()
}
