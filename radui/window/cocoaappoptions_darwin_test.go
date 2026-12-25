//go:build darwin

package window

import (
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// TestCocoaSystemMenuItemsE2E looks at what macOS adds to an app's View
// and Window menus without and with AppOptions. Each case runs in a
// process of its own: a registered default lasts as long as the process,
// and AppKit need not read it again. With RADUI_E2E_OUT set to a
// directory it saves pictures of the two menus there.

const (
	systemItemsEnv = "RADUI_TEST_SYSTEM_ITEMS" // "default" or "off"
	picturesEnv    = "RADUI_E2E_OUT"
)

// The actions of the items macOS adds by itself.
var (
	tabActions       = []string{"toggleTabBar:", "toggleTabOverview:", "moveTabToNewWindow:", "mergeAllWindows:"}
	fullScreenAction = "toggleFullScreen:"
)

func TestCocoaSystemMenuItemsE2E(t *testing.T) {
	needE2E(t)
	if v := os.Getenv(systemItemsEnv); v != "" {
		onMain(func() { systemMenuItems(t, v) })
		return
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"default", "off"} {
		cmd := exec.Command(exe, "-test.run=^TestCocoaSystemMenuItemsE2E$", "-test.v", "-test.timeout=2m")
		cmd.Env = append(os.Environ(), systemItemsEnv+"="+v)
		out, err := cmd.CombinedOutput()
		t.Logf("--- %s:\n%s", v, out)
		if err != nil {
			t.Errorf("%s: %v", v, err)
		}
	}
}

func systemMenuItems(t *testing.T, variant string) {
	off := variant == "off"
	var opt *AppOptions
	if off {
		opt = &AppOptions{NoSystemTabs: true, NoSystemFullScreenItem: true}
	}
	a := NewAppWithOptions(opt)
	if a.Err() != nil {
		t.Error(a.Err())
		return
	}
	closed := false
	defer func() {
		if !closed {
			a.Close()
		}
	}()
	menus := []MenuItem{
		{Label: "File", Submenu: []MenuItem{{Label: "New", ID: 1}}},
		{Label: "View", Submenu: []MenuItem{
			{Label: "Full Screen", ID: 2, Shortcut: Shortcut{Mods: ModSuper | ModCtrl, Key: KeyF}},
			{Label: "Reload", ID: 3},
		}},
	}
	var wins []*cocoaWindow
	open := func(title string) *Window {
		w, err := a.NewWindow(Options{Title: title, Width: 480, Height: 320})
		if err != nil {
			t.Error(err)
			return nil
		}
		w.SetMenu(menus)
		w.Framebuffer().Clear(gfx.RGBA(255, 255, 255, 255))
		if err := w.Present(); err != nil {
			t.Error(err)
		}
		wins = append(wins, w.be.(*cocoaWindow))
		pump(a, 700*time.Millisecond)
		return w
	}
	first := open("system items one")
	if first == nil || open("system items two") == nil {
		return
	}

	nsWindow := darwin.Class("NSWindow")
	if got := nsWindow.SendBool("allowsAutomaticWindowTabbing"); got == off {
		t.Errorf("allowsAutomaticWindowTabbing %v", got)
	}
	for i, cw := range wins {
		mode := cw.win.SendUint("tabbingMode")
		t.Logf("window %d: tabbingMode %d", i+1, mode)
		if (mode == tabbingDisallowed) != off {
			t.Errorf("window %d: tabbingMode %d", i+1, mode)
		}
	}

	// Every item of the menu bar, as it is after AppKit has had its say.
	bar := wins[0].b.nsapp.Send("mainMenu")
	var tabs []string
	fullScreen := 0
	menuCalled := map[string]darwin.ID{}
	for i := range int(bar.SendUint("numberOfItems")) {
		menu := bar.Send("itemAtIndex:", i).Send("submenu")
		name := menu.Send("title").GoString()
		menuCalled[name] = menu
		menu.Send("update")
		for k := range int(menu.SendUint("numberOfItems")) {
			item := menu.Send("itemAtIndex:", k)
			if item.SendBool("isSeparatorItem") {
				continue
			}
			sel := darwin.SEL(item.Send("action"))
			hidden := item.SendBool("isHidden")
			action := ""
			for _, s := range append([]string{fullScreenAction}, tabActions...) {
				if sel == darwin.Sel(s) {
					action = s
				}
			}
			t.Logf("menu %q: %q %s hidden=%v", name, item.Send("title").GoString(), action, hidden)
			switch {
			case hidden || action == "":
			case action == fullScreenAction:
				fullScreen++
			case slices.Contains(tabActions, action):
				tabs = append(tabs, action)
			}
		}
	}
	if off && (len(tabs) > 0 || fullScreen > 0) {
		t.Errorf("system items left: tabs %v, %d full screen", tabs, fullScreen)
	}
	if !off && (len(tabs) == 0 || fullScreen == 0) {
		t.Errorf("without the options macOS added tabs %v and %d full screen items: the test shows nothing", tabs, fullScreen)
	}

	// The registered default is not written to the user's settings.
	defaults := darwin.Class("NSUserDefaults").Send("standardUserDefaults")
	process := darwin.Class("NSProcessInfo").Send("processInfo").Send("processName")
	for _, domain := range []darwin.ID{process, darwin.String("NSGlobalDomain")} {
		if d := defaults.Send("persistentDomainForName:", domain); d != 0 &&
			d.Send("objectForKey:", darwin.String(fullScreenItemDefault)) != 0 {
			t.Logf("%s is set in the domain %s", fullScreenItemDefault, domain.GoString())
			if off {
				t.Errorf("%s was written to the settings (or the user has it set)", fullScreenItemDefault)
			}
		}
	}

	if dir := os.Getenv(picturesEnv); dir != "" {
		for _, name := range []string{"View", "Window"} {
			if menu := menuCalled[name]; menu != 0 {
				pictureMenu(t, menu, filepath.Join(dir, "399-"+strings.ToLower(name)+"-"+variant+".png"))
				pump(a, 300*time.Millisecond)
			} else {
				t.Errorf("no %s menu", name)
			}
		}
	}

	// A window opened while another is full screen.
	wins[0].win.Send("makeKeyAndOrderFront:", darwin.ID(0))
	first.SetFullscreen(true)
	for end := time.Now().Add(8 * time.Second); !first.State().Fullscreen && time.Now().Before(end); {
		pump(a, 100*time.Millisecond)
	}
	if !first.State().Fullscreen {
		t.Error("the window did not become full screen")
		return
	}
	pump(a, 1500*time.Millisecond) // the animation
	third := open("system items three")
	if third == nil {
		return
	}
	pump(a, 1500*time.Millisecond)
	tabbed := uint64(0)
	if l := wins[2].win.Send("tabbedWindows"); l != 0 {
		tabbed = l.SendUint("count")
	}
	// Without the option it depends on the user's "Prefer tabs" setting.
	t.Logf("full screen: the new window shares its tab bar with %d windows", tabbed)
	if off && tabbed > 1 {
		t.Errorf("the new window joined as a tab (%d windows)", tabbed)
	}
	third.Close()
	first.SetFullscreen(false)
	for end := time.Now().Add(8 * time.Second); first.State().Fullscreen && time.Now().Before(end); {
		pump(a, 100*time.Millisecond)
	}
	pump(a, time.Second)

	a.Close()
	closed = true
	if !nsWindow.SendBool("allowsAutomaticWindowTabbing") {
		t.Error("App.Close left window tabbing off")
	}
}

// pictureMenu opens a copy of menu on the screen, saves a picture of it
// to file and closes it. A program may take one of its own windows
// without the user's permission. Opening the menu blocks the main thread
// until it closes, so another goroutine does the rest.
func pictureMenu(t *testing.T, menu darwin.ID, file string) {
	popup := menu.Send("copy")
	defer popup.Release()
	modes := darwin.Class("NSArray").Send("arrayWithObject:", darwin.String("kCFRunLoopCommonModes"))
	picture := make(chan []byte, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		pool := darwin.PoolPush()
		defer darwin.PoolPop(pool)
		var data []byte
		for end := time.Now().Add(3 * time.Second); data == nil && time.Now().Before(end); {
			time.Sleep(500 * time.Millisecond)
			data = captureMenu(os.Getpid())
		}
		popup.Send("performSelectorOnMainThread:withObject:waitUntilDone:modes:",
			darwin.Sel("cancelTracking"), darwin.ID(0), false, modes)
		picture <- data
	}()
	popup.Send("popUpMenuPositioningItem:atLocation:inView:", darwin.ID(0), darwin.Point{X: 200, Y: 600}, darwin.ID(0))
	data := <-picture
	if data == nil {
		t.Logf("no picture for %s", filepath.Base(file))
		return
	}
	if err := os.WriteFile(file, data, 0o600); err != nil {
		t.Error(err)
	}
}

// captureMenu returns a PNG of the biggest window the process pid has on
// the screen above the normal level, which is the open menu, or nil.
func captureMenu(pid int) []byte {
	list, create := darwin.Func("CGWindowListCopyWindowInfo"), darwin.Func("CGWindowListCreateImage")
	if list == 0 || create == 0 {
		return nil
	}
	const onScreenOnly = 1
	infos := darwin.ID(ffi.Call(list, onScreenOnly, 0))
	if infos == 0 {
		return nil
	}
	defer infos.Release()
	value := func(d darwin.ID, key string) int {
		return int(d.Send("objectForKey:", darwin.String(key)).SendUint("integerValue"))
	}
	window, best := 0, 0.0
	for i := range int(infos.SendUint("count")) {
		d := infos.Send("objectAtIndex:", i)
		if value(d, "kCGWindowOwnerPID") != pid || value(d, "kCGWindowLayer") <= 0 {
			continue
		}
		bounds := d.Send("objectForKey:", darwin.String("kCGWindowBounds"))
		area := bounds.Send("objectForKey:", darwin.String("Width")).SendFloat("doubleValue") *
			bounds.Send("objectForKey:", darwin.String("Height")).SendFloat("doubleValue")
		if area > best {
			window, best = value(d, "kCGWindowNumber"), area
		}
	}
	if window == 0 {
		return nil
	}
	f := new(ffi.Frame)
	for _, v := range []float64{math.Inf(1), math.Inf(1), 0, 0} { // CGRectNull: the window's own
		if runtime.GOARCH == "arm64" {
			f.Float(v)
		} else {
			f.Stack(uintptr(math.Float64bits(v)))
		}
	}
	f.Int(1 << 3).Int(uintptr(window)).Int(1) // this window; without its shadow
	if f.Call(create) != nil || f.R0 == 0 {
		return nil
	}
	image := f.R0
	defer ffi.Call(darwin.Func("CGImageRelease"), image)
	rep := darwin.Class("NSBitmapImageRep").Send("alloc").Send("initWithCGImage:", image).Send("autorelease")
	png := rep.Send("representationUsingType:properties:", uint64(4), darwin.Class("NSDictionary").Send("dictionary"))
	n := int(png.SendUint("length"))
	if n == 0 {
		return nil
	}
	p := uintptr(png.Send("bytes"))
	return slices.Clone(unsafe.Slice((*byte)(unsafe.Add(unsafe.Pointer(nil), p)), n))
}
