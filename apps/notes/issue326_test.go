package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// guardRecorder collects what a quitGuard logs and the exit code it
// ends the process with.
type guardRecorder struct {
	mu    sync.Mutex
	lines []string
	exit  chan int
}

func newGuardRecorder() *guardRecorder { return &guardRecorder{exit: make(chan int, 1)} }

func (r *guardRecorder) logf(format string, args ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lines = append(r.lines, fmt.Sprintf(format, args...))
}

func (r *guardRecorder) log() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Join(r.lines, "\n")
}

func (r *guardRecorder) guard(limit time.Duration, debug bool) *quitGuard {
	return newQuitGuard(limit, func(code int) { r.exit <- code }, r.logf, debug)
}

// A shutdown step that never ends (#326: on macOS Notes stayed alive
// after Quit) is named in the log and the process is ended.
func TestQuitGuardEndsAStuckStep(t *testing.T) {
	r := newGuardRecorder()
	g := r.guard(20*time.Millisecond, false)
	g.enter("saving the open note", false)
	g.enter("removing the tray icon", true) // and it hangs
	select {
	case code := <-r.exit:
		if code != 1 {
			t.Errorf("exit code %d, want 1", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a step stuck past the limit did not end the process")
	}
	if l := r.log(); !strings.Contains(l, "removing the tray icon") || !strings.Contains(l, "#326") {
		t.Errorf("log %q does not name the stuck step", l)
	}
	if strings.Contains(r.log(), "goroutines") {
		t.Errorf("goroutine dump without %s: %q", quitDebugEnv, r.log())
	}
	g.finish() // after exit was asked: nothing more happens
}

// Steps that write the user's files are waited for, however long they
// take; a shutdown that ends in time ends nothing.
func TestQuitGuardWaitsForSavesAndFinish(t *testing.T) {
	r := newGuardRecorder()
	limit := 20 * time.Millisecond
	g := r.guard(limit, false)
	g.enter("in the event loop after the window closed", true)
	g.enter("saving the open note", false)
	time.Sleep(10 * limit) // a slow disk
	g.enter("closing the folder watcher", true)
	g.finish()
	time.Sleep(10 * limit)
	select {
	case code := <-r.exit:
		t.Fatalf("exit(%d) after a shutdown that ended; log %q", code, r.log())
	default:
	}
}

// The limit is per step: a timer of a step that ended does not fire
// for the next.
func TestQuitGuardLimitIsPerStep(t *testing.T) {
	r := newGuardRecorder()
	limit := 200 * time.Millisecond
	g := r.guard(limit, false)
	for i := range 15 { // 300 ms in all, each step 20 ms
		g.enter(fmt.Sprintf("step %d", i), true)
		time.Sleep(limit / 10)
	}
	g.finish()
	time.Sleep(2 * limit)
	select {
	case code := <-r.exit:
		t.Fatalf("exit(%d), though no step overran; log %q", code, r.log())
	default:
	}
}

// With the debug variable set, each step is logged and an overrun
// dumps the goroutines, so a Mac run shows what still runs.
func TestQuitGuardDebugLog(t *testing.T) {
	r := newGuardRecorder()
	g := r.guard(20*time.Millisecond, true)
	g.enter("closing the notifier", true)
	select {
	case <-r.exit:
	case <-time.After(5 * time.Second):
		t.Fatal("no exit")
	}
	l := r.log()
	for _, want := range []string{"notes: quit: closing the notifier", "still closing the notifier", "goroutine "} {
		if !strings.Contains(l, want) {
			t.Errorf("debug log lacks %q:\n%.2000s", want, l)
		}
	}
	if n := len(stackDump(1000)); n > 1000+64 {
		t.Errorf("stackDump(1000) is %d bytes", n)
	}
}

// The guard is armed when the window is about to close, and not while
// a failed save keeps the window open.
func TestMayCloseArmsTheQuitGuard(t *testing.T) {
	a, dir := newTestApp(t, map[string]string{"a.md": "alpha\n", "sub/b.md": "beta\n"})
	closing := 0
	a.closing = func() { closing++ }
	a.open("a.md")
	if !a.mayClose() || closing != 1 {
		t.Fatalf("saved note: mayClose armed the guard %d times, want 1", closing)
	}

	closing = 0
	a.open("sub/b.md")
	a.editor.SetText("beta\nunsaved\n")
	a.edited(a.editor.Text())
	os.RemoveAll(filepath.Join(dir, "sub"))
	os.WriteFile(filepath.Join(dir, "sub"), nil, 0o644)
	if a.mayClose() {
		t.Skip("the save did not fail here")
	}
	if closing != 0 {
		t.Errorf("the save failed and the window stays open, but the guard was armed")
	}
}
