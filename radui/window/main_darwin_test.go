//go:build darwin

package window

import (
	"os"
	"testing"

	"git.radon.win/radon/radui-go/v2/internal/testutil"
)

// AppKit only works on the main thread, but go test runs each test on its
// own goroutine. TestMain keeps the main goroutine (locked to the main
// thread by this package's init) and runs the tests elsewhere; tests that
// touch AppKit hand their body to onMain.
var mainQueue = make(chan func())

func TestMain(m *testing.M) {
	done := make(chan int)
	// Isolated from the desktop session like every package (#102).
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

// onMain runs f on the main thread and waits for it. f must report with
// t.Error and return, never t.Fatal: FailNow may only be called from the
// test's own goroutine.
func onMain(f func()) {
	done := make(chan struct{})
	mainQueue <- func() {
		defer close(done)
		f()
	}
	<-done
}
