package a11y

import (
	"context"
	"fmt"
	"slices"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	rgfx "git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/a11ypopup"
	"git.radon.win/radon/radgo/radui/window"
)

// TestWinUIAPopupE2E serves a menu in a real popup window (radgo #36)
// and walks it with a real UIA client: the popup window is the menu,
// with its items under it, and the window's own children leave it out.
// It runs only with RADUI_E2E=1, like TestUIAAdapterE2E.
func TestWinUIAPopupE2E(t *testing.T) {
	needA0(t)
	app := window.NewApp()
	if app.Err() != nil {
		t.Fatal(app.Err())
	}
	defer app.Close()
	w, err := app.NewWindow(window.Options{Title: "radui UIA popup E2E", Width: 400, Height: 200})
	if err != nil {
		t.Fatal(err)
	}
	w.Framebuffer().Clear(gfx.RGB(250, 250, 250))
	w.Present()
	p, err := w.NewPopup(window.PopupOptions{Anchor: rgfx.Rect{X: 50, Y: 150, W: 60, H: 20}, Width: 120, Height: 80, Margin: 4})
	if err != nil {
		t.Skipf("no popups: %v", err)
	}
	defer p.Close()
	for range app.PollTimeout(50 * time.Millisecond) {
	}
	p.Framebuffer().Clear(gfx.RGB(230, 230, 250))
	p.Present()
	for range app.PollTimeout(100 * time.Millisecond) {
	}
	hwnd, ph := w.Native(), p.Native()
	px, py := p.Position()
	m := float64(p.Margin())

	ad, err := Open(context.Background(), &Options{Native: func(uint32) uintptr { return hwnd }})
	if err != nil {
		t.Fatal(err)
	}
	defer ad.Close()
	a11ypopup.Set(ad, 1, []a11ypopup.Popup{{Node: 20, Native: ph, X: float64(px), Y: float64(py)}})
	mx, my := float64(px)+m, float64(py)+m
	ad.Update(1, &Tree{Root: 1, Focus: 21, Nodes: map[uint64]*Node{
		1:  {ID: 1, Role: RoleWindow, Name: "radui UIA popup E2E", States: Active, Bounds: rgfx.Rect{W: 400, H: 200}, Children: []uint64{2, 20}},
		2:  {ID: 2, Role: RoleButton, Name: "E2E OK", Actions: []Action{Click}, Bounds: rgfx.Rect{X: 20, Y: 20, W: 100, H: 30}},
		20: {ID: 20, Role: RoleMenu, Name: "E2E menu", Bounds: rgfx.Rect{X: mx, Y: my, W: 120, H: 80}, Children: []uint64{21, 22}},
		21: {ID: 21, Role: RoleMenuItem, Name: "E2E Cut", States: Focusable | Focused, Actions: []Action{Click}, Bounds: rgfx.Rect{X: mx, Y: my, W: 120, H: 40}},
		22: {ID: 22, Role: RoleMenuItem, Name: "E2E Copy", States: Focusable, Actions: []Action{Click}, Bounds: rgfx.Rect{X: mx, Y: my + 40, W: 120, H: 40}},
	}})

	type result struct {
		popup, items, window []string
		err                  string
	}
	done := make(chan result, 1)
	var tid atomic.Uint32
	onMTAThread(&tid, func() {
		var res result
		defer func() { done <- res }()
		out := testMem.alloc(ptrSize)
		r, _, _ := procA0CoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidCUIAutomation)), 0, clsctxInprocServer,
			uintptr(unsafe.Pointer(&iidIUIAutomation)), out)
		auto := readWord(out)
		if hresult(uint32(r)) != sOK {
			res.err = fmt.Sprintf("CoCreateInstance: %#x", r)
			return
		}
		defer releaseIf(auto)
		walker, hr := outCall(auto, slotAutomationRawViewWalker)
		if hr != sOK {
			res.err = fmt.Sprintf("RawViewWalker: %#x", hr)
			return
		}
		defer releaseIf(walker)
		list := func(h uintptr) (self []string, kids []string) {
			el, hr := outCall(auto, slotAutomationElementFromHandle, h)
			if hr != sOK {
				res.err = fmt.Sprintf("ElementFromHandle(%#x): %#x", h, hr)
				return nil, nil
			}
			defer releaseIf(el)
			n, _ := elementName(el)
			ct, _ := elementControlType(el)
			els, names := children(walker, el)
			for _, c := range els {
				releaseIf(c)
			}
			return []string{fmt.Sprintf("%q (control type %d)", n, ct)}, names
		}
		res.popup, res.items = list(ph)
		_, res.window = list(hwnd)
	})
	var res result
	got := false
	end := time.Now().Add(20 * time.Second)
	for !got && time.Now().Before(end) {
		for range app.PollTimeout(10 * time.Millisecond) {
		}
		select {
		case res = <-done:
			got = true
		default:
		}
	}
	if !got {
		t.Fatal("the UIA client did not finish in 20 s")
	}
	t.Logf("popup %q, its children %q, the window's children %q", res.popup, res.items, res.window)
	if res.err != "" {
		t.Fatal(res.err)
	}
	if want := []string{fmt.Sprintf("%q (control type %d)", "E2E menu", uiaMenuControlTypeID)}; !slices.Equal(res.popup, want) {
		t.Errorf("popup window element %q, want %q", res.popup, want)
	}
	if want := []string{
		fmt.Sprintf("%q (control type %d)", "E2E Cut", uiaMenuItemControlTypeID),
		fmt.Sprintf("%q (control type %d)", "E2E Copy", uiaMenuItemControlTypeID),
	}; !slices.Equal(res.items, want) {
		t.Errorf("popup children %q, want %q", res.items, want)
	}
	// The window's children: the button, and the menu at most once.
	// The window's fragment does not list the menu; UIA itself may list
	// the owned popup window under its owner (GitHub's runners do).
	ok := fmt.Sprintf("%q (control type %d)", "E2E OK", uiaButtonControlTypeID)
	menu := fmt.Sprintf("%q (control type %d)", "E2E menu", uiaMenuControlTypeID)
	kids := slices.Sorted(slices.Values(withoutTitleBar(res.window)))
	if !slices.Equal(kids, []string{ok}) && !slices.Equal(kids, []string{ok, menu}) {
		t.Errorf("window children %q, want %q, with %q at most once", res.window, ok, menu)
	}
}
