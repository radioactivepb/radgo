package objc

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"git.radon.win/radon/radgo/radlib/sys/ffi"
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
	pool := PoolPush()
	defer PoolPop(pool)
	if s := String("x"); !s.RespondsTo("length") || s.RespondsTo("length\x00junk") {
		t.Error("RespondsTo: want true for length, false (no panic) with a NUL")
	}
	defer func() {
		if recover() == nil {
			t.Error("Sel with NUL did not panic")
		}
	}()
	Sel("release\x00junk")
}

func TestPoolStaysOnItsThread(t *testing.T) {
	// Between PoolPush and PoolPop the goroutine must stay on the thread
	// that pushed the pool. To force a move if it were not locked there,
	// the test parks it and then takes its thread away: goroutines lock
	// themselves to whatever thread they start on until one finds itself
	// on the pool's thread and holds it, blocked. A woken goroutine that is
	// not locked then has to run on another thread. With PoolPush's lock
	// nothing else can start on that thread, the capture never succeeds
	// (the test waits out its time limit), and the goroutine must wake on
	// its own thread.
	//
	// Without the lock this is deterministic only once the capture
	// succeeds; if no capturing goroutine reaches the free thread within
	// the time limit the test cannot tell, and says so in its log.
	if err := Load(); err != nil {
		t.Fatal(err)
	}
	self := Func("pthread_self")
	tids := make(chan uintptr)
	resume := make(chan struct{})
	go func() {
		pool := PoolPush()
		tids <- ffi.Call(self)
		<-resume
		tid := ffi.Call(self)
		String("in the pool").Send("length")
		PoolPop(pool)
		tids <- tid
	}()
	tid0 := <-tids

	release := make(chan struct{})
	defer close(release)
	captured := false
	for deadline := time.Now().Add(testutil.Scale(time.Second)); !captured && time.Now().Before(deadline); {
		const batch = 32
		hit := make(chan bool, batch)
		for range batch {
			go func() {
				runtime.LockOSThread()
				defer runtime.UnlockOSThread()
				if ffi.Call(self) != tid0 {
					hit <- false
					return
				}
				hit <- true
				<-release // hold the pool's thread, blocked
			}()
		}
		for range batch {
			if <-hit {
				captured = true
			}
		}
	}
	close(resume)
	if tid := <-tids; tid != tid0 {
		t.Fatalf("goroutine changed threads between PoolPush and PoolPop (%#x, then %#x)", tid0, tid)
	}
	if captured {
		t.Error("another goroutine started on the pool's thread while the pool was open")
	} else {
		t.Log("the pool's thread stayed reserved (expected with the lock)")
	}
}

// Printing an ID, of whatever class or none, prints its address and sends
// it no message.
func TestFormat(t *testing.T) {
	for _, f := range []string{"%v", "%d", "%#v", "%#x", "%08x"} {
		// Not an object: a message to it would crash.
		got, want := fmt.Sprintf(f, ID(8)), fmt.Sprintf(f, uintptr(8))
		if got != want {
			t.Errorf("%s: %q, want %q", f, got, want)
		}
	}
	if got := fmt.Sprintf("%#v", struct{ A ID }{8}); !strings.Contains(got, "A:0x8") {
		t.Errorf("in a struct: %q", got)
	}
}
