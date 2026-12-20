package a11y

// TestUIAAdapterE2E drives the whole Windows adapter (Open, Update,
// the hook, the providers, a request) with a real UIA client on its own
// multithreaded-apartment thread, while this goroutine stays in Poll.
// It runs only with RADUI_E2E=1, on Windows:
//
//	GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go test -c -o a11y-amd64.exe ./a11y
//	set RADUI_E2E=1
//	a11y-amd64.exe -test.v -test.run TestUIAAdapterE2E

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
	"git.radon.win/radon/radgo/radui/window"
)

var iidIUIAutomationInvokePattern = guid{0xfb377fbe, 0x8ea6, 0x46d5, [8]byte{0x9c, 0x73, 0x64, 0x99, 0x64, 0x2d, 0x30, 0x59}}

const slotInvokePatternInvoke = 3

func TestUIAAdapterE2E(t *testing.T) {
	needA0(t)
	app := window.NewApp()
	if app.Err() != nil {
		t.Fatal(app.Err())
	}
	defer app.Close()
	w, err := app.NewWindow(window.Options{Title: "radui UIA adapter E2E", Width: 400, Height: 200})
	if err != nil {
		t.Fatal(err)
	}
	fb := w.Framebuffer()
	fb.Clear(gfx.RGB(250, 250, 250))
	w.Present()
	hwnd := w.Native()

	reqs := make(chan Request, 8)
	ad, err := Open(context.Background(), &Options{
		Native:    func(uint32) uintptr { return hwnd },
		OnRequest: func(r Request) { reqs <- r },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer ad.Close()
	ad.Update(1, &Tree{Root: 1, Focus: 2, Nodes: map[uint64]*Node{
		1:  {ID: 1, Role: RoleWindow, Name: "radui UIA adapter E2E", States: Active, Bounds: rgfx.Rect{W: 400, H: 200}, Children: []uint64{10}},
		10: {ID: 10, Role: RoleNone, Children: []uint64{2, 3}},
		2: {ID: 2, Role: RoleButton, Name: "E2E OK", States: Focusable | Focused, Actions: []Action{Click},
			Bounds: rgfx.Rect{X: 20, Y: 20, W: 100, H: 30}},
		3: {ID: 3, Role: RoleCheckBox, Name: "E2E box", States: Checkable, Actions: []Action{Click},
			Bounds: rgfx.Rect{X: 20, Y: 70, W: 100, H: 30}},
	}})

	type result struct {
		names []string
		err   string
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
		root, hr := outCall(auto, slotAutomationElementFromHandle, hwnd)
		if hr != sOK {
			res.err = fmt.Sprintf("ElementFromHandle: %#x", hr)
			return
		}
		defer releaseIf(root)
		els, names := children(walker, root)
		res.names = names
		for _, c := range els {
			if n, _ := elementName(c); n == "E2E OK" {
				unk, hr := outCall(c, slotElementGetCurrentPattern, uiaInvokePatternID)
				if hr != sOK || unk == 0 {
					res.err = fmt.Sprintf("GetCurrentPattern(Invoke) = %#x %#x", unk, hr)
				} else {
					ip, hr := outCall(unk, 0, uintptr(unsafe.Pointer(&iidIUIAutomationInvokePattern)))
					releaseIf(unk)
					if hr == sOK {
						if hr := hresult(uint32(comCall(ip, slotInvokePatternInvoke))); hr != sOK {
							res.err = fmt.Sprintf("Invoke: %#x", hr)
						}
						releaseIf(ip)
					} else {
						res.err = fmt.Sprintf("QueryInterface(IUIAutomationInvokePattern) = %#x", hr)
					}
				}
			}
			releaseIf(c)
		}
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
	t.Logf("children: %q", res.names)
	if res.err != "" {
		t.Error(res.err)
	}
	want := []string{
		fmt.Sprintf("%q (control type %d)", "E2E OK", uiaButtonControlTypeID),
		fmt.Sprintf("%q (control type %d)", "E2E box", uiaCheckBoxControlTypeID),
	}
	if got := withoutTitleBar(res.names); !slices.Equal(got, want) {
		t.Errorf("children %q, want %q", got, want)
	}
	// Invoke may come after other requests (a focus request was seen on
	// GitHub's runners): wait for the click.
	timeout := time.After(5 * time.Second)
	for clicked := false; !clicked; {
		select {
		case r := <-reqs:
			if r.Node == 2 && r.Kind == DoAction && r.Action == Click {
				clicked = true
			} else {
				t.Logf("request before the click: %+v", r)
			}
		case <-timeout:
			t.Error("Invoke delivered no click on node 2")
			clicked = true
		}
	}
	if !ad.Active() {
		t.Error("not active after a client asked")
	}
}

// titleBar is how a client lists the title bar that UIA's own provider
// for the window's frame adds to its raw-view children, when the window
// has a caption.
var titleBar = fmt.Sprintf("%q (control type %d)", "", 50037)

// withoutTitleBar is a list of children without the frame's title bar.
func withoutTitleBar(names []string) []string {
	return slices.DeleteFunc(slices.Clone(names), func(n string) bool { return n == titleBar })
}
