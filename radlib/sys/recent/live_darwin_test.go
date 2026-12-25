//go:build darwin

package recent

// The live test of Add on macOS. NSDocumentController files recent items
// under the program's bundle identifier, so the test puts a copy of
// itself in a throwaway .app with an identifier of its own and runs that:
// one run adds, a second one (a new process) reads the list back from
// macOS, and the last one clears it. The list is that identifier's alone,
// so clearing it removes only what the test added. The test also reads the list's file
// in com.apple.sharedfilelist itself. The system's own list (the Apple
// menu's) has a length limit, so the test adds nothing unless that list
// has room for both its files. Run it in a graphical session with
// RADLIB_RECENT_LIVE=1.

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/objc"
)

const (
	liveBundleID = "org.example.radlib.recentlive"
	liveOut      = "RADLIB_RECENT_LIVE_CHILD" // the report's path
	liveStep     = "RADLIB_RECENT_LIVE_STEP"  // add, read or clear
	liveFiles    = "RADLIB_RECENT_LIVE_FILES"
	liveToken    = "RADLIB_RECENT_LIVE_TOKEN"
)

// liveReport is what the bundled copy saw.
type liveReport struct {
	Step, BundleID string
	Max            uint64   // maximumRecentDocumentCount
	Before, After  []string // the app's recent documents, as paths
	System         []string // the system-wide recent documents with the token
	SystemCount    int      // how many the system-wide list held before
	SystemNote     string
	Errors         []string
	Skip           string
}

func init() {
	if os.Getenv(liveOut) != "" {
		runtime.LockOSThread() // the main goroutine stays on the main thread
		liveChild = runLiveChild
	}
}

func runLiveChild() {
	out, step, token := os.Getenv(liveOut), os.Getenv(liveStep), os.Getenv(liveToken)
	r := liveReport{Step: step}
	write := func() {
		b, _ := json.MarshalIndent(r, "", "\t")
		if os.WriteFile(out+".tmp", b, 0o600) == nil {
			os.Rename(out+".tmp", out)
		}
	}
	time.AfterFunc(45*time.Second, func() { os.Exit(3) })
	defer write()
	if err := errors.Join(objc.Framework("AppKit"), objc.Framework("CoreGraphics")); err != nil {
		r.Errors = append(r.Errors, err.Error())
		return
	}
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	session, err := objc.CallFunc("CGSessionCopyCurrentDictionary")
	if err != nil || session == 0 {
		r.Skip = "no window server session"
		return
	}
	objc.CallFunc("CFRelease", session)
	objc.Class("NSApplication").Send("sharedApplication")
	r.BundleID = objc.Class("NSBundle").Send("mainBundle").Send("bundleIdentifier").GoString()
	if r.BundleID != liveBundleID {
		r.Errors = append(r.Errors, "not running from the test's bundle")
		return
	}
	dc := objc.Class("NSDocumentController").Send("sharedDocumentController")
	list := func() []string {
		var paths []string
		for _, u := range dc.Send("recentDocumentURLs").Items() {
			paths = append(paths, u.Send("path").GoString())
		}
		return paths
	}
	files := filepath.SplitList(os.Getenv(liveFiles))
	has := func(paths []string, file string) bool {
		return slices.ContainsFunc(paths, func(p string) bool { return filepath.Base(p) == filepath.Base(file) })
	}
	r.Max = dc.SendUint("maximumRecentDocumentCount")
	livePump(time.Second) // the list is read from a system service
	r.Before = list()
	switch step {
	case "add":
		if r.Max == 0 {
			r.Skip = "recent items are turned off (maximumRecentDocumentCount is 0)"
			return
		}
		if len(files) != 2 {
			r.Errors = append(r.Errors, "want two files")
			return
		}
		// A full list would drop the user's oldest entries for good. An
		// empty one cannot be told from one that is not readable.
		r.SystemCount = liveSystemCount()
		if r.SystemCount <= 0 || uint64(r.SystemCount)+uint64(len(files)) > r.Max {
			r.Skip = fmt.Sprintf("the system's recent documents list holds %d of %d: adding could drop the user's entries, or it cannot be read", r.SystemCount, r.Max)
			return
		}
		// On the main thread, and from another goroutine, which queues
		// the call to the main thread.
		if err := Add(context.Background(), files[0], nil); err != nil {
			r.Errors = append(r.Errors, err.Error())
		}
		done := make(chan error)
		go func() { done <- Add(context.Background(), files[1], nil) }()
		if err := <-done; err != nil {
			r.Errors = append(r.Errors, err.Error())
		}
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); {
			livePump(100 * time.Millisecond)
			if l := list(); has(l, files[0]) && has(l, files[1]) {
				break
			}
		}
		livePump(2 * time.Second) // let the service write it out
	case "clear":
		dc.Send("clearRecentDocuments:", objc.ID(0))
		livePump(3 * time.Second)
	}
	r.After = list()
	write() // keep the results should the older list API fail below
	r.System, r.SystemNote = liveSystemList(token, step == "clear")
}

