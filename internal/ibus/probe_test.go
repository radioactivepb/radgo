package ibus

import (
	"context"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/v2/sys/dbus"
)

// evdev key codes (X keycode minus 8) of the US letters.
var letterCodes = map[byte]uint32{
	'q': 16, 'w': 17, 'e': 18, 'r': 19, 't': 20, 'y': 21, 'u': 22, 'i': 23, 'o': 24, 'p': 25,
	'a': 30, 's': 31, 'd': 32, 'f': 33, 'g': 34, 'h': 35, 'j': 36, 'k': 37, 'l': 38,
	'z': 44, 'x': 45, 'c': 46, 'v': 47, 'b': 48, 'n': 49, 'm': 50,
}

// probeKey turns one word of RADUI_IBUS_KEYS into keyval, keycode and
// state: a lowercase letter, space, Return, BackSpace, Escape, Tab, with
// an optional C- (Control) or S- (Shift) prefix.
func probeKey(w string) (keyval, code, state uint32, ok bool) {
	for {
		if r, found := strings.CutPrefix(w, "C-"); found {
			state |= 4
			w = r
		} else if r, found := strings.CutPrefix(w, "S-"); found {
			state |= 1
			w = r
		} else {
			break
		}
	}
	switch w {
	case "space":
		return 0x20, 57, state, true
	case "Return":
		return 0xff0d, 28, state, true
	case "BackSpace":
		return 0xff08, 14, state, true
	case "Escape":
		return 0xff1b, 1, state, true
	case "Tab":
		return 0xff09, 15, state, true
	}
	if len(w) == 1 {
		if c, found := letterCodes[w[0]]; found {
			return uint32(w[0]), c, state, true
		}
	}
	return 0, 0, 0, false
}

func describe(m *dbus.Message) string {
	kind := map[byte]string{dbus.MethodCall: "call", dbus.MethodReturn: "return", dbus.Error: "error", dbus.Signal: "signal"}[m.Type]
	s := fmt.Sprintf("%s sender=%q serial=%d reply_serial=%d path=%q iface=%q member=%q sig=%q", kind, m.Sender, m.Serial, m.ReplySerial, m.Path, m.Iface, m.Member, m.Sig)
	if m.ErrorName != "" {
		s += fmt.Sprintf(" error=%q", m.ErrorName)
	}
	if vs, err := m.Values(); err == nil {
		s += fmt.Sprintf(" values=%v", vs)
	}
	return s + " body=" + hex.EncodeToString(m.Body)
}

// TestProbe is check 101 of docs/desktop-testing.md: it talks to the real
// IBus or Fcitx5 of the session, types RADUI_IBUS_KEYS (default
// "n i h o n space Return") into a new input context and logs every
// message read, with its sender and body, and every event. Run only with
// RADUI_IBUS_PROBE=1.
func TestProbe(t *testing.T) {
	if os.Getenv("RADUI_IBUS_PROBE") != "1" {
		t.Skip("set RADUI_IBUS_PROBE=1 to talk to the session's input method (check 101)")
	}
	keys := os.Getenv("RADUI_IBUS_KEYS")
	if keys == "" {
		keys = "n i h o n space Return"
	}
	t.Logf("DISPLAY=%q WAYLAND_DISPLAY=%q IBUS_ADDRESS=%q XMODIFIERS=%q", os.Getenv("DISPLAY"), os.Getenv("WAYLAND_DISPLAY"), os.Getenv("IBUS_ADDRESS"), os.Getenv("XMODIFIERS"))
	// The machine id is left out of the log, which goes on the issue.
	redact := func(s string) string {
		if id := machineID(realEnv); id != "" {
			s = strings.ReplaceAll(s, id, "<machine-id>")
		}
		return s
	}
	t.Logf("address file: %q", redact(AddressFile()))
	for _, tg := range Targets() {
		tg.From = redact(tg.From)
		t.Logf("target: %+v", tg)
	}
	start := time.Now()
	wake := make(chan struct{}, 1)
	opts := Options{
		Wake: func() {
			select {
			case wake <- struct{}{}:
			default:
			}
		},
		CallTimeout: 2 * time.Second, // the 500 ms default is also timed below
		Trace: func(m *dbus.Message) {
			t.Logf("%7.1fms read: %s", float64(time.Since(start).Microseconds())/1000, describe(m))
		},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	c, err := Connect(ctx, opts)
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	t.Logf("connected in %v: context %q, owner %q", time.Since(start), c.Path(), c.Owner())

	var preedit, commits []string
	slowest := time.Duration(0)
	wait := func(tok Token, what string) {
		t.Helper()
		sent := time.Now()
		end := time.After(3 * time.Second)
		for {
			for _, e := range c.Events(nil) {
				t.Logf("%7.1fms event: %+v", float64(time.Since(start).Microseconds())/1000, e)
				switch e.Kind {
				case Preedit:
					preedit = append(preedit, e.Text)
				case Commit:
					commits = append(commits, e.Text)
				case Closed:
					t.Fatalf("connection ended: %v", e.Err)
				case Reply:
					if e.Token == tok {
						if d := time.Since(sent); d > slowest {
							slowest = d
						}
						t.Logf("%s answered in %v (handled=%v, err=%v)", what, time.Since(sent), e.Handled, e.Err)
						return
					}
				}
			}
			select {
			case <-end:
				t.Fatalf("no answer to %s in 3 s", what)
			case <-wake:
			}
		}
	}
	call := func(what string, tok Token, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		wait(tok, what)
	}
	tok, err := c.FocusIn()
	call("FocusIn", tok, err)
	tok, err = c.SetCursorLocation(200, 200, 1, 20)
	call("SetCursorLocation", tok, err)
	for _, w := range strings.Fields(keys) {
		kv, kc, st, ok := probeKey(w)
		if !ok {
			t.Fatalf("unknown key %q in RADUI_IBUS_KEYS", w)
		}
		tok, err = c.ProcessKey(kv, kc, st)
		call("press "+w, tok, err)
		tok, err = c.ProcessKey(kv, kc, st|ReleaseMask)
		call("release "+w, tok, err)
	}
	time.Sleep(300 * time.Millisecond)
	tok, err = c.FocusOut()
	call("FocusOut", tok, err)
	t.Logf("SUMMARY: preedits %q; commits %q; slowest answer %v (limit in the app: %v)", preedit, commits, slowest, DefaultCallTimeout)
}
