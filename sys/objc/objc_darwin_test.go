package objc

import (
	"runtime"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/sys/ffi"
)

func TestBasics(t *testing.T) {
	if err := Load(); err != nil {
		t.Fatal(err)
	}
	pool := PoolPush()
	defer PoolPop(pool)
	s := String("héllo")
	if got := s.GoString(); got != "héllo" {
		t.Errorf("round trip %q", got)
	}
	if n := s.SendUint("length"); n != 5 {
		t.Errorf("length %d", n)
	}
	d := Data([]byte{1, 2, 3})
	if b := d.Bytes(); len(b) != 3 || b[2] != 3 {
		t.Errorf("data %v", b)
	}
	c := NewCollector()
	defer c.Free()
	c.ID().Send("addObject:", s)
	got := c.Drain()
	if len(got) != 1 || got[0].GoString() != "héllo" {
		t.Errorf("collector %v", got)
	}
	got[0].Release()
	if NoopBlock() == 0 {
		t.Error("no block")
	}
	if Func("getpid") == 0 {
		t.Error("getpid")
	}
	if err := Framework("AppKit"); err != nil || Class("NSApplication") == 0 {
		t.Errorf("AppKit: %v", err)
	}
}

func TestNoopBlockCall(t *testing.T) {
	if err := Load(); err != nil {
		t.Fatal(err)
	}
	// NSArray enumerateObjectsUsingBlock: calls the block for each
	// element; the no-op must survive being called.
	pool := PoolPush()
	defer PoolPop(pool)
	arr := Class("NSArray").Send("arrayWithObject:", String("x"))
	arr.Send("enumerateObjectsUsingBlock:", NoopBlock())
}

func TestStringInvalidUTF8(t *testing.T) {
	if err := Load(); err != nil {
		t.Fatal(err)
	}
	pool := PoolPush()
	defer PoolPop(pool)
	s := String("a\xffb\xc3")
	if s == 0 {
		t.Fatal("String of invalid UTF-8 returned nil")
	}
	if got := s.GoString(); got != "a�b�" {
		t.Fatalf("String(invalid) = %q", got)
	}
}

func TestNamesWithNUL(t *testing.T) {
	if err := Load(); err != nil {
		t.Fatal(err)
	}
	if c := Class("NSObject\x00Junk"); c != 0 {
		t.Errorf("Class with NUL = %#x, want 0", c)
	}
	if Func("getpid\x00x") != 0 {
		t.Error("Func with NUL found getpid")
	}
	defer func() {
		if recover() == nil {
			t.Error("Sel with NUL did not panic")
		}
	}()
	Sel("release\x00junk")
}

func TestPoolStaysOnItsThread(t *testing.T) {
	// A goroutine that sleeps is usually resumed on another thread when
	// other goroutines keep the scheduler busy. Between PoolPush and
	// PoolPop it must not be: the pool belongs to the pushing thread.
	if err := Load(); err != nil {
		t.Fatal(err)
	}
	self := Func("pthread_self")
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for range runtime.GOMAXPROCS(0) {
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