// livePump turns the main run loop for d.
func livePump(d time.Duration) {
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		pool := objc.PoolPush()
		date := objc.Class("NSDate").Send("dateWithTimeIntervalSinceNow:", 0.02)
		objc.Class("NSRunLoop").Send("currentRunLoop").Send("runUntilDate:", date)
		objc.PoolPop(pool)
	}
}

// liveSystemCount returns the length of the system-wide recent documents
// list, or -1 when it cannot be read.
func liveSystemCount() int {
	if objc.Framework("CoreServices") != nil {
		return -1
	}
	kind := objc.Global("kLSSharedFileListRecentDocumentItems")
	if kind == 0 {
		return -1
	}
	list, err := objc.CallFunc("LSSharedFileListCreate", objc.ID(0), kind, objc.ID(0))
	if err != nil || list == 0 {
		return -1
	}
	defer objc.CallFunc("CFRelease", list)
	var seed uint32
	snap, err := objc.CallFunc("LSSharedFileListCopySnapshot", list, unsafe.Pointer(&seed))
	if err != nil || snap == 0 {
		return -1
	}
	defer objc.CallFunc("CFRelease", snap)
	n := len(objc.ID(snap).Items())
	runtime.KeepAlive(&seed)
	return n
}

// liveSystemList returns the entries of the system-wide recent documents
// list (the Apple menu's) whose name holds token, and removes them if
// remove is set. It uses the old LSSharedFileList functions.
func liveSystemList(token string, remove bool) (found []string, note string) {
	if token == "" || objc.Framework("CoreServices") != nil {
		return nil, "CoreServices not loaded"
	}
	kind := objc.Global("kLSSharedFileListRecentDocumentItems")
	if kind == 0 {
		return nil, "no kLSSharedFileListRecentDocumentItems"
	}
	list, err := objc.CallFunc("LSSharedFileListCreate", objc.ID(0), kind, objc.ID(0))
	if err != nil || list == 0 {
		return nil, "LSSharedFileListCreate gave nothing"
	}
	defer objc.CallFunc("CFRelease", list)
	var seed uint32
	snap, err := objc.CallFunc("LSSharedFileListCopySnapshot", list, unsafe.Pointer(&seed))
	if err != nil || snap == 0 {
		return nil, "no snapshot"
	}
	defer objc.CallFunc("CFRelease", snap)
	items := objc.ID(snap).Items()
	for _, item := range items {
		// Only the names are read: resolving an entry would touch the
		// user's own files and disks.
		n, err := objc.CallFunc("LSSharedFileListItemCopyDisplayName", item)
		if err != nil || n == 0 {
			continue
		}
		p := objc.ID(n).GoString()
		objc.CallFunc("CFRelease", n)
		if !strings.Contains(p, token) {
			continue
		}
		found = append(found, p)
		if remove {
			if st, err := objc.CallFunc("LSSharedFileListItemRemove", list, item); err != nil || int32(st) != 0 {
				note += "remove failed; "
			}
		}
	}
	runtime.KeepAlive(&seed)
	return found, note + "read"
}

