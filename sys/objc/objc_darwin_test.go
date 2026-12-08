package objc

import "testing"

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
