package darwin

import (
	"runtime"
	"sync"
	"syscall"
	"testing"
	"time"
)

// block sleeps in a system call. Go keeps the goroutine on its thread
// during the call, but the thread gives up its P after about 20 us, and
// with every P busy the goroutine is then queued for any thread: an
// unlocked goroutine usually comes back on another one.
func block() {
	ts := syscall.NsecToTimespec(int64(200 * time.Microsecond))
	syscall.Nanosleep(&ts, nil)
}

// TestLockedPushPinsThread checks that a goroutine stays on one thread
// from lockedPush to lockedPop, which is what an autorelease pool needs.
// See block for why an unlocked goroutine would move.
func TestLockedPushPinsThread(t *testing.T) {
	if runtime.GOMAXPROCS(0) < 2 {
		t.Skip("needs GOMAXPROCS >= 2 for the goroutine to have another thread to move to")
	}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for range 2 * runtime.GOMAXPROCS(0) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					runtime.Gosched()
				}
			}
		}()
	}
	defer func() { close(stop); wg.Wait() }()
	moved := make(chan bool)
	go func() {
		tid := 0
		p := lockedPush(func() uintptr { tid = syscall.Gettid(); return 1 })
		m := false
		for i := 0; i < 200 && !m; i++ {
			block()
			m = syscall.Gettid() != tid
		}
		lockedPop(func(uintptr) {}, p)
		moved <- m
	}()
	if <-moved {
		t.Fatal("goroutine changed threads between lockedPush and lockedPop")
	}
}

// TestLockedPushPopUnlock checks that the lock is undone after a pop and
// after a push or pop that panics: the goroutine can move to another
// thread again.
func TestLockedPushPopUnlock(t *testing.T) {
	if runtime.GOMAXPROCS(0) < 2 {
		t.Skip("needs GOMAXPROCS >= 2")
	}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for range 2 * runtime.GOMAXPROCS(0) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					runtime.Gosched()
				}
			}
		}()
	}
	defer func() { close(stop); wg.Wait() }()
	canMove := func(setup func()) bool {
		res := make(chan bool)
		go func() {
			setup()
			tid := syscall.Gettid()
			m := false
			for i := 0; i < 200 && !m; i++ {
				block()
				m = syscall.Gettid() != tid
			}
			res <- m
		}()
		return <-res
	}
	try := func(f func()) {
		defer func() { _ = recover() }()
		f()
	}
	for name, setup := range map[string]func(){
		"push, pop": func() { lockedPop(func(uintptr) {}, lockedPush(func() uintptr { return 1 })) },
		"push panics": func() {
			try(func() { lockedPush(func() uintptr { panic("push") }) })
		},
		"pop panics": func() {
			p := lockedPush(func() uintptr { return 1 })
			try(func() { lockedPop(func(uintptr) { panic("pop") }, p) })
		},
	} {
		if !canMove(setup) {
			t.Errorf("%s: goroutine still locked to its thread", name)
		}
	}
}
