package window

import (
	"fmt"
	"os"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// pumpUntil pumps the loop until done says so or d has passed, and returns
// the events it saw and the last answer of done.
func pumpUntil(a *App, d time.Duration, done func([]Event) bool) ([]Event, bool) {
	var evs []Event
	end := time.Now().Add(d)
	for {
		evs = append(evs, pump(a, 20*time.Millisecond)...)
		if done(evs) {
			return evs, true
		}
		if time.Now().After(end) {
			return evs, false
		}
	}
}

// appState tells who AppKit says has the keyboard, for the message of a test
// that needed it.
func appState() string {
	name := func(w darwin.ID) string {
		if w == 0 {
			return "none"
		}
		return fmt.Sprintf("%s %q key=%v visible=%v", w.Send("className").GoString(),
			w.Send("title").GoString(), w.SendBool("isKeyWindow"), w.SendBool("isVisible"))
	}
	app := darwin.Class("NSApplication").Send("sharedApplication")
	front := darwin.Class("NSWorkspace").Send("sharedWorkspace").Send("frontmostApplication")
	var all []string
	windows := app.Send("windows")
	for i := uint64(0); i < windows.SendUint("count"); i++ {
		all = append(all, name(windows.Send("objectAtIndex:", i)))
	}
	return fmt.Sprintf("app active=%v, in front=%v (%s)\n  keyWindow: %s\n  mainWindow: %s\n  modalWindow: %s\n  windows:\n    %s",
		app.SendBool("isActive"), int(front.Send("processIdentifier")) == os.Getpid(),
		front.Send("bundleIdentifier").GoString(), name(app.Send("keyWindow")), name(app.Send("mainWindow")),
		name(app.Send("modalWindow")), strings.Join(all, "\n    "))
}
