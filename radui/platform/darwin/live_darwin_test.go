package darwin

import "testing"

func TestLiveBridge(t *testing.T) {
	if err := Load(); err != nil {
		t.Fatal(err)
	}
	pool := PoolPush()
	defer PoolPop(pool)

	if Class("NSObject") == 0 || Class("NoSuchClassXYZ") != 0 {
		t.Fatal("Class lookup")
	}
	s := String("héllo\x00wörld")
	if n := s.SendUint("length"); n != 11 {
		t.Fatalf("length = %d, want 11", n)
	}
	if got := String("radui ✓").GoString(); got != "radui ✓" {
		t.Fatalf("GoString = %q", got)
	}
	if !String("abc").SendBool("isEqualToString:", String("abc")) || String("abc").SendBool("isEqualToString:", String("abd")) {
		t.Fatal("SendBool")
	}
	num := Class("NSNumber").Send("numberWithDouble:", 2.5)
	if v := num.SendFloat("doubleValue"); v != 2.5 {
		t.Fatalf("doubleValue = %v", v)
	}
	// Struct arguments and returns through NSValue.
	r := Rect{Point{1, 2}, Size{30, 40}}
	v := Class("NSValue").Send("valueWithRect:", r)
	if got := v.SendRect("rectValue"); got != r {
		t.Fatalf("rectValue = %v, want %v", got, r)
	}
	pv := Class("NSValue").Send("valueWithPoint:", Point{7, 8})
	if got := pv.SendPoint("pointValue"); got != (Point{7, 8}) {
		t.Fatalf("pointValue = %v", got)
	}
	sv := Class("NSValue").Send("valueWithSize:", Size{9, 10})
	if got := sv.SendSize("sizeValue"); got != (Size{9, 10}) {
		t.Fatalf("sizeValue = %v", got)
	}
	if Global("NSDefaultRunLoopMode").GoString() != "kCFRunLoopDefaultMode" {
		t.Fatalf("NSDefaultRunLoopMode = %q", Global("NSDefaultRunLoopMode").GoString())
	}
	if ID(0).Send("anything") != 0 {
		t.Fatal("nil send")
	}
}
