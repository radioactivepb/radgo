// Package hotkey registers global keyboard shortcuts: keys that reach
// the program even while another program has the keyboard focus, such
// as a push-to-talk key or a "show the quick-entry window" key.
//
// On Linux it uses the XDG desktop portal's GlobalShortcuts interface
// (KDE Plasma 5.27+, GNOME 48+, Hyprland and others). There the user is
// in charge: the desktop may ask them to confirm or change each key, and
// the key a program asks for is only a suggestion.
//
// On macOS it uses Carbon's RegisterEventHotKey. The presses reach a
// program that uses radui's windows with nothing more to do, while its
// event loop runs; one that comes while a file dialog or a menu is open
// may be lost. A program with an AppKit loop of its own passes its events
// to Manager.HandleEvent.
//
// On Windows it uses RegisterHotKey on a hidden window with its own
// thread: Windows reports only the press, so the key is polled every 15 ms
// while held to report the release (push to talk works; the release can
// come late while an elevated program or the secure desktop has the
// keyboard). Holding the keys gives one press, not repeats. A combination
// another program or Windows itself holds (many Win+ keys, and F12 while a
// debugger is attached) gives ErrInUse. Configure and HandleEvent do
// nothing there.
//
//	hk, err := hotkey.Register(ctx, &hotkey.Options{AppID: "org.example.App"},
//		hotkey.Hotkey{ID: "talk", Description: "Push to talk", Keys: "Ctrl+Alt+T"},
//	)
//	for ev := range hk.Events() {
//		if ev.ID == "talk" { setMicrophone(ev.Pressed) }
//	}
//
// Keys are written as modifiers and a key joined by "+": modifiers are
// Ctrl, Alt (Option on a Mac), Shift and Super (the Windows/Command
// key; Cmd and Meta mean the same); keys are letters, digits, F1 to F24
// (F20 on a Mac, where F21 to F24 give ErrBadKeys), and Space, Tab,
// Return, Escape, Backspace, Delete, Insert, Home, End,
// PageUp, PageDown, Up, Down, Left, Right, and punctuation such as
// Minus, Equal, Comma, Period, Slash. On Windows punctuation names the
// key at that place on a US keyboard, whatever it types on the user's
// layout.
//
// # Status
//
// Experimental: the GlobalShortcuts portal path has been tested against
// a fake portal on a private bus, not against xdg-desktop-portal or a
// real compositor. On a Mac (Apple silicon, macOS 27) made-up key
// presses set off registered hotkeys in a radui app, in front and
// behind, before 0.7.0; nobody has pressed one on a keyboard there. The
// Windows backend is new in 0.3; one hotkey was tried by hand on Windows
// 11 (press and release).
package hotkey

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// Hotkey is a global shortcut to register.
type Hotkey struct {
	ID          string // reported in Event.ID
	Description string // shown to the user by the desktop's settings
	Keys        string // "Ctrl+Alt+T"; see the package doc
}

// Event is a press or release of a registered hotkey.
type Event struct {
	ID      string
	Pressed bool // false on release
	Time    time.Time
	// ActivationToken, when the desktop sends one, lets a Wayland
	// program raise its window in response.
	ActivationToken string
}

// Options configure Register. Nil means all defaults.
type Options struct {
	// AppID is the program's ID ("org.example.App").
	AppID string
	// Parent identifies the program's window for the desktop's
	// confirmation dialog ("wayland:<handle>" or "x11:<xid>"); empty is
	// fine.
	Parent string
}

// Errors.
var (
	ErrUnavailable = errors.New("hotkey: global shortcuts are not available")
	ErrBadKeys     = errors.New("hotkey: cannot parse keys")
	// ErrInUse means another program (or Windows itself, for many Win+
	// keys) already holds the key combination. Register returns it
	// wrapped with the keys, on Windows (ERROR_HOTKEY_ALREADY_REGISTERED),
	// and on macOS for keys the program has registered already.
	ErrInUse = errors.New("hotkey: key combination already in use")
)

// Modifier bits.
type mods uint8

const (
	modCtrl mods = 1 << iota
	modAlt
	modShift
	modSuper
)

// combo is a parsed key combination.
type combo struct {
	mods mods
	key  string // canonical key name: "a", "1", "F5", "Space", ...
}

