//go:build darwin

package dock

import (
	"os"
	"testing"

	"git.radon.win/radon/radgo/radui/internal/testutil"
)

var mainQueue = make(chan func())

// TestMain is as on the other systems (main_test.go), but keeps the
// main goroutine, which window's init locks to the main thread, for the
// functions given to onMain: AppKit works on no other thread.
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

// onMain runs f on the main thread and waits for it. f reports with
// t.Error and returns, never t.Fatal: FailNow may only be called from
// the test's own goroutine.
func onMain(f func()) {
	done := make(chan struct{})
	mainQueue <- func() {
		defer close(done)
		f()
	}
	<-done
}
