package darwin

import (
	"runtime"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
)

// TestLivePoolStaysOnItsThread runs PoolPush and PoolPop on an ordinary
// goroutine, as a11y and the window backend's helpers may, and checks
// with pthread_self that the goroutine did not change threads in between.
func TestLivePoolStaysOnItsThread(t *testing.T) {
	if err := Load(); err != nil {
		t.Fatal(err)
	}
	self := Func("pthread_self")
	if self == 0 {
		t.Fatal("pthread_self not found")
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
		pool := PoolPush()
		tid := ffi.Call(self)
		m := false
		for i := 0; i < 200 && !m; i++ {
			time.Sleep(50 * time.Microsecond)
			m = ffi.Call(self) != tid
		}
		String("in the pool").Send("length")
		PoolPop(pool)
		moved <- m
	}()
	if <-moved {
		t.Fatal("goroutine changed threads between PoolPush and PoolPop")
	}
}