func TestLiveRecentDarwin(t *testing.T) {
	if os.Getenv("RADLIB_RECENT_LIVE") != "1" {
		t.Skip("set RADLIB_RECENT_LIVE=1 to add to the real recent-files list")
	}
	var home string
	for _, kv := range liveEnv {
		if v, ok := strings.CutPrefix(kv, "HOME="); ok {
			home = v
		}
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	program, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	var rnd [6]byte
	rand.Read(rnd[:])
	token := "radlib-recent-live-" + hex.EncodeToString(rnd[:])

	dir := t.TempDir()
	app := filepath.Join(dir, "RadlibRecentLive.app")
	bin := filepath.Join(app, "Contents", "MacOS", "recentlive")
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, program, 0o755); err != nil {
		t.Fatal(err)
	}
	plist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>` + liveBundleID + `</string>
<key>CFBundleName</key><string>RadlibRecentLive</string>
<key>CFBundleExecutable</key><string>recentlive</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>LSUIElement</key><true/>
</dict></plist>
`
	if err := os.WriteFile(filepath.Join(app, "Contents", "Info.plist"), []byte(plist), 0o644); err != nil {
		t.Fatal(err)
	}
	if b, err := exec.Command("codesign", "--force", "-s", "-", app).CombinedOutput(); err != nil {
		t.Logf("codesign: %v: %s", err, b)
	}
	files := []string{filepath.Join(dir, token+"-main.txt"), filepath.Join(dir, token+"-queued.txt")}
	for _, f := range files {
		if err := os.WriteFile(f, []byte("radlib live test\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	run := func(step string) (liveReport, error) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		out := filepath.Join(dir, step+".json")
		os.Remove(out)
		cmd := exec.CommandContext(ctx, bin)
		cmd.Env = append(slices.Clone(liveEnv), liveOut+"="+out, liveStep+"="+step,
			liveToken+"="+token, liveFiles+"="+strings.Join(files, string(os.PathListSeparator)))
		msg, runErr := cmd.CombinedOutput()
		var r liveReport
		b, err := os.ReadFile(out)
		if err == nil {
			err = json.Unmarshal(b, &r)
		}
		if err != nil {
			return r, errors.Join(err, runErr, errors.New(string(msg)))
		}
		t.Logf("%s run: %s", step, b)
		if runErr != nil {
			t.Logf("%s run ended with %v: %s", step, runErr, msg)
		}
		return r, nil
	}

	// The list's own files, named after the bundle identifier.
	lists := filepath.Join(home, "Library", "Application Support", "com.apple.sharedfilelist",
		"com.apple.LSSharedFileList.ApplicationRecentDocuments")
	listFiles := func() ([]string, error) {
		ents, err := os.ReadDir(lists)
		var out []string
		for _, e := range ents {
			if strings.HasPrefix(strings.ToLower(e.Name()), liveBundleID+".sfl") {
				out = append(out, filepath.Join(lists, e.Name()))
			}
		}
		return out, err
	}
	t.Cleanup(func() {
		r, err := run("clear")
		switch {
		case err != nil:
			t.Errorf("clearing the list: %v", err)
		case r.Skip == "" && len(r.After) != 0:
			t.Errorf("the list still holds %q after clearRecentDocuments:", r.After)
		case r.Skip == "" && r.SystemNote != "read":
			t.Errorf("the system's list may still name the test files (%s): look in the Apple menu", r.SystemNote)
		}
		// Only this test uses the identifier, so the files are all its own.
		left, err := listFiles()
		if err != nil {
			t.Logf("list files: %v", err)
		}
		for _, f := range left {
			if err := os.Remove(f); err != nil {
				t.Logf("remove: %v", err)
			}
		}
		exec.Command("/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister", "-u", app).Run()
	})

	has := func(paths []string, file string) bool {
		want, err := os.Stat(file)
		return err == nil && slices.ContainsFunc(paths, func(p string) bool {
			got, err := os.Stat(p)
			return err == nil && os.SameFile(want, got)
		})
	}
	added, err := run("add")
	if err != nil {
		t.Fatal(err)
	}
	if added.Skip != "" {
		t.Skip(added.Skip)
	}
	for _, e := range added.Errors {
		t.Error(e)
	}
	for _, f := range files {
		if !has(added.After, f) {
			t.Errorf("after Add, NSDocumentController does not list %s", filepath.Base(f))
		}
	}
	again, err := run("read")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if !has(again.After, f) {
			t.Errorf("a new process does not find %s in the app's recent documents", filepath.Base(f))
		}
	}

	// Read the file ourselves: the bookmarks in it hold the file names.
	// The service writes it a little after the change.
	var (
		found   []string
		missing []string
	)
	for stop := time.Now().Add(15 * time.Second); ; time.Sleep(500 * time.Millisecond) {
		found, err = listFiles()
		var all []byte
		for _, f := range found {
			data, rerr := os.ReadFile(f)
			if rerr != nil {
				err = rerr
				continue
			}
			all = append(all, data...)
		}
		missing = nil
		for _, f := range files {
			if !bytes.Contains(all, []byte(filepath.Base(f))) {
				missing = append(missing, filepath.Base(f))
			}
		}
		if len(missing) == 0 || errors.Is(err, fs.ErrPermission) || time.Now().After(stop) {
			break
		}
	}
	switch {
	case errors.Is(err, fs.ErrPermission):
		t.Log("not allowed to read com.apple.sharedfilelist (needs Full Disk Access): skipped")
	case err != nil:
		t.Logf("com.apple.sharedfilelist: %v: skipped", err)
	case len(found) == 0:
		t.Logf("no list file for %s: macOS may keep it elsewhere: skipped", liveBundleID)
	case len(missing) > 0:
		t.Errorf("the list file %q does not name %q", found, missing)
	default:
		t.Logf("%s names both files", filepath.Base(found[0]))
	}
}
