//go:build darwin

package notify

import (
	"context"
	"errors"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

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
	bundled := objc.Class("NSBundle").Send("mainBundle").Send("bundleIdentifier") != 0
	if bundled && objc.Framework("UserNotifications") == nil {
		center := objc.Class("UNUserNotificationCenter").Send("currentNotificationCenter")
		if center != 0 {
			// alert | sound | badge. The answer comes to a completion
			// block; the no-op block ignores it, and an unauthorised
			// program's notifications are simply not shown.
			center.Send("requestAuthorizationWithOptions:completionHandler:", uintptr(7), objc.NoopBlock())
			return &macUN{center: center.Retain()}, MacOS, nil
		}
	}
	return &macScript{}, MacOS, nil
}

// macUN uses the UserNotifications framework, which needs an .app
// bundle with a bundle identifier. Clicks are not reported: they would
// need a delegate, which sys/ffi can't provide; macOS brings the program
// to the front instead.
type macUN struct {
	center objc.ID
	mu     sync.Mutex
	files  map[string]string // attachment temp files by notification ID
}

func (m *macUN) send(ctx context.Context, id string, n *Notification) error {
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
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
		return errors.New("notify: could not make the request")
	}
	m.center.Send("addNotificationRequest:withCompletionHandler:", req, objc.ID(0))
	return nil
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
	m.mu.Lock()
	if p := m.files[id]; p != "" {
		os.Remove(p)
		delete(m.files, id)
	}
	m.mu.Unlock()
	return nil
}

func (m *macUN) capabilities(context.Context) ([]string, error) {
	return []string{"body", "icon-static", "sound", "persistence"}, nil
}

func (m *macUN) close() error {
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
