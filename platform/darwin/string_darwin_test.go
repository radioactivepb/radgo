package darwin

import "testing"

func TestLiveStringInvalidUTF8(t *testing.T) {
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
