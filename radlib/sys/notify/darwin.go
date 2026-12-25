//go:build darwin

package notify

import (
	"context"
	"errors"
	"fmt"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radlib/sys/objc"
)

func open(_ context.Context, o Options, emit func(Event)) (backend, Backend, error) {
	if o.Backend != "" && o.Backend != MacOS {
		return nil, "", ErrUnavailable
	}
	if err := objc.Load(); err != nil {
		return nil, "", ErrUnavailable
	}
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	bundle := objc.Class("NSBundle").Send("mainBundle")
	bundled := bundle.Send("bundleIdentifier") != 0
	if bundled && objc.Framework("UserNotifications") == nil {
		center := objc.Class("UNUserNotificationCenter").Send("currentNotificationCenter")
		if center != 0 {
			// alert | sound | badge. New does not wait for the reply:
			// macOS may be asking the user, and Send looks at it.
			perm := newPermission(bundle.Send("bundlePath").GoString())
			block, err := newBlock(func(a *ffi.CallbackArgs) {
				perm.answer(uint8(a.Int(1)) != 0, readNSError(objc.ID(a.Int(2))))
			})
			if err != nil {
				return nil, "", fmt.Errorf("%w: %w", ErrUnavailable, err)
			}
			m := &macUN{center: center.Retain(), perm: perm, token: newMacToken()}
			// Before the request: macOS may have a click ready.
			m.listen(emit)
			center.Send("requestAuthorizationWithOptions:completionHandler:", uintptr(7), block)
			return m, MacOS, nil
		}
	}
	return &macScript{}, MacOS, nil
}

// macUN uses the UserNotifications framework, which needs an .app
// bundle with a bundle identifier. Clicks come through the center's
// delegate (delegate_darwin.go).
type macUN struct {
	center objc.ID
	perm   *permission
	token  string // marks this Notifier's notifications
	mu     sync.Mutex
	files  map[string]string // attachment temp files by notification ID
}

func (m *macUN) send(ctx context.Context, id string, n *Notification) error {
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	err := m.perm.send(ctx, m.status, func() (<-chan *nsError, error) {
		var buttons macButtons
		if m.listening() {
			buttons = macButtonsOf(n.Actions)
			if err := m.register(ctx, buttons); err != nil {
				return nil, err
			}
		}
		return m.add(id, n, buttons.category)
	})
	if err != nil && ctx.Err() == nil { // after a timeout macOS may still show it
		m.removeFile(id)
	}
	return err
}

// status asks macOS whether the program may notify.
func (m *macUN) status() (<-chan int, error) {
	ch := make(chan int, 1)
	block, err := newBlock(func(a *ffi.CallbackArgs) {
		ch <- int(objc.ID(a.Int(1)).Send("authorizationStatus"))
	})
	if err != nil {
		return nil, err
	}
	m.center.Send("getNotificationSettingsWithCompletionHandler:", block)
	return ch, nil
}

// add hands the notification to macOS, which answers with nil or why
// not. category names the registered set of buttons to show, if any. The
// caller holds an autorelease pool.
func (m *macUN) add(id string, n *Notification, category string) (<-chan *nsError, error) {
	content := objc.New("UNMutableNotificationContent")
	defer content.Release()
	content.Send("setTitle:", objc.String(n.Title))
	if n.Body != "" {
		content.Send("setBody:", objc.String(n.Body))
	}
	if !n.Silent {
		content.Send("setSound:", objc.Class("UNNotificationSound").Send("defaultSound"))
	}
	if n.Category != "" {
		content.Send("setThreadIdentifier:", objc.String(n.Category))
	}
	content.Send("setUserInfo:", objc.Class("NSDictionary").Send("dictionaryWithObject:forKey:",
		objc.String(m.token), objc.String(macTokenKey)))
	if category != "" {
		content.Send("setCategoryIdentifier:", objc.String(category))
	}
	if n.Urgency == Critical && content.RespondsTo("setInterruptionLevel:") {
		content.Send("setInterruptionLevel:", uintptr(2)) // time-sensitive
	}
	if n.Image != nil {
		if path, err := writeTemp(n); err == nil {
			att := objc.Class("UNNotificationAttachment").Send("attachmentWithIdentifier:URL:options:error:",
				objc.String(id), objc.FileURL(path), objc.ID(0), uintptr(0))
			if att != 0 {
				content.Send("setAttachments:", objc.Class("NSArray").Send("arrayWithObject:", att))
			}
			m.mu.Lock()
			if m.files == nil {
				m.files = map[string]string{}
			}
			if old := m.files[id]; old != "" && old != path {
				os.Remove(old)
			}
			m.files[id] = path
			m.mu.Unlock()
		}
	}
	req := objc.Class("UNNotificationRequest").Send("requestWithIdentifier:content:trigger:", objc.String(id), content, objc.ID(0))
	if req == 0 {
		return nil, errors.New("notify: could not make the request")
	}
	ch := make(chan *nsError, 1)
	block, err := newBlock(func(a *ffi.CallbackArgs) { ch <- readNSError(objc.ID(a.Int(1))) })
	if err != nil {
		return nil, err
	}
	m.center.Send("addNotificationRequest:withCompletionHandler:", req, block)
	return ch, nil
}

func writeTemp(n *Notification) (string, error) {
	f, err := os.CreateTemp("", "notify-*.png")
	if err != nil {
		return "", err
	}
	defer f.Close()
	if err := png.Encode(f, n.Image); err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return filepath.Abs(f.Name())
}

func (m *macUN) withdraw(ctx context.Context, id string) error {
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	ids := objc.Class("NSArray").Send("arrayWithObject:", objc.String(id))
	m.center.Send("removeDeliveredNotificationsWithIdentifiers:", ids)
	m.center.Send("removePendingNotificationRequestsWithIdentifiers:", ids)
	m.removeFile(id)
	return nil
}

// removeFile removes the notification's attachment file, if one is left.
func (m *macUN) removeFile(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p := m.files[id]; p != "" {
		os.Remove(p)
		delete(m.files, id)
	}
}

func (m *macUN) capabilities(context.Context) ([]string, error) {
	c := []string{"body", "icon-static", "sound", "persistence"}
	if m.listening() {
		c = append(c, "actions")
	}
	return c, nil
}

func (m *macUN) close() error {
	m.stopListening()
	m.center.Release()
	return nil
}

// macScript shows notifications with AppleScript, which works from any
// executable but can't withdraw them or report clicks; macOS shows them
// as coming from Script Editor.
type macScript struct{}

func (macScript) send(ctx context.Context, id string, n *Notification) error {
	return runAppleScript(ctx, macScriptSource(n)).Run()
}

// runAppleScript returns the command that runs script. The script goes in
// on standard input: other users can see a process's arguments.
func runAppleScript(ctx context.Context, script string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "osascript", "-")
	cmd.Stdin = strings.NewReader(script)
	return cmd
}

// appleString returns s as an AppleScript string literal.
func appleString(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

func macScriptSource(n *Notification) string {
	script := "display notification " + appleString(n.Body) + " with title " + appleString(n.Title)
	if !n.Silent {
		sound := n.Sound
		if sound == "" {
			sound = "default"
		}
		script += " sound name " + appleString(sound)
	}
	return script
}

func (macScript) withdraw(context.Context, string) error { return errors.ErrUnsupported }

func (macScript) capabilities(context.Context) ([]string, error) {
	return []string{"body", "sound"}, nil
}

func (macScript) close() error { return nil }
