//go:build unix

package portal

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

// screenshotCall answers Screenshot and PickColor. The parent string
// picks the answer: "cancel" (code 1), "refuse" (code 2), "code7" (an
// undefined code), "remote" (a URI on another host), "nouri" (no uri),
// "color:<what>" for PickColor's colour value, else success.
func (f *fakePortal) screenshotCall(m *dbus.Message, vs []any) {
	parent, _ := vs[0].(string)
	opts, _ := vs[1].(map[string]any)
	f.mu.Lock()
	f.calls = append(f.calls, fakeCall{member: m.Member, parent: parent, opts: opts})
	f.mu.Unlock()
	token, _ := opts["handle_token"].(string)
	sender := strings.ReplaceAll(strings.TrimPrefix(m.Sender, ":"), ".", "_")
	handle := objPath + "/request/" + sender + "/" + token
	f.bus.ReplyValues(m, "o", handle)
	code := uint32(0)
	res := map[string]any{}
	switch parent {
	case "cancel":
		code = 1
	case "refuse":
		code = 2
	case "code7":
		code = 7
	case "remote":
		res["uri"] = "file://server/etc/passwd"
	case "opaque":
		res["uri"] = "file:shot.png"
	case "http":
		res["uri"] = "http://example.com/shot.png"
	case "nouri":
	case "hang":
		f.mu.Lock()
		f.pending[handle] = true
		f.mu.Unlock()
		return
	case "color:none":
	case "color:wide":
		res["color"] = dbus.Variant{Sig: "(ddd)", Value: []any{-0.5, 0.25, 1.5}}
	case "color:short":
		res["color"] = dbus.Variant{Sig: "(dd)", Value: []any{0.5, 0.25}}
	case "color:nan":
		res["color"] = dbus.Variant{Sig: "(ddd)", Value: []any{math.NaN(), 0.25, 0.5}}
	default:
		if m.Member == "PickColor" {
			res["color"] = dbus.Variant{Sig: "(ddd)", Value: []any{1.0, 0.5, 0.0}}
		} else {
			res["uri"] = "file:///tmp/Screenshot%20from%20now.png"
		}
	}
	f.bus.EmitValues(handle, ifRequest, "Response", "ua{sv}", code, res)
}

func TestScreenshot(t *testing.T) {
	startBus(t)
	f := newFakePortal(t)
	p, err := Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	ctx, cancel := context.WithTimeout(context.Background(), testutil.Scale(10*time.Second))
	defer cancel()

	path, err := p.Screenshot(ctx, &ScreenshotOptions{Parent: "x11:1a"})
	if err != nil || path != "/tmp/Screenshot from now.png" {
		t.Fatalf("Screenshot = %q, %v", path, err)
	}
	c := f.lastCall()
	if c.member != "Screenshot" || c.parent != "x11:1a" || c.opts["interactive"] != false {
		t.Errorf("call = %+v", c)
	}
	if _, ok := c.opts["modal"]; ok {
		t.Errorf("modal sent without NotModal: %v", c.opts)
	}

	if _, err := p.Screenshot(ctx, nil); err != nil {
		t.Errorf("nil options: %v", err)
	}
	if _, err := p.Screenshot(ctx, &ScreenshotOptions{Interactive: true, NotModal: true}); err != nil {
		t.Fatal(err)
	}
	c = f.lastCall()
	if c.opts["interactive"] != true || c.opts["modal"] != false {
		t.Errorf("options = %v", c.opts)
	}

	for parent, want := range map[string]error{"cancel": ErrCancelled, "refuse": ErrFailed, "code7": ErrFailed} {
		if _, err := p.Screenshot(ctx, &ScreenshotOptions{Parent: parent}); !errors.Is(err, want) {
			t.Errorf("%s: err = %v, want %v", parent, err, want)
		}
	}
	for _, parent := range []string{"remote", "opaque", "http", "nouri"} {
		if path, err := p.Screenshot(ctx, &ScreenshotOptions{Parent: parent}); err == nil {
			t.Errorf("%s: path %q accepted", parent, path)
		}
	}
}

func TestScreenshotContext(t *testing.T) {
	startBus(t)
	f := newFakePortal(t)
	p, err := Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if _, err := p.Screenshot(ctx, &ScreenshotOptions{Parent: "hang", Interactive: true}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
	// The dialog is closed when ctx ends.
	deadline := time.Now().Add(testutil.Scale(5 * time.Second))
	for {
		f.mu.Lock()
		n := len(f.closed)
		f.mu.Unlock()
		if n > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("request not closed")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestPickColor(t *testing.T) {
	startBus(t)
	f := newFakePortal(t)
	p, err := Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	ctx, cancel := context.WithTimeout(context.Background(), testutil.Scale(10*time.Second))
	defer cancel()

	r, g, b, err := p.PickColor(ctx, "wayland:abc")
	if err != nil || r != 1 || g != 0.5 || b != 0 {
		t.Fatalf("PickColor = %v %v %v, %v", r, g, b, err)
	}
	if c := f.lastCall(); c.member != "PickColor" || c.parent != "wayland:abc" {
		t.Errorf("call = %+v", c)
	}
	r, g, b, err = p.PickColor(ctx, "color:wide")
	if err != nil || r != 0 || g != 0.25 || b != 1 {
		t.Errorf("clamped = %v %v %v, %v", r, g, b, err)
	}
	for _, parent := range []string{"color:none", "color:short", "color:nan"} {
		if _, _, _, err := p.PickColor(ctx, parent); err == nil {
			t.Errorf("%s: no error", parent)
		}
	}
	if _, _, _, err := p.PickColor(ctx, "cancel"); !errors.Is(err, ErrCancelled) {
		t.Errorf("cancel: err = %v", err)
	}
}

func TestLocalPath(t *testing.T) {
	for uri, want := range map[string]string{
		"file:///home/a/b.png":                   "/home/a/b.png",
		"file://localhost/tmp/x%20y.png":         "/tmp/x y.png",
		"file://other/tmp/x.png":                 "",
		"file:x.png":                             "",
		"file:///tmp/a%00b":                      "",
		"":                                       "",
		"/tmp/x.png":                             "",
		"smb://host/x.png":                       "",
		"file:///tmp/a.png#x":                    "",
		"file:///tmp/a.png#":                     "",
		"file:///tmp/a.png?x=1":                  "",
		"file:///tmp/a.png?":                     "",
		"file://user@localhost/tmp/a.png":        "",
		"file:///tmp/../home/u/x.png":            "",
		"file:///tmp/a/./b.png":                  "",
		"file:///tmp/a%2F..%2F..%2Fetc%2Fpasswd": "",
		"file:///tmp/a%2fb.png":                  "",
		"file:///tmp/a%2Fb{c}.png":               "",
		"file:///tmp/a%2Fb|.png":                 "",
		"file:///tmp/b{c} d.png":                 "/tmp/b{c} d.png",
		"file:///tmp/..":                         "",
		"file:///tmp/x..y/.z.png":                "/tmp/x..y/.z.png",
	} {
		got, err := localPath(uri)
		if (err == nil) != (want != "") || got != want {
			t.Errorf("localPath(%q) = %q, %v; want %q", uri, got, err, want)
		}
	}
}
