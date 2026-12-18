package winhook

import (
	"sync"
	"testing"
)

func TestNoHook(t *testing.T) {
	if r, ok := Call(1, WM_GETOBJECT, 0, 0); r != 0 || ok {
		t.Fatalf("Call with no hook = %d, %v; want 0, false", r, ok)
	}
}

func TestSetCallRemove(t *testing.T) {
	type args struct {
		hwnd   uintptr
		msg    uint32
		wp, lp uintptr
	}
	var got []args
	remove := Set(func(hwnd uintptr, msg uint32, wp, lp uintptr) (uintptr, bool) {
		got = append(got, args{hwnd, msg, wp, lp})
		return 42, msg == WM_GETOBJECT
	})
	defer remove()

	// lParam is passed on unfiltered and unchanged, including the
	// sign-extended UiaRootObjectId (-25) and a value with junk in the
	// upper half on 64-bit.
	root := uintptr(^uint32(24)) // int32(lp) == -25
	if r, ok := Call(7, WM_GETOBJECT, 3, root); r != 42 || !ok {
		t.Fatalf("Call(WM_GETOBJECT) = %d, %v; want 42, true", r, ok)
	}
	if r, ok := Call(7, WM_DESTROY, 0, 0); r != 42 || ok {
		t.Fatalf("Call(WM_DESTROY) = %d, %v; want 42, false", r, ok)
	}
	want := []args{{7, WM_GETOBJECT, 3, root}, {7, WM_DESTROY, 0, 0}}
	if len(got) != len(want) {
		t.Fatalf("hook saw %v; want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("call %d: hook saw %+v; want %+v", i, got[i], want[i])
		}
	}

	remove()
	remove() // a second remove is harmless
	if _, ok := Call(7, WM_GETOBJECT, 0, 0); ok {
		t.Fatal("hook still called after remove")
	}
	if len(got) != 2 {
		t.Fatalf("removed hook was called: %v", got)
	}
}

func TestReplace(t *testing.T) {
	removeA := Set(func(uintptr, uint32, uintptr, uintptr) (uintptr, bool) { return 1, true })
	removeB := Set(func(uintptr, uint32, uintptr, uintptr) (uintptr, bool) { return 2, true })
	defer removeB()
	if r, _ := Call(0, WM_GETOBJECT, 0, 0); r != 2 {
		t.Fatalf("after second Set, Call = %d; want 2", r)
	}
	// The stale remove must not take away the hook that replaced it.
	removeA()
	if r, ok := Call(0, WM_GETOBJECT, 0, 0); r != 2 || !ok {
		t.Fatalf("after stale remove, Call = %d, %v; want 2, true", r, ok)
	}
	removeB()
	if _, ok := Call(0, WM_GETOBJECT, 0, 0); ok {
		t.Fatal("hook still called after its remove")
	}
}

func TestSetNil(t *testing.T) {
	Set(func(uintptr, uint32, uintptr, uintptr) (uintptr, bool) { return 1, true })
	remove := Set(nil)
	remove()
	if _, ok := Call(0, WM_GETOBJECT, 0, 0); ok {
		t.Fatal("Set(nil) left a hook installed")
	}
}

// TestConcurrent runs Call on several goroutines, as the UI threads of
// several Apps would, while hooks are set and removed (run with -race).
func TestConcurrent(t *testing.T) {
	var wg sync.WaitGroup
	stop := make(chan struct{})
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				if r, ok := Call(1, WM_GETOBJECT, 0, 0); ok && r != 5 {
					t.Errorf("Call = %d, true; want 5", r)
					return
				}
			}
		}()
	}
	for i := 0; i < 1000; i++ {
		remove := Set(func(uintptr, uint32, uintptr, uintptr) (uintptr, bool) { return 5, true })
		remove()
	}
	close(stop)
	wg.Wait()
}
