package mainloop

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"testing"
	"time"
)

// loop runs a Loop on a goroutine that stands for the main thread.
func loop(t *testing.T) (l *Loop, stop func()) {
	t.Helper()
	woken := make(chan struct{}, 1)
	wake := func() {
		select {
		case woken <- struct{}{}:
		default:
		}
	}
	l = Open(wake, func(run func()) { run() })
	quit, gone := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(gone)
		for {
			select {
			case <-woken:
				l.Run()
			case <-quit:
				l.Close()
				return
			}
		}
	}()
	var once sync.Once
	stop = func() { once.Do(func() { close(quit); <-gone }) }
	t.Cleanup(stop)
	return l, stop
}

func TestDoRunsEverything(t *testing.T) {
	l, _ := loop(t)
	n := 0 // only touched on the loop's goroutine, which -race checks
	var wg sync.WaitGroup
	for range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 20 {
				if err := l.Do(context.Background(), func() { n++ }); err != nil {
					t.Error(err)
				}
			}
		}()
	}
	wg.Wait()
	var got int
	if err := l.Do(context.Background(), func() { got = n }); err != nil || got != 1000 {
		t.Fatalf("ran %d, err %v; want 1000", got, err)
	}
}

func TestDoCancelled(t *testing.T) {
	l := Open(func() {}, nil) // nobody calls Run
	defer l.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	ran := false
	if err := l.Do(ctx, func() { ran = true }); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err %v, want the context's", err)
	}
	if l.Run(); ran {
		t.Fatal("a cancelled function ran")
	}
	if err := l.Do(ctx, func() { ran = true }); !errors.Is(err, context.DeadlineExceeded) || len(l.queue) != 0 {
		t.Fatalf("err %v with %d queued; want the context's and none", err, len(l.queue))
	}
}

// A function that has started is waited for, even when ctx ends or the
// loop closes while it runs.
func TestDoStartedIsWaitedFor(t *testing.T) {
	l, stop := loop(t)
	ctx, cancel := context.WithCancel(context.Background())
	finished := false
	err := l.Do(ctx, func() {
		cancel()
		go stop()
		time.Sleep(10 * time.Millisecond)
		finished = true
	})
	if err != nil || !finished {
		t.Fatalf("err %v, finished %v; want nil and true", err, finished)
	}
}

func TestClose(t *testing.T) {
	l := Open(func() {}, nil)
	if Current() != l {
		t.Fatal("Current is not the loop just opened")
	}
	got := make(chan error)
	go func() { got <- l.Do(context.Background(), func() { t.Error("ran") }) }()
	for {
		l.mu.Lock()
		n := len(l.queue)
		l.mu.Unlock()
		if n == 1 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	l.Close()
	l.Close()
	if err := <-got; !errors.Is(err, ErrClosed) {
		t.Fatalf("err %v, want ErrClosed", err)
	}
	if err := l.Do(context.Background(), func() {}); !errors.Is(err, ErrClosed) {
		t.Fatalf("after Close: err %v, want ErrClosed", err)
	}
	if Current() != nil {
		t.Fatal("Current is a closed loop")
	}
	<-l.Done()

	// Closing an older loop leaves the newer one current.
	a, b := Open(func() {}, nil), Open(func() {}, nil)
	a.Close()
	if Current() != b {
		t.Fatal("closing the older loop took the newer one down")
	}
	b.Close()
}

func TestModalAndOrder(t *testing.T) {
	var log []string
	l := Open(func() {}, func(run func()) { log = append(log, "in"); run(); log = append(log, "out") })
	defer l.Close()
	var wg sync.WaitGroup
	add := func(modal bool, s string) {
		wg.Add(1)
		n := len(l.queue)
		go func() {
			defer wg.Done()
			f := l.Do
			if modal {
				f = l.DoModal
			}
			if err := f(context.Background(), func() { log = append(log, s) }); err != nil {
				t.Error(err)
			}
		}()
		for {
			l.mu.Lock()
			m := len(l.queue)
			l.mu.Unlock()
			if m > n {
				return
			}
			time.Sleep(time.Millisecond)
		}
	}
	add(false, "a")
	add(true, "b")
	add(false, "c")
	l.Run()
	wg.Wait()
	want := []string{"a", "in", "b", "out", "c"}
	if len(log) != len(want) {
		t.Fatalf("log %v, want %v", log, want)
	}
	for i := range want {
		if log[i] != want[i] {
			t.Fatalf("log %v, want %v", log, want)
		}
	}
}

func TestPending(t *testing.T) {
	l := Open(func() {}, nil)
	defer l.Close()
	if l.Pending() {
		t.Fatal("pending with nothing queued")
	}
	done := make(chan error, 1)
	go func() { done <- l.Do(context.Background(), func() {}) }()
	for !l.Pending() {
		runtime.Gosched()
	}
	l.Run()
	if err := <-done; err != nil || l.Pending() {
		t.Fatalf("after Run: err %v, pending %v", err, l.Pending())
	}
}

func TestHold(t *testing.T) {
	l := Open(func() {}, nil)
	defer l.Close()
	if l.Held(1) {
		t.Fatal("held at first")
	}
	a, b := l.Hold(1), l.Hold(1)
	if !l.Held(1) || l.Held(2) {
		t.Fatal("Hold(1) holds the wrong window")
	}
	a()
	if !l.Held(1) {
		t.Fatal("released with one hold left")
	}
	b()
	if l.Held(1) {
		t.Fatal("still held")
	}
}
