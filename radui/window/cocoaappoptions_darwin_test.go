//go:build darwin

package window

import (
	"os"
	"os/exec"
	"slices"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// TestCocoaSystemMenuItemsE2E looks at what macOS does for window tabs
// without and with AppOptions. Each case runs in a process of its own: a
// registered default lasts as long as the process, and AppKit need not
// read it again. The items macOS adds to the View and Window menus are
// only logged without the options: AppKit may add them as late as when a
// menu is first opened, which a person has to look at.

const systemItemsEnv = "RADUI_TEST_SYSTEM_ITEMS" // "default" or "off"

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
	for i := range int(bar.SendUint("numberOfItems")) {
		menu := bar.Send("itemAtIndex:", i).Send("submenu")
		name := menu.Send("title").GoString()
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
	if !off {
		t.Logf("without the options the menus have tab items %v and %d full screen items", tabs, fullScreen)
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
