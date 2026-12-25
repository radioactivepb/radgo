package notify

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/objc"
)

// bundleReport is what the bundled copy of the test program saw.
type bundleReport struct {
	Backend    Backend
	NewError   string
	SendError  string
	Permission bool // SendError matches fs.ErrPermission
	Missing    bool // SendError matches ErrUnavailable
	SendMillis int64

	// What macOS itself says, for the log.
	Status     int    // UNAuthorizationStatus
	Replied    bool   // to the permission request
	Granted    bool   // in that reply
	ReplyError string // in that reply
	AddError   string // adding without looking at the status first
	Problem    string
}

func init() { bundleChild = runBundleChild }

func runBundleChild(out string) {
	var r bundleReport
	write := func() {
		b, _ := json.MarshalIndent(r, "", "\t")
		if os.WriteFile(out+".tmp", b, 0o600) == nil {
			os.Rename(out+".tmp", out)
		}
	}
	time.AfterFunc(time.Minute, func() { os.Exit(1) })
	defer write()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	n, err := New(ctx, &Options{AppName: "radlib notify test"})
	if err != nil {
		r.NewError = err.Error()
		return
	}
	defer n.Close()
	r.Backend = n.Backend()
	msg := Notification{Title: "radlib test", Body: "You can dismiss this.", Silent: true,
		Actions: []Action{{ID: "ok", Label: "OK"}}}
	start := time.Now()
	id, err := n.Send(ctx, msg)
	defer n.Withdraw(ctx, id)
	r.SendMillis = time.Since(start).Milliseconds()
	if err != nil {
		r.SendError = err.Error()
		r.Permission = errors.Is(err, fs.ErrPermission)
		r.Missing = errors.Is(err, ErrUnavailable)
	}
	m, ok := n.b.(*macUN)
	if !ok {
		r.Problem = "not the UserNotifications route: the program has no bundle identifier"
		return
	}
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	sc, err := m.status()
	if err == nil {
		r.Status, err = await(ctx, sc)
	}
	if err != nil {
		r.Problem = err.Error()
		return
	}
	select {
	case <-m.perm.done:
		r.Replied, r.Granted = true, m.perm.granted
		if e := m.perm.err; e != nil {
			r.ReplyError = macError(e).Error()
		}
	default:
	}
	ac, err := m.add("direct", &msg, "")
	var e *nsError
	if err == nil {
		e, err = await(ctx, ac)
	}
	switch {
	case err != nil:
		r.AddError = "no answer: " + err.Error()
	case e != nil:
		r.AddError = macError(e).Error()
	}
	m.withdraw(ctx, "direct")
}

// TestBundleSendE2E packs this test program into an ad hoc signed .app,
// starts it with open, and checks that Send there returns an error unless
// macOS lets the program notify (#447). Run on a Mac with RADUI_E2E=1.
// Nobody has to click anything.
func TestBundleSendE2E(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" {
		t.Skip("set RADUI_E2E=1 to start a test .app")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	program, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	app := filepath.Join(dir, "RadlibNotifyTest.app")
	if err := os.MkdirAll(filepath.Join(app, "Contents", "MacOS"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(app, "Contents", "MacOS", "notifytest"), program, 0o755); err != nil {
		t.Fatal(err)
	}
	plist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>org.example.radlib.notifytest</string>
<key>CFBundleName</key><string>RadlibNotifyTest</string>
<key>CFBundleExecutable</key><string>notifytest</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>LSUIElement</key><true/>
</dict></plist>
`
	if err := os.WriteFile(filepath.Join(app, "Contents", "Info.plist"), []byte(plist), 0o644); err != nil {
		t.Fatal(err)
	}
	run := func(name string, args ...string) {
		t.Helper()
		if b, err := exec.Command(name, args...).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v: %s", name, err, b)
		}
	}
	run("codesign", "--force", "-s", "-", app)
	t.Cleanup(func() { // forget the app that is about to be deleted
		exec.Command("/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister", "-u", app).Run()
	})
	out := filepath.Join(dir, "report.json")
	run("open", "-n", "-g", app, "--args", bundleFlag, out)
	var data []byte
	for end := time.Now().Add(90 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		if data, err = os.ReadFile(out); err == nil {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the app wrote no report")
		}
	}
	t.Logf("report:\n%s", data)
	var r bundleReport
	if err := json.Unmarshal(data, &r); err != nil {
		t.Fatal(err)
	}
	if r.NewError != "" || r.Problem != "" || r.Backend != MacOS {
		t.Fatalf("New: %q, backend %q, %s", r.NewError, r.Backend, r.Problem)
	}
	if r.SendMillis > 5000 {
		t.Errorf("Send took %d ms", r.SendMillis)
	}
	switch {
	case r.Status > unDenied: // macOS lets it notify
		if r.SendError != "" {
			t.Errorf("status %d, yet Send: %s", r.Status, r.SendError)
		}
	case r.SendError == "":
		t.Errorf("status %d: macOS shows nothing, yet Send returned no error", r.Status)
	case !r.Missing:
		t.Errorf("Send's error does not match ErrUnavailable: %s", r.SendError)
	case r.Status == unDenied && !r.Permission:
		t.Errorf("status denied, yet Send's error does not match fs.ErrPermission: %s", r.SendError)
	}
}