var keyAliases = map[string]string{
	"space": "Space", "tab": "Tab", "return": "Return", "enter": "Return",
	"escape": "Escape", "esc": "Escape", "backspace": "Backspace",
	"delete": "Delete", "del": "Delete", "insert": "Insert", "ins": "Insert",
	"home": "Home", "end": "End", "pageup": "PageUp", "pgup": "PageUp",
	"pagedown": "PageDown", "pgdn": "PageDown", "up": "Up", "down": "Down",
	"left": "Left", "right": "Right", "minus": "Minus", "-": "Minus",
	"equal": "Equal", "=": "Equal", "comma": "Comma", ",": "Comma",
	"period": "Period", ".": "Period", "slash": "Slash", "/": "Slash",
	"backslash": "Backslash", "\\": "Backslash", "semicolon": "Semicolon",
	";": "Semicolon", "apostrophe": "Apostrophe", "'": "Apostrophe",
	"grave": "Grave", "`": "Grave", "bracketleft": "BracketLeft", "[": "BracketLeft",
	"bracketright": "BracketRight", "]": "BracketRight",
}

func parse(s string) (combo, error) {
	var c combo
	parts := strings.Split(s, "+")
	// "Ctrl++" means Ctrl and the plus key, which isn't supported.
	for i, p := range parts {
		p = strings.TrimSpace(p)
		last := i == len(parts)-1
		switch strings.ToLower(p) {
		case "ctrl", "control":
			c.mods |= modCtrl
			continue
		case "alt", "option", "opt":
			c.mods |= modAlt
			continue
		case "shift":
			c.mods |= modShift
			continue
		case "super", "cmd", "command", "meta", "logo", "win":
			c.mods |= modSuper
			continue
		}
		if !last || p == "" {
			return combo{}, fmt.Errorf("%w %q", ErrBadKeys, s)
		}
		switch {
		case len(p) == 1 && (p[0] >= 'a' && p[0] <= 'z' || p[0] >= 'A' && p[0] <= 'Z'):
			c.key = strings.ToLower(p)
		case len(p) == 1 && p[0] >= '0' && p[0] <= '9':
			c.key = p
		case len(p) >= 2 && (p[0] == 'F' || p[0] == 'f') && isNum(p[1:]):
			n := 0
			fmt.Sscan(p[1:], &n)
			if n < 1 || n > 24 {
				return combo{}, fmt.Errorf("%w %q", ErrBadKeys, s)
			}
			c.key = fmt.Sprintf("F%d", n)
		default:
			k, ok := keyAliases[strings.ToLower(p)]
			if !ok {
				return combo{}, fmt.Errorf("%w %q", ErrBadKeys, s)
			}
			c.key = k
		}
	}
	if c.key == "" {
		return combo{}, fmt.Errorf("%w %q", ErrBadKeys, s)
	}
	return c, nil
}

func isNum(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}

// xkbNames maps canonical key names to XKB keysym names, for the XDG
// shortcuts format.
var xkbNames = map[string]string{
	"Space": "space", "Tab": "Tab", "Return": "Return", "Escape": "Escape",
	"Backspace": "BackSpace", "Delete": "Delete", "Insert": "Insert",
	"Home": "Home", "End": "End", "PageUp": "Page_Up", "PageDown": "Page_Down",
	"Up": "Up", "Down": "Down", "Left": "Left", "Right": "Right",
	"Minus": "minus", "Equal": "equal", "Comma": "comma", "Period": "period",
	"Slash": "slash", "Backslash": "backslash", "Semicolon": "semicolon",
	"Apostrophe": "apostrophe", "Grave": "grave", "BracketLeft": "bracketleft",
	"BracketRight": "bracketright",
}

// xdg formats the combination in the XDG shortcuts specification's
// syntax: "CTRL+ALT+t".
func (c combo) xdg() string {
	var b strings.Builder
	for _, m := range []struct {
		bit  mods
		name string
	}{{modCtrl, "CTRL"}, {modAlt, "ALT"}, {modShift, "SHIFT"}, {modSuper, "LOGO"}} {
		if c.mods&m.bit != 0 {
			b.WriteString(m.name + "+")
		}
	}
	if n, ok := xkbNames[c.key]; ok {
		b.WriteString(n)
	} else {
		b.WriteString(c.key)
	}
	return b.String()
}
