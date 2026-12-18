package a11y

import (
	"fmt"
	"testing"

	"git.radon.win/radon/radui-go/v2/internal/winhook"
)

// TestUIAHook drives the window procedure hook with the fake UIA, for a
// borrowing and a keeping core, with the lock check re-entering during
// every call out.
func TestUIAHook(t *testing.T) {
	for _, keep := range []bool{false, true} {
		t.Run(fmt.Sprintf("keep=%v", keep), func(t *testing.T) {
			checkLive(t)
			u := newFakeUIA(keep)
			useFake(t, u)
			probe := newElement(elemKey{hwnd: 99, id: 1, role: RoleButton}, nil, nil)
			defer probe.release()
			c := installLockCheck(t, probe.ptr(uiSimple))

			const hwnd, other = 0x30, 0x31
			roots := map[uintptr]*comObject{hwnd: newRoot(elemKey{hwnd: hwnd, id: 1, role: RoleWindow}, nil)}
			root := roots[hwnd]
			var asked, destroyed []uintptr
			h := uiaHook(hookFuncs{
				root: func(w uintptr) *comObject {
					r := roots[w]
					if r != nil {
						r.addRef()
					}
					return r
				},
				asked: func(w uintptr) { asked = append(asked, w) },
				destroyed: func(w uintptr) {
					destroyed = append(destroyed, w)
					if r := roots[w]; r != nil {
						delete(roots, w)
						r.markDead()
						r.release() // on the adapter thread in slice 4
					}
				},
			})

			for k := range 100 {
				lp := lParamRoot()
				if k%2 == 1 {
					lp = 0xFFFFFFFC // OBJID_CLIENT: forwarded unfiltered, but not a UIA client
				}
				if res, ok := h(hwnd, winhook.WM_GETOBJECT, 0, lp); !ok || res != 1 {
					t.Fatalf("WM_GETOBJECT: %d %v", res, ok)
				}
			}
			if len(asked) != 50 {
				t.Errorf("asked %d times, want 50 (only for UiaRootObjectId)", len(asked))
			}
			want := int32(1)
			if keep {
				want += 100
			}
			if n := root.refs.Load(); n != want {
				t.Errorf("root has %d references after 100 WM_GETOBJECT, want %d", n, want)
			}
			// A window with no root is left to DefWindowProc.
			if _, ok := h(other, winhook.WM_GETOBJECT, 0, lParamRoot()); ok {
				t.Error("WM_GETOBJECT handled for a window with no root")
			}
			// WM_DESTROY: the owner's cleanup, then UIA's, for every
			// window, root or not; never handled.
			n := u.calls["UiaReturnRawElementProvider"]
			for _, w := range []uintptr{hwnd, other} {
				if _, ok := h(w, winhook.WM_DESTROY, 0, 0); ok {
					t.Error("WM_DESTROY reported handled")
				}
			}
			if got := u.calls["UiaReturnRawElementProvider"] - n; got != 2 || len(destroyed) != 2 {
				t.Errorf("WM_DESTROY: %d cleanup calls, %d owner calls; want 2 and 2", got, len(destroyed))
			}
			if c.calls["UiaReturnRawElementProvider"] == 0 || c.calls["Release"] == 0 {
				t.Errorf("lock check saw %v", c.calls)
			}
		})
	}
}

// TestUIAHookUnloaded: before the UIA DLL is loaded the hook neither
// answers WM_GETOBJECT nor calls UIA on WM_DESTROY.
func TestUIAHookUnloaded(t *testing.T) {
	old := outside
	outside = nil
	defer func() { outside = old }()
	called := false
	h := uiaHook(hookFuncs{
		root:      func(uintptr) *comObject { called = true; return nil },
		destroyed: func(uintptr) {},
	})
	if _, ok := h(1, winhook.WM_GETOBJECT, 0, lParamRoot()); ok || called {
		t.Errorf("WM_GETOBJECT with no UIA: handled %v, looked up %v", ok, called)
	}
	h(1, winhook.WM_DESTROY, 0, 0) // would panic on a nil outside if it called out
}

// TestUIAHookPanic: a panic in the hook or below it (review 5992,
// finding 2) is reported through callbackPanic and leaves the message to
// DefWindowProc; the root's temporary reference is still dropped, and
// UIA's WM_DESTROY cleanup still runs after the owner's panics.
func TestUIAHookPanic(t *testing.T) {
	checkLive(t)
	u := newFakeUIA(false)
	useFake(t, u)
	oldSink := callbackPanic
	t.Cleanup(func() { callbackPanic = oldSink })
	var got []any
	callbackPanic = func(v any, stack []byte) { got = append(got, v) }

	const hwnd = 0x40
	root := newRoot(elemKey{hwnd: hwnd, id: 1, role: RoleWindow}, nil)
	defer root.release()
	withRef := func(uintptr) *comObject { root.addRef(); return root }
	boom := func(uintptr) { panic("boom") }

	for _, c := range []struct {
		name string
		f    hookFuncs
		msg  uint32
		out  string // panic in the call out to UIA, by name
	}{
		{name: "root", f: hookFuncs{root: func(uintptr) *comObject { panic("boom") }}, msg: winhook.WM_GETOBJECT},
		{name: "asked", f: hookFuncs{root: withRef, asked: boom}, msg: winhook.WM_GETOBJECT},
		{name: "provide", f: hookFuncs{root: withRef}, msg: winhook.WM_GETOBJECT, out: "UiaReturnRawElementProvider"},
		{name: "destroyed", f: hookFuncs{root: withRef, destroyed: boom}, msg: winhook.WM_DESTROY},
	} {
		got = nil
		n := u.calls["UiaReturnRawElementProvider"]
		callOutHook = func(name string) {
			if name == c.out {
				panic("boom")
			}
		}
		res, ok := uiaHook(c.f)(hwnd, c.msg, 0, lParamRoot())
		callOutHook = nil
		if res != 0 || ok {
			t.Errorf("%s: hook returned %d %v after a panic, want 0 false", c.name, res, ok)
		}
		if len(got) != 1 || got[0] != "boom" {
			t.Errorf("%s: callbackPanic got %v, want one boom", c.name, got)
		}
		if r := root.refs.Load(); r != 1 {
			t.Errorf("%s: root has %d references, want 1 (the temporary one dropped)", c.name, r)
		}
		if c.msg == winhook.WM_DESTROY && u.calls["UiaReturnRawElementProvider"]-n != 1 {
			t.Errorf("%s: UIA's WM_DESTROY cleanup did not run", c.name)
		}
	}
}
