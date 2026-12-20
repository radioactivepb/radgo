//go:build windows

package window

import (
	"sync"
	"testing"

	"git.radon.win/radon/radlib-go/v2/sys/win32"
)

type fakeHandler struct{ n int }

func (fakeHandler) handle(win32.HWND, uint32, uintptr, uintptr) (uintptr, bool) { return 0, false }

// Radui-go issue #178: the handler of a window being created was one
// package variable, so two UI threads creating windows at once could
// hand each other's window the wrong handler, or none. Each creation
// now has its own token, which WM_NCCREATE reads back from
// CREATESTRUCT.lpCreateParams.
func TestCreatingPerWindow(t *testing.T) {
	var wg sync.WaitGroup
	for i := 1; i <= 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			want := fakeHandler{i}
			for range 200 {
				var got msgHandler
				createWindow(want, func(tok uintptr) (win32.HWND, error) {
					got = creatingFor(tok)
					return 0, nil
				})
				if got != want {
					t.Errorf("creation %d got handler %v", i, got)
					return
				}
			}
		}(i)
	}
	wg.Wait()
	if creatingFor(0) != nil {
		t.Error("token 0 has a handler")
	}
}

// Radui-go issue #178: two Apps creating windows at once, each on its
// own UI thread, each get their own window. It needs a desktop session.
func TestWindowsTwoAppsCreate(t *testing.T) {
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			a := NewApp()
			if err := a.Err(); err != nil {
				t.Log(err)
				return
			}
			defer a.Close()
			for range 5 {
				w, err := a.NewWindow(Options{Width: 120, Height: 80})
				if err != nil {
					t.Log(err)
					return
				}
				h := w.be.(winWin)
				var mh any
				h.call(func() { mh, _ = hwndTable.Load(h.ww.hwnd) })
				if mh != h.ww {
					t.Errorf("window's handler is %v, want its own", mh)
				}
				w.Close()
			}
		}()
	}
	wg.Wait()
}
