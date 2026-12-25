//go:build windows && (amd64 || arm64)

// Command zzuiac watches what a UI Automation client gets from zzsr's
// terminal (radgo #544): when the client or the program came first, and
// after the window lost the keyboard and got it back. With -narrator it
// also turns Narrator on and notes what it says. Not for committing.
package main

import (
	"flag"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

type guid struct {
	a    uint32
	b, c uint16
	d    [8]byte
}

var (
	ole32            = syscall.NewLazyDLL("ole32.dll")
	coInitializeEx   = ole32.NewProc("CoInitializeEx")
	coCreateInstance = ole32.NewProc("CoCreateInstance")

	clsidAutomation8 = guid{0xe22ad333, 0xb25f, 0x460c, [8]byte{0x83, 0xd0, 0x05, 0x81, 0x10, 0x73, 0x95, 0xc9}}
	iidAutomation5   = guid{0x25f700c8, 0xd816, 0x4057, [8]byte{0xa9, 0xdc, 0x3c, 0xbd, 0xee, 0x77, 0xe2, 0x56}}
	iidUnknown       = guid{0, 0, 0, [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidAgile         = guid{0x94ea2b94, 0xe9cc, 0x49e0, [8]byte{0xc0, 0xff, 0xee, 0x64, 0xca, 0x8f, 0x5b, 0x90}}
	iidNotification  = guid{0xc7cb2637, 0xe6c2, 0x4d0c, [8]byte{0x85, 0xde, 0x49, 0x48, 0xc0, 0x21, 0x75, 0xc7}}
	iidFocusChanged  = guid{0xc270f6b5, 0x5c69, 0x4290, [8]byte{0x97, 0x45, 0x7a, 0x7f, 0x97, 0x16, 0x94, 0x68}}
)

func word(p uintptr) uintptr { return *(*uintptr)(unsafe.Pointer(p)) }

func call(this uintptr, slot int, args ...uintptr) uint32 {
	fn := word(word(this) + uintptr(slot)*unsafe.Sizeof(this))
	r, _, _ := syscall.SyscallN(fn, append([]uintptr{this}, args...)...)
	return uint32(r)
}

func bstr(p uintptr) string {
	if p == 0 {
		return ""
	}
	n := *(*uint32)(unsafe.Pointer(p - 4)) / 2
	return string(utf16.Decode(unsafe.Slice((*uint16)(unsafe.Pointer(p)), n)))
}

// describe is an element's name, control type, process and runtime ID.
func describe(el uintptr) string {
	if el == 0 {
		return "(none)"
	}
	var pid, typ, focus int32
	var name, ids uintptr
	call(el, 20, uintptr(unsafe.Pointer(&pid)))
	call(el, 21, uintptr(unsafe.Pointer(&typ)))
	call(el, 23, uintptr(unsafe.Pointer(&name)))
	call(el, 26, uintptr(unsafe.Pointer(&focus)))
	call(el, 4, uintptr(unsafe.Pointer(&ids)))
	var rid []int32
	if ids != 0 { // SAFEARRAY of VT_I4: pvData at 16, rgsabound at 24
		n := *(*uint32)(unsafe.Pointer(ids + 24))
		rid = append(rid, unsafe.Slice((*int32)(unsafe.Pointer(word(ids+16))), n)...)
	}
	return fmt.Sprintf("%q type %d pid %d focus %v id %v", bstr(name), typ, pid, focus != 0, rid)
}

type handler struct{ vtbl *[4]uintptr }

var (
	mu    sync.Mutex
	heard []string // notifications since the last hello
)

func say(format string, a ...any) {
	mu.Lock()
	defer mu.Unlock()
	fmt.Printf("%s "+format+"\n", append([]any{time.Now().Format("15:04:05.000")}, a...)...)
}

func newHandler(iid guid, handle any) uintptr {
	h := &handler{vtbl: &[4]uintptr{
		syscall.NewCallback(func(this uintptr, riid *guid, out *uintptr) uintptr {
			if *riid != iid && *riid != iidUnknown && *riid != iidAgile {
				*out = 0
				return 0x80004002 // E_NOINTERFACE
			}
			*out = this
			return 0
		}),
		syscall.NewCallback(func(uintptr) uintptr { return 2 }),
		syscall.NewCallback(func(uintptr) uintptr { return 1 }),
		syscall.NewCallback(handle),
	}}
	handlers = append(handlers, h) // kept alive: COM holds the pointer
	return uintptr(unsafe.Pointer(h))
}

var handlers []*handler

var auto uintptr

// subscribe makes this process a UI Automation client for notifications
// and focus changes anywhere on the desktop.
// dump prints every property an element reports that is not a default.
func dump(what string, el uintptr) {
	for id := 30000; id <= 30180; id++ {
		var v struct {
			vt, a, b, c uint16
			val, more uint64
		}
		if hr := call(el, 11, uintptr(id), 1, uintptr(unsafe.Pointer(&v))); hr != 0 {
			continue
		}
		switch v.vt {
		case 3:
			say("%s %d = %d", what, id, int32(v.val))
		case 11:
			say("%s %d = %v", what, id, int16(v.val) != 0)
		case 8:
			say("%s %d = %q", what, id, bstr(uintptr(v.val)))
		case 0, 13:
		default:
			say("%s %d: type %#x", what, id, v.vt)
		}
	}
}

func subscribe() error {
	ready := make(chan error, 1)
	go func() {
		runtime.LockOSThread() // the client's thread stays in the MTA
		coInitializeEx.Call(0, 0)
		hr, _, _ := coCreateInstance.Call(uintptr(unsafe.Pointer(&clsidAutomation8)), 0, 1,
			uintptr(unsafe.Pointer(&iidAutomation5)), uintptr(unsafe.Pointer(&auto)))
		if uint32(hr) != 0 {
			ready <- fmt.Errorf("CoCreateInstance: %#x", uint32(hr))
			return
		}
		var root uintptr
		if hr := call(auto, 5, uintptr(unsafe.Pointer(&root))); hr != 0 {
			ready <- fmt.Errorf("GetRootElement: %#x", hr)
			return
		}
		notify = newHandler(iidNotification, func(_, sender, kind, processing, text, activity uintptr) uintptr {
			d := describe(sender)
			say("client: notification %q from %s", bstr(text), d)
			mu.Lock()
			heard = append(heard, bstr(text))
			mu.Unlock()
			return 0
		})
		if !scoped {
			if hr := call(auto, 68, root, 7, 0, notify); hr != 0 {
				ready <- fmt.Errorf("AddNotificationEventHandler: %#x", hr)
				return
			}
		}
		focus := newHandler(iidFocusChanged, func(_, sender uintptr) uintptr {
			say("client: focus event %s", describe(sender))
			return 0
		})
		if hr := call(auto, 39, 0, focus); hr != 0 {
			ready <- fmt.Errorf("AddFocusChangedEventHandler: %#x", hr)
			return
		}
		ready <- nil
		select {}
	}()
	return <-ready
}

func focused() {
	var el uintptr
	hr := call(auto, 8, uintptr(unsafe.Pointer(&el)))
	say("GetFocusedElement: %#x %s", hr, describe(el))
}

func typeKeys(s string) {
	for _, r := range strings.ToUpper(s) {
		press(key{string(r), uint16(r), 0})
		time.Sleep(150 * time.Millisecond)
	}
}

func hello(what string, hwnd uintptr, narrator bool) {
	if !isFront(hwnd) {
		say("%s: the window is NOT in front, no keys sent", what)
		return
	}
	focused()
	mu.Lock()
	heard = nil
	mu.Unlock()
	say("%s: typing hello", what)
	typeKeys("hello")
	press(key{"enter", vkReturn, 0})
	var phrases []string
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(300 * time.Millisecond) {
		if !narrator {
			continue
		}
		if h := said(); h != notCopied && h != "" && (len(phrases) == 0 || phrases[len(phrases)-1] != h) {
			phrases = append(phrases, h)
		}
	}
	mu.Lock()
	got := strings.Contains(strings.Join(heard, " "), "forty two")
	mu.Unlock()
	say("RESULT %s: client got the output: %v", what, got)
	if narrator {
		all := strings.Join(phrases, " | ")
		say("RESULT %s: Narrator said the output: %v (%s)", what, strings.Contains(all, "forty two"), all)
	}
}

func run(appFirst, narrator bool) error {
	var hwnd uintptr
	startApp := func() error {
		exe, mode := `.\zzsr.exe`, "terminal"
		if pictures == "edge" {
			exe, mode = "msedge", "edge"
		} else if pictures != "" {
			exe, mode = `.\zz436.exe`, "pictures"
		}
		if control {
			exe, mode = `control.ps1`, "control"
		}
		h, stop, err := start(exe, mode)
		if err != nil {
			return err
		}
		hwnd = h
		cleanups = append(cleanups, stop)
		say("app started, front %v", front(hwnd))
		time.Sleep(4 * time.Second)
		return nil
	}
	if appFirst {
		if err := startApp(); err != nil {
			return err
		}
	}
	if err := subscribe(); err != nil {
		return err
	}
	say("client subscribed")
	if narrator {
		toggleNarrator()
		time.Sleep(10 * time.Second)
		say("Narrator running: %v", narratorRunning())
		cleanups = append(cleanups, func() {
			if narratorRunning() {
				toggleNarrator()
				time.Sleep(3 * time.Second)
			}
		})
		minimizeAll() // puts away Narrator Home
	}
	if !appFirst {
		if err := startApp(); err != nil {
			return err
		}
	} else {
		say("back to the app, front %v", front(hwnd))
		time.Sleep(3 * time.Second)
	}
	if dumping {
		var el, f uintptr
		call(auto, 6, hwnd, uintptr(unsafe.Pointer(&el)))
		dump("window", el)
		call(auto, 8, uintptr(unsafe.Pointer(&f)))
		say("focused is %s", describe(f))
		dump("focused", f)
		return nil
	}
	if narrator {
		where("first")
	}
	if pictures != "" {
		walk(hwnd)
		return nil
	}
	if control {
		listen("control", hwnd)
		exe, mode := `.\zzsr.exe`, "controls"
		if viaWPF {
			exe, mode = `control.ps1`, "quiet"
		}
		other, stop, err := start(exe, mode)
		if err != nil {
			return err
		}
		say("other window in front: %v", front(other))
		time.Sleep(3 * time.Second)
		say("back to the app, front %v", front(hwnd))
		time.Sleep(3 * time.Second)
		if narrator {
			where("control after switch")
		}
		listen("control after switch", hwnd)
		stop()
		return nil
	}
	if newwin {
		if err := os.WriteFile("newwin.flag", nil, 0o644); err != nil {
			return err
		}
		defer os.Remove("newwin.flag")
		title, _ := syscall.UTF16PtrFromString("Reader second")
		var second uintptr
		for range 50 {
			time.Sleep(200 * time.Millisecond)
			if second, _, _ = findWindow.Call(0, uintptr(unsafe.Pointer(title))); second != 0 {
				break
			}
		}
		say("second window of the same process: %v, front %v", second != 0, front(second))
		time.Sleep(3 * time.Second)
		if narrator {
			where("second window")
		}
		hello("in the second window", second, narrator)
		say("back to the first, front %v", front(hwnd))
		time.Sleep(3 * time.Second)
	}
	if scoped {
		scope(hwnd)
	}
	if reshow {
		const swHide, swShow = 0, 5
		showWindow.Call(hwnd, swHide)
		time.Sleep(time.Second)
		showWindow.Call(hwnd, swShow)
		say("hidden and shown again, front %v", front(hwnd))
		time.Sleep(3 * time.Second)
	}
	hello("first", hwnd, narrator)
	hello("second", hwnd, narrator)
	exe, mode := `.\zzsr.exe`, "controls"
	if viaWPF {
		exe, mode = `control.ps1`, "quiet"
	}
	other, stop, err := start(exe, mode)
	if err != nil {
		return err
	}
	say("other window in front: %v", front(other))
	time.Sleep(3 * time.Second)
	say("back to the app, front %v", front(hwnd))
	time.Sleep(3 * time.Second)
	if narrator {
		where("after switch")
	}
	hello("after switch", hwnd, narrator)
	stop()
	time.Sleep(time.Second)
	say("other window closed, front %v", front(hwnd))
	time.Sleep(3 * time.Second)
	hello("after the other closed", hwnd, narrator)
	return nil
}

var cleanups []func()

var control, reshow, scoped, newwin, viaWPF, dumping bool

var findWindow = user32.NewProc("FindWindowW")

var notify uintptr

// scope subscribes to notifications under the window's own element.
func scope(hwnd uintptr) {
	done := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		coInitializeEx.Call(0, 0)
		var el uintptr
		hr := call(auto, 6, hwnd, uintptr(unsafe.Pointer(&el)))
		say("ElementFromHandle: %#x %s", hr, describe(el))
		say("scoped AddNotificationEventHandler: %#x", call(auto, 68, el, 7, 0, notify))
		close(done)
		select {}
	}()
	<-done
}

var pictures string

// walk moves through the two pictures' text with the arrows and prints
// what Narrator says of each step.
func walk(hwnd uintptr) {
	if !isFront(hwnd) {
		say("walk: the window is NOT in front")
		return
	}
	const up, down, right, home = 0x26, 0x28, 0x27, 0x24
	step := func(name string, vk uint16) {
		if !isFront(hwnd) {
			say("walk: the window is NOT in front")
			return
		}
		send(vk, keyExtended)
		send(vk, keyExtended|keyUp)
		time.Sleep(2500 * time.Millisecond)
		say("RESULT walk %s: %q", name, said())
	}
	step("Down", down)
	step("Down", down)
	step("Up", up)
	step("Up", up)
	step("Home", home)
	for range 10 {
		step("Right", right)
	}
}

// where says what Narrator said last, and what it says for Narrator+Tab,
// its "read the current item".
func where(what string) {
	say("%s: Narrator last said %q", what, said())
	const insert, tab = 0x2D, 0x09
	send(insert, keyExtended)
	send(tab, 0)
	send(tab, keyUp)
	send(insert, keyExtended|keyUp)
	time.Sleep(3 * time.Second)
	say("%s: Narrator+Tab said %q", what, said())
}

// listen collects what Narrator says of the control window's messages.
func listen(what string, hwnd uintptr) {
	if !isFront(hwnd) {
		say("%s: the window is NOT in front", what)
		return
	}
	mu.Lock()
	heard = nil
	mu.Unlock()
	var phrases []string
	for end := time.Now().Add(9 * time.Second); time.Now().Before(end); time.Sleep(300 * time.Millisecond) {
		if h := said(); h != notCopied && h != "" && (len(phrases) == 0 || phrases[len(phrases)-1] != h) {
			phrases = append(phrases, h)
		}
	}
	mu.Lock()
	got := strings.Contains(strings.Join(heard, " "), "control message")
	mu.Unlock()
	say("RESULT %s: client got the output: %v", what, got)
	all := strings.Join(phrases, " | ")
	say("RESULT %s: Narrator said the output: %v (%s)", what, strings.Contains(all, "control message"), all)
}

func main() {
	appFirst := flag.Bool("appfirst", false, "start the program before the client")
	narrator := flag.Bool("narrator", false, "turn Narrator on as well")
	flag.BoolVar(&control, "control", false, "watch control.ps1, a WPF window, instead")
	flag.StringVar(&pictures, "pictures", "", "walk two pictures in edge or radgo instead")
	flag.BoolVar(&reshow, "reshow", false, "hide and show the window once the client is there")
	flag.BoolVar(&scoped, "scoped", false, "listen under the window's element only, once it is there")
	flag.BoolVar(&newwin, "newwin", false, "have the program open a second window once the client is there")
	flag.BoolVar(&viaWPF, "viawpf", false, "switch to another toolkit's window and back")
	flag.BoolVar(&dumping, "dump", false, "print what the window and the focused element report")
	flag.Parse()
	say("scenario: appfirst %v narrator %v", *appFirst, *narrator)
	minimizeAll()
	err := run(*appFirst, *narrator)
	for i := len(cleanups) - 1; i >= 0; i-- {
		cleanups[i]()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "zzuiac:", err)
		os.Exit(1)
	}
}
