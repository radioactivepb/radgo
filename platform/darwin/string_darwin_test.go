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

// GoString keeps NUL characters, as String does, so clipboard and input
// method text is not cut at the first one (#164).
func TestLiveGoStringKeepsNUL(t *testing.T) {
	if err := Load(); err != nil {
		t.Fatal(err)
	}
	pool := PoolPush()
	defer PoolPop(pool)
	for _, want := range []string{"a\x00b", "\x00", "x\x00", "日本\x00語", "", "plain"} {
		if got := String(want).GoString(); got != want {
			t.Errorf("String(%q).GoString() = %q", want, got)
		}
	}
}
