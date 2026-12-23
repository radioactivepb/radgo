//go:build darwin

package widget

import (
	"fmt"
	"os"
	"runtime/debug"
	"testing"

	"git.radon.win/radon/radgo/radui/internal/testutil"
)

var mainQueue = make(chan func())

// TestMain is as on the other systems (main_other_test.go), but keeps
// the main goroutine, which window's init locks to the main thread, for
// the functions given to onMain: AppKit works on no other thread.
func TestMain(m *testing.M) {
	done := make(chan int)
	go func() { done <- testutil.IsolatedRun(m) }()
	for {
		select {
		case f := <-mainQueue:
			f()
		case code := <-done:
			os.Exit(code)
		}
	}
}

// onMain runs f on the main thread and waits for it. f gets a t whose
// Fatal and Skip end f and then the test: those of t itself may only be
// called from the test's own goroutine.
func onMain(t *testing.T, f func(t testing.TB)) {
	t.Helper()
	ended := false
	done := make(chan any)
	mainQueue <- func() {
		defer func() {
			p := recover()
			if _, ok := p.(endOfTest); ok {
				ended, p = true, nil
			}
			if p != nil {
				p = fmt.Sprintf("%v\n\non the main thread:\n%s", p, debug.Stack())
			}
			done <- p
		}()
		f(mainTB{t})
	}
	if p := <-done; p != nil {
		panic(p)
	}
	if ended {
		if t.Failed() {
			t.FailNow()
		}
		t.SkipNow()
	}
}

type endOfTest struct{}

// mainTB is the t of a function on the main thread.
type mainTB struct{ testing.TB }

func (t mainTB) FailNow() { t.TB.Fail(); panic(endOfTest{}) }
func (t mainTB) SkipNow() { panic(endOfTest{}) }

func (t mainTB) Fatal(args ...any) {
	t.TB.Helper()
	t.TB.Error(args...)
	t.FailNow()
}

func (t mainTB) Fatalf(format string, args ...any) {
	t.TB.Helper()
	t.TB.Errorf(format, args...)
	t.FailNow()
}

func (t mainTB) Skip(args ...any) {
	t.TB.Helper()
	t.TB.Log(args...)
	t.SkipNow()
}

func (t mainTB) Skipf(format string, args ...any) {
	t.TB.Helper()
	t.TB.Logf(format, args...)
	t.SkipNow()
}

// TestOnMain: Skip, which works as Fatal does, ends a function on the
// main thread and its test, and leaves the main thread running.
func TestOnMain(t *testing.T) {
	after := false
	t.Run("skip", func(t *testing.T) {
		defer func() {
			if !t.Skipped() {
				t.Error("not skipped")
			}
		}()
		onMain(t, func(t testing.TB) { t.Skip("as it should"); after = true })
		after = true
	})
	ran := false
	onMain(t, func(testing.TB) { ran = true })
	if after || !ran {
		t.Errorf("went on after Skip: %v; the main thread still runs: %v", after, ran)
	}
}
