//go:build unix && !darwin

package install

import (
	"context"
	"encoding/json"
	"errors"
	"image"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"testing/fstest"
	"time"

	"git.radon.win/radon/radgo/radlib/encoding/desktopentry"
	"git.radon.win/radon/radgo/radlib/sys/assoc"
	"git.radon.win/radon/radgo/radlib/sys/dirs"
)

const testID = "org.example.Pad"

type fixture struct {
	home, data, bin, src string
}

// setup points every folder at a temporary home and makes a fake
// downloaded AppImage. Nothing is written outside t.TempDir.
func setup(t *testing.T, appImage bool) *fixture {
	t.Helper()
	home := t.TempDir()
	f := &fixture{home: home, data: filepath.Join(home, ".local", "share"), bin: filepath.Join(home, ".local", "bin")}
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", f.data)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_DIRS", filepath.Join(home, "sys-share"))
	t.Setenv("PATH", t.TempDir()) // no update-desktop-database
	dl := filepath.Join(home, "Downloads")
	os.MkdirAll(dl, 0o755)
	f.src = filepath.Join(dl, "Pad-1.0-x86_64.AppImage")
	if !appImage {
		f.src = filepath.Join(dl, "pad-1.0", "pad")
		os.MkdirAll(filepath.Dir(f.src), 0o755)
	}
	if err := os.WriteFile(f.src, []byte("#!/bin/sh\necho pad\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := sys
	t.Cleanup(func() { sys = old })
	sys.elevated = func() bool { return false }
	sys.managed = func() string { return "" }
	sys.dirs = dirs.Default
	sys.source = func() (string, bool, error) { return f.src, appImage, nil }
	return f
}

func (f *fixture) app() App {
	return App{
		ID: testID, Name: "Pad", Version: "1.0", Summary: "Edits text",
		Categories: []string{"Utility", "TextEditor"},
		Types: assoc.Types{Schemes: []string{"pad"}, Files: []assoc.FileType{{
			MIME: "application/x-pad", Patterns: []string{"*.pad"}, Description: "Pad note",
		}}},
		Icon: icon,
	}
}

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

func readRec(t *testing.T, f *fixture) *record {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(f.data, "radlib-install", testID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var r record
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	return &r
}

func writeRec(t *testing.T, f *fixture, r *record) {
	t.Helper()
	b, _ := json.Marshal(r)
	if err := os.WriteFile(filepath.Join(f.data, "radlib-install", testID+".json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestInstallUninstallAppImage(t *testing.T) {
	f := setup(t, true)
	ctx := context.Background()
	inst, err := Install(ctx, &Options{App: f.app(), Command: "pad"})
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(f.data, testID)
	target := filepath.Join(dir, testID+".AppImage")
	if inst.Dir != dir || inst.Target != target {
		t.Errorf("Installation = %+v", inst)
	}
	if exists(f.src) {
		t.Error("the downloaded AppImage was not moved")
	}
	if fi, err := os.Stat(target); err != nil || fi.Mode().Perm()&0o100 == 0 {
		t.Errorf("target: %v %v", fi, err)
	}
	desktop := filepath.Join(f.data, "applications", testID+".desktop")
	b, err := os.ReadFile(desktop)
	if err != nil {
		t.Fatal(err)
	}
	df, err := desktopentry.ParseBytes(b)
	if err != nil {
		t.Fatal(err)
	}
	g := df.Group("Desktop Entry")
	if v, _ := g.Get("Exec"); v != target+" %U" {
		t.Errorf("Exec = %q", v)
	}
	if v, _ := g.Get("TryExec"); v != target {
		t.Errorf("TryExec = %q", v)
	}
	if !g.Bool("X-Radlib-Install") || !slices.Contains(g.Strings("MimeType"), "application/x-pad") || !slices.Contains(g.Strings("MimeType"), "x-scheme-handler/pad") {
		t.Errorf("desktop file:\n%s", b)
	}
	if v, _ := g.Get("Icon"); v != testID {
		t.Errorf("Icon = %q", v)
	}
	if p, err := exec.LookPath("desktop-file-validate"); err == nil {
		if out, err := exec.Command(p, desktop).CombinedOutput(); err != nil {
			t.Errorf("desktop-file-validate: %v\n%s", err, out)
		}
	}
	for _, n := range iconSizes {
		if !exists(filepath.Join(f.data, "icons", "hicolor", itoa(n)+"x"+itoa(n), "apps", testID+".png")) {
			t.Errorf("icon %d missing", n)
		}
	}
	if l, err := os.Readlink(filepath.Join(f.bin, "pad")); err != nil || l != target {
		t.Errorf("command link: %q %v", l, err)
	}
	r := readRec(t, f)
	if r.State != stateInstalled || r.Types == nil || r.Installed.IsZero() {
		t.Errorf("record: %+v", r)
	}
	for _, e := range r.Files {
		if e.SHA256 == "" && e.Link == "" {
			t.Errorf("unfinished entry %s", e.Path)
		}
	}
	if fi, _ := os.Stat(filepath.Join(f.data, "radlib-install", testID+".json")); fi.Mode().Perm() != 0o600 {
		t.Errorf("record mode %v", fi.Mode())
	}
	found, err := Find(testID)
	if err != nil || found == nil || found.Target != target || found.Partial || found.Running {
		t.Fatalf("Find = %+v, %v", found, err)
	}
	mimeapps := filepath.Join(f.home, ".config", "mimeapps.list")
	if b, _ := os.ReadFile(mimeapps); !strings.Contains(string(b), testID+".desktop") {
		t.Errorf("mimeapps.list has no default:\n%s", b)
	}

	if err := Uninstall(ctx, testID, nil); err != nil {
		t.Fatal(err)
	}
	for _, p := range append([]string{dir, desktop, filepath.Join(f.bin, "pad"), filepath.Join(f.data, "icons", "hicolor", "48x48"), filepath.Join(f.data, "radlib-install", testID+".json")}, r.Dirs...) {
		if exists(p) {
			t.Errorf("%s left after Uninstall", p)
		}
	}
	for _, p := range []string{filepath.Join(f.data, "applications"), filepath.Join(f.data, "icons", "hicolor"), f.bin} {
		if !exists(p) {
			t.Errorf("root %s removed", p)
		}
	}
	if b, _ := os.ReadFile(mimeapps); strings.Contains(string(b), testID) {
		t.Errorf("mimeapps.list still names the app:\n%s", b)
	}
	if found, err := Find(testID); found != nil || err != nil {
		t.Errorf("Find after Uninstall = %+v, %v", found, err)
	}
	if err := Uninstall(ctx, testID, nil); !errors.Is(err, ErrNotInstalled) {
		t.Errorf("second Uninstall: %v", err)
	}
}

func itoa(n int) string { return fmtInt(n) }

func fmtInt(n int) string {
	if n < 10 {
		return string(rune('0' + n))
	}
	return fmtInt(n/10) + string(rune('0'+n%10))
}

func TestKeepSourceAndTarball(t *testing.T) {
	f := setup(t, true)
	if _, err := Install(context.Background(), &Options{App: App{ID: testID, Name: "Pad"}, KeepSource: true}); err != nil {
		t.Fatal(err)
	}
	if !exists(f.src) {
		t.Error("KeepSource: the AppImage was moved")
	}
	if err := Uninstall(context.Background(), testID, nil); err != nil {
		t.Fatal(err)
	}

	f = setup(t, false)
	files := fstest.MapFS{
		"share/pad/help.txt": {Data: []byte("help"), Mode: 0o644},
		"lib/helper":         {Data: []byte("#!/bin/sh\n"), Mode: 0o755},
		"pad":                {Data: []byte("must not replace the program"), Mode: 0o755},
	}
	inst, err := Install(context.Background(), &Options{App: App{ID: testID, Name: "Pad"}, Files: files})
	if err != nil {
		t.Fatal(err)
	}
	if inst.Target != filepath.Join(f.data, testID, "pad") {
		t.Errorf("Target = %s", inst.Target)
	}
	if b, _ := os.ReadFile(inst.Target); string(b) != "#!/bin/sh\necho pad\n" {
		t.Errorf("program = %q", b)
	}
	if !exists(f.src) {
		t.Error("a tarball's program was moved")
	}
	if fi, err := os.Stat(filepath.Join(inst.Dir, "lib", "helper")); err != nil || fi.Mode().Perm() != 0o755 {
		t.Errorf("helper: %v %v", fi, err)
	}
	if b, _ := os.ReadFile(filepath.Join(inst.Dir, "share", "pad", "help.txt")); string(b) != "help" {
		t.Error("help.txt")
	}
	if err := Uninstall(context.Background(), testID, nil); err != nil {
		t.Fatal(err)
	}
	if exists(inst.Dir) {
		t.Error("install folder left")
	}
}

func TestReinstallAndRepair(t *testing.T) {
	f := setup(t, false)
	ctx := context.Background()
	v1 := fstest.MapFS{"old.txt": {Data: []byte("v1")}}
	if _, err := Install(ctx, &Options{App: App{ID: testID, Name: "Pad"}, Files: v1}); err != nil {
		t.Fatal(err)
	}
	v2 := fstest.MapFS{"new.txt": {Data: []byte("v2")}}
	inst, err := Install(ctx, &Options{App: App{ID: testID, Name: "Pad", Version: "2"}, Files: v2})
	if err != nil {
		t.Fatal(err)
	}
	// Repair: run from the installed copy itself.
	sys.source = func() (string, bool, error) { return inst.Target, false, nil }
	if found, _ := Find(testID); found == nil || !found.Running {
		t.Errorf("Find from the installed copy: %+v", found)
	}
	if _, err := Install(ctx, &Options{App: App{ID: testID, Name: "Pad", Version: "2"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := Install(ctx, &Options{App: App{ID: testID, Name: "Pad"}, Dir: filepath.Join(f.home, "Apps", "Pad")}); err == nil {
		t.Error("reinstall into another folder was allowed")
	}
	if err := Uninstall(ctx, testID, nil); err != nil {
		t.Fatal(err)
	}
	if exists(filepath.Join(inst.Dir, "old.txt")) || exists(inst.Dir) {
		t.Error("files of the first install left")
	}
}

func TestCustomDir(t *testing.T) {
	f := setup(t, false)
	ctx := context.Background()
	for _, bad := range []string{f.home, filepath.Dir(f.home), "/", "rel/dir", f.home + "/x/../y"} {
		if _, err := Install(ctx, &Options{App: App{ID: testID, Name: "Pad"}, Dir: bad}); err == nil {
			t.Errorf("Dir %q accepted", bad)
		}
	}
	dir := filepath.Join(f.home, "Apps", "Pad")
	inst, err := Install(ctx, &Options{App: App{ID: testID, Name: "Pad"}, Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if inst.Dir != dir || !readRec(t, f).CustomDir {
		t.Errorf("custom dir: %+v", inst)
	}
	if err := Uninstall(ctx, testID, nil); err != nil {
		t.Fatal(err)
	}
	if exists(dir) || !exists(filepath.Join(f.home, "Apps")) {
		t.Error("custom folder handling")
	}
}

func TestExistingFilesNotReplaced(t *testing.T) {
	f := setup(t, true)
	ctx := context.Background()
	desktop := filepath.Join(f.data, "applications", testID+".desktop")
	os.MkdirAll(filepath.Dir(desktop), 0o755)
	userEntry := "[Desktop Entry]\nType=Application\nName=My Pad\nExec=/home/me/pad\n"
	os.WriteFile(desktop, []byte(userEntry), 0o644)
	if _, err := Install(ctx, &Options{App: App{ID: testID, Name: "Pad"}}); !errors.Is(err, ErrExists) {
		t.Fatalf("user desktop file: %v", err)
	}
	if b, _ := os.ReadFile(desktop); string(b) != userEntry {
		t.Error("user desktop file changed")
	}
	if exists(filepath.Join(f.data, "radlib-install", testID+".json")) || !exists(f.src) {
		t.Error("Install wrote something before refusing")
	}
	// A desktop file sys/assoc wrote earlier may be replaced.
	os.WriteFile(desktop, []byte(userEntry+"X-Radlib-Assoc=true\n"), 0o644)
	os.MkdirAll(f.bin, 0o755)
	os.WriteFile(filepath.Join(f.bin, "pad"), []byte("user's own"), 0o755)
	if _, err := Install(ctx, &Options{App: App{ID: testID, Name: "Pad"}, Command: "pad"}); !errors.Is(err, ErrExists) {
		t.Fatalf("user command: %v", err)
	}
	if _, err := Install(ctx, &Options{App: App{ID: testID, Name: "Pad"}}); err != nil {
		t.Fatalf("over an assoc desktop file: %v", err)
	}
	if err := Uninstall(ctx, testID, nil); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(f.bin, "pad")); string(b) != "user's own" {
		t.Error("user command touched")
	}
}

func TestPartialInstall(t *testing.T) {
	f := setup(t, true)
	ctx, cancel := context.WithCancel(context.Background())
	a := f.app()
	a.Icon = func(n int) image.Image { cancel(); return icon(n) } // stops after the program
	if _, err := Install(ctx, &Options{App: a}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Install with a done ctx: %v", err)
	}
	found, err := Find(testID)
	if err != nil || found == nil || !found.Partial {
		t.Fatalf("Find = %+v, %v", found, err)
	}
	if err := Uninstall(context.Background(), testID, nil); err != nil {
		t.Fatal(err)
	}
	if exists(filepath.Join(f.data, testID)) {
		t.Error("partial install folder left")
	}
}

func TestOnUninstall(t *testing.T) {
	setup(t, true)
	ctx := context.Background()
	if _, err := Install(ctx, &Options{App: App{ID: testID, Name: "Pad"}}); err != nil {
		t.Fatal(err)
	}
	stop := errors.New("no")
	if err := Uninstall(ctx, testID, &UninstallOptions{OnUninstall: func(context.Context) error { return stop }}); err != stop {
		t.Fatalf("OnUninstall error: %v", err)
	}
	if found, _ := Find(testID); found == nil {
		t.Fatal("OnUninstall's error did not stop the uninstall")
	}
	called := false
	if err := Uninstall(ctx, testID, &UninstallOptions{OnUninstall: func(context.Context) error { called = true; return nil }}); err != nil || !called {
		t.Fatal(err, called)
	}
}

// TestTamperedRecord: a changed record must not make Uninstall delete
// anything Install did not write (SR0 I9).
func TestTamperedRecord(t *testing.T) {
	f := setup(t, true)
	ctx := context.Background()
	install := func() *record {
		t.Helper()
		if _, err := Install(ctx, &Options{App: f.app(), Command: "pad", KeepSource: true}); err != nil {
			t.Fatal(err)
		}
		return readRec(t, f)
	}
	docs := filepath.Join(f.home, "Documents")
	os.MkdirAll(docs, 0o755)
	userFile := filepath.Join(docs, "letter.txt")
	os.WriteFile(userFile, []byte("dear"), 0o644)
	sum, _ := hashReader(strings.NewReader("dear"))
	desktopDir := filepath.Join(f.home, "Desktop")
	os.MkdirAll(desktopDir, 0o755)

	r := install()
	// A user file with its true hash, a link the user made, created
	// folders naming the user's Desktop and a root, and a ".." path.
	r.Files = append(r.Files,
		entry{Path: userFile, SHA256: sum},
	)
	// A path with ".." makes the whole record invalid.
	bad := *r
	bad.Files = append(slices.Clone(r.Files), entry{Path: f.data + "/applications/../keep.txt", SHA256: sum})
	writeRec(t, f, &bad)
	if err := Uninstall(ctx, testID, nil); err == nil || !strings.Contains(err.Error(), "clean absolute") {
		t.Errorf("record with a .. path: %v", err)
	}
	r.Dirs = append(r.Dirs, desktopDir, filepath.Join(f.data, "applications"), f.bin, docs)
	// The installed icon changed by the user, and the 16 px icon replaced
	// by a link to the user's file.
	icon48 := filepath.Join(f.data, "icons", "hicolor", "48x48", "apps", testID+".png")
	os.WriteFile(icon48, []byte("edited"), 0o644)
	icon16 := filepath.Join(f.data, "icons", "hicolor", "16x16", "apps", testID+".png")
	os.Remove(icon16)
	os.Symlink(userFile, icon16)
	writeRec(t, f, r)
	err := Uninstall(ctx, testID, nil)
	var le *LeftoverError
	if !errors.As(err, &le) {
		t.Fatalf("Uninstall of a tampered record: %v", err)
	}
	for _, p := range []string{userFile, icon48, icon16} {
		if !slices.Contains(le.Paths, p) {
			t.Errorf("LeftoverError misses %s: %v", p, le.Paths)
		}
	}
	if exists(filepath.Join(f.data, testID)) || exists(filepath.Join(f.bin, "pad")) {
		t.Error("untampered files of the install were left")
	}
	for _, p := range []string{userFile, desktopDir, docs, filepath.Join(f.data, "applications"), f.bin, icon48} {
		if !exists(p) {
			t.Errorf("%s was removed", p)
		}
	}
	if b, _ := os.ReadFile(userFile); string(b) != "dear" {
		t.Error("user file changed")
	}
	os.Remove(icon48)
	os.Remove(icon16)
	os.Remove(filepath.Join(f.data, "radlib-install", testID+".json"))
	cleanupInstall(t, f)

	// A record whose Dir is the home folder, without CustomDir, or with it.
	r = install()
	for _, custom := range []bool{false, true} {
		r2 := *r
		r2.Dir, r2.CustomDir, r2.Target = f.home, custom, filepath.Join(f.home, "x")
		r2.Files = append(slices.Clone(r.Files), entry{Path: userFile, SHA256: sum})
		r2.Dirs = append(slices.Clone(r.Dirs), docs)
		writeRec(t, f, &r2)
		if err := Uninstall(ctx, testID, nil); err == nil {
			t.Errorf("CustomDir %v: Uninstall accepted Dir = home", custom)
		}
		if !exists(userFile) || !exists(docs) {
			t.Fatal("user files removed")
		}
	}
	// Garbage and unknown fields are refused by Find and Uninstall.
	for _, bad := range []string{"{", `{"format":1,"state":"installed","id":"org.example.Pad","dir":"/x","evil":1}`, `{"format":2}`, `{"format":1,"state":"installed","id":"org.other.App","dir":"/x"}`} {
		os.WriteFile(filepath.Join(f.data, "radlib-install", testID+".json"), []byte(bad), 0o600)
		if _, err := Find(testID); err == nil {
			t.Errorf("Find accepted %s", bad)
		}
		if err := Uninstall(ctx, testID, nil); err == nil || errors.Is(err, ErrNotInstalled) {
			t.Errorf("Uninstall accepted %s: %v", bad, err)
		}
	}
}

// cleanupInstall removes the install folder's files by hand after a
// test left them on purpose.
func cleanupInstall(t *testing.T, f *fixture) {
	t.Helper()
	filepath.WalkDir(f.data, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.Contains(p, testID) {
			os.Remove(p)
		}
		return nil
	})
}

func TestSystemSource(t *testing.T) {
	setup(t, false)
	sys.source = func() (string, bool, error) { return "/usr/bin/pad", false, nil }
	if _, err := Install(context.Background(), &Options{App: App{ID: testID, Name: "Pad"}}); !errors.Is(err, ErrManaged) {
		t.Errorf("program in /usr/bin: %v", err)
	}
}

func TestRelaunch(t *testing.T) {
	f := setup(t, false)
	sh, err := exec.LookPath("sh")
	if err != nil {
		sh = "/bin/sh"
	}
	marker := filepath.Join(f.home, "started")
	script := filepath.Join(f.home, "prog")
	os.WriteFile(script, []byte("#!"+sh+"\necho \"$1\" > "+marker+"\n"), 0o755)
	if err := Relaunch(&Installation{Target: script}, "hello"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if b, _ := os.ReadFile(marker); strings.TrimSpace(string(b)) == "hello" {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Error("relaunched program did not run")
	if err := Relaunch(&Installation{Target: "relative"}); err == nil {
		t.Error("relative Target accepted")
	}
}

// TestTamperedCustomDir: a record that sets customDir cannot point
// Uninstall at a root or a standard folder, and a refused record does
// not run OnUninstall.
func TestTamperedCustomDir(t *testing.T) {
	f := setup(t, true)
	ctx := context.Background()
	if _, err := Install(ctx, &Options{App: f.app(), KeepSource: true}); err != nil {
		t.Fatal(err)
	}
	r := readRec(t, f)
	docs := filepath.Join(f.home, "Documents")
	old := filepath.Join(docs, "Old")
	os.MkdirAll(old, 0o755)
	userFile := filepath.Join(docs, "thesis.txt")
	os.WriteFile(userFile, []byte("chapter 1"), 0o644)
	sum, _ := hashReader(strings.NewReader("chapter 1"))
	for _, dir := range []string{docs, filepath.Join(f.home, "Pictures"), filepath.Join(f.home, ".config"), filepath.Join(f.data, "radlib-install", "Pad"), "/", f.home} {
		r2 := *r
		r2.Dir, r2.CustomDir, r2.Target = dir, true, filepath.Join(dir, "pad")
		r2.Files = []entry{{Path: filepath.Join(dir, "thesis.txt"), SHA256: sum}}
		r2.Dirs = []string{dir}
		writeRec(t, f, &r2)
		called := false
		err := Uninstall(ctx, testID, &UninstallOptions{OnUninstall: func(context.Context) error { called = true; return nil }})
		if err == nil || called {
			t.Errorf("customDir %s: Uninstall = %v, OnUninstall called %v", dir, err, called)
		}
	}
	if !exists(userFile) || !exists(old) {
		t.Fatal("user files removed")
	}
	for _, dir := range []string{docs, filepath.Join(f.home, "Library"), filepath.Join(f.home, ".config"), filepath.Join(f.data, "radlib-install", "Pad")} {
		if _, err := Install(ctx, &Options{App: App{ID: testID, Name: "Pad"}, Dir: dir}); err == nil {
			t.Errorf("Install accepted Dir %s", dir)
		}
	}
	writeRec(t, f, r)
	if err := Uninstall(ctx, testID, nil); err != nil {
		t.Fatal(err)
	}
}

// TestSymlinkedInstallFolder: the install folder replaced by a link to
// another folder; Uninstall must not remove what the link points at.
func TestSymlinkedInstallFolder(t *testing.T) {
	f := setup(t, true)
	ctx := context.Background()
	if _, err := Install(ctx, &Options{App: App{ID: testID, Name: "Pad"}, KeepSource: true}); err != nil {
		t.Fatal(err)
	}
	r := readRec(t, f)
	docs := filepath.Join(f.home, "Documents")
	os.MkdirAll(docs, 0o755)
	userFile := filepath.Join(docs, "x.txt")
	os.WriteFile(userFile, []byte("mine"), 0o644)
	sum, _ := hashReader(strings.NewReader("mine"))
	dir := filepath.Join(f.data, testID)
	cleanupInstall(t, f)
	os.Remove(dir)
	if err := os.Symlink(docs, dir); err != nil {
		t.Fatal(err)
	}
	r.Files = append(r.Files, entry{Path: filepath.Join(dir, "x.txt"), SHA256: sum})
	writeRec(t, f, r)
	var le *LeftoverError
	if err := Uninstall(ctx, testID, nil); !errors.As(err, &le) {
		t.Errorf("Uninstall: %v", err)
	}
	if !exists(userFile) {
		t.Error("followed the install folder link")
	}
	os.Remove(dir)
}

// TestUserFilesNotReplaced: Install refuses to write over a file the
// record does not list with its current content (SR0 M3).
func TestUserFilesNotReplaced(t *testing.T) {
	f := setup(t, true)
	ctx := context.Background()
	icon48 := iconPath(f.data, 48, testID)
	os.MkdirAll(filepath.Dir(icon48), 0o755)
	os.WriteFile(icon48, []byte("user icon"), 0o644)
	if _, err := Install(ctx, &Options{App: f.app()}); !errors.Is(err, ErrExists) {
		t.Fatalf("user icon: %v", err)
	}
	if exists(filepath.Join(f.data, "radlib-install", testID+".json")) || !exists(f.src) {
		t.Error("Install wrote something before refusing")
	}
	os.Remove(icon48)

	// A custom folder holding a user file that Files would replace.
	dir := filepath.Join(f.home, "Apps", "Pad")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "config.toml"), []byte("user"), 0o644)
	files := fstest.MapFS{"config.toml": {Data: []byte("ours"), Mode: 0o644}}
	if _, err := Install(ctx, &Options{App: App{ID: testID, Name: "Pad"}, Dir: dir, Files: files, KeepSource: true}); !errors.Is(err, ErrExists) {
		t.Fatalf("user config: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "config.toml")); string(b) != "user" {
		t.Error("user config replaced")
	}
	if err := Uninstall(ctx, testID, nil); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("Install wrote a record before refusing: %v", err)
	}
	if !exists(filepath.Join(dir, "config.toml")) {
		t.Error("user config removed")
	}
	os.RemoveAll(filepath.Join(f.home, "Apps"))

	// A reinstall after the user pointed the command link elsewhere.
	if _, err := Install(ctx, &Options{App: App{ID: testID, Name: "Pad"}, Command: "pad", KeepSource: true}); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(f.bin, "pad")
	os.Remove(link)
	os.Symlink("/bin/true", link)
	if _, err := Install(ctx, &Options{App: App{ID: testID, Name: "Pad"}, Command: "pad", KeepSource: true}); !errors.Is(err, ErrExists) {
		t.Errorf("reinstall over the user's link: %v", err)
	}
	if t2, _ := os.Readlink(link); t2 != "/bin/true" {
		t.Error("user link replaced")
	}
	var le *LeftoverError
	if err := Uninstall(ctx, testID, nil); !errors.As(err, &le) || !slices.Contains(le.Paths, link) {
		t.Errorf("Uninstall: %v", err)
	}
	os.Remove(link)
}

// TestRecordNotRegular: a FIFO in place of the record must not hang Find.
func TestRecordNotRegular(t *testing.T) {
	f := setup(t, true)
	p := filepath.Join(f.data, "radlib-install", testID+".json")
	os.MkdirAll(filepath.Dir(p), 0o700)
	if err := syscall.Mkfifo(p, 0o600); err != nil {
		t.Skip("mkfifo:", err)
	}
	if _, err := Find(testID); err == nil {
		t.Error("Find accepted a FIFO record")
	}
}

// TestAssocFailureKeepsDesktopOurs: when sys/assoc fails after it changed
// the desktop file, Uninstall still removes that file.
func TestAssocFailureKeepsDesktopOurs(t *testing.T) {
	f := setup(t, true)
	ctx := context.Background()
	old := assocSys
	t.Cleanup(func() { assocSys = old })
	fail := errors.New("no")
	assocSys.register = func(ctx context.Context, a assoc.App, ty assoc.Types) error {
		return errors.Join(old.register(ctx, a, ty), fail)
	}
	if _, err := Install(ctx, &Options{App: f.app(), KeepSource: true}); !errors.Is(err, fail) {
		t.Fatalf("Install = %v", err)
	}
	desktop := filepath.Join(f.data, "applications", testID+".desktop")
	if err := Uninstall(ctx, testID, nil); err != nil {
		t.Fatalf("Uninstall: %v", err)
	}
	if exists(desktop) {
		t.Error("desktop file left after a failed assoc")
	}
}

// TestLifecycleEdges: an edited desktop file stays the user's; a program
// that app/update replaced in place is still Install's; a planned entry
// (an install stopped after the rename) may be replaced; a symlinked
// ~/.local/bin still gets its link removed.
func TestLifecycleEdges(t *testing.T) {
	f := setup(t, true)
	ctx := context.Background()
	realBin := filepath.Join(f.home, "dotfiles", "bin")
	os.MkdirAll(realBin, 0o755)
	os.MkdirAll(filepath.Dir(f.bin), 0o755)
	if err := os.Symlink(realBin, f.bin); err != nil {
		t.Fatal(err)
	}
	opt := &Options{App: App{ID: testID, Name: "Pad"}, Command: "pad", KeepSource: true}
	inst, err := Install(ctx, opt)
	if err != nil {
		t.Fatal(err)
	}
	// app/update swaps in a new version.
	os.WriteFile(inst.Target, []byte("#!/bin/sh\necho v2\n"), 0o755)
	if _, err := Install(ctx, opt); err != nil {
		t.Fatalf("reinstall over an updated program: %v", err)
	}
	os.WriteFile(inst.Target, []byte("#!/bin/sh\necho v3\n"), 0o755)

	// A planned entry whose file holds other bytes.
	r := readRec(t, f)
	extra := filepath.Join(inst.Dir, "lib.so")
	os.WriteFile(extra, []byte("old half-written"), 0o644)
	r.Files = append(r.Files, entry{Path: extra})
	writeRec(t, f, r)
	files := fstest.MapFS{"lib.so": {Data: []byte("new"), Mode: 0o644}}
	if _, err := Install(ctx, &Options{App: opt.App, Command: "pad", KeepSource: true, Files: files}); err != nil {
		t.Fatalf("over a planned entry: %v", err)
	}
	if b, _ := os.ReadFile(extra); string(b) != "new" {
		t.Error("planned entry not replaced")
	}
	// A planned icon (an install stopped after the rename): the platform
	// files' names carry the ID, so a planned entry there is Install's.
	r = readRec(t, f)
	icon := iconPath(f.data, 32, testID)
	os.MkdirAll(filepath.Dir(icon), 0o755)
	os.WriteFile(icon, []byte("half"), 0o644)
	r.Files = append(r.Files, entry{Path: icon})
	writeRec(t, f, r)

	// The app registers a file type at run time: sys/assoc rewrites
	// MimeType in place. The file is still Install's.
	desktop := filepath.Join(f.data, "applications", testID+".desktop")
	b, _ := os.ReadFile(desktop)
	os.WriteFile(desktop, append(b, "MimeType=text/markdown;\n"...), 0o644)
	if _, err := Install(ctx, opt); err != nil {
		t.Fatalf("reinstall after a MimeType change: %v", err)
	}
	if b, _ := os.ReadFile(desktop); !strings.Contains(string(b), "MimeType=text/markdown;") {
		t.Errorf("run-time type lost on reinstall:\n%s", b)
	}

	// The user edits the menu entry; the marker stays.
	b, _ = os.ReadFile(desktop)
	edited := append(b, "Keywords=mine;\n"...)
	os.WriteFile(desktop, edited, 0o644)
	if _, err := Install(ctx, opt); !errors.Is(err, ErrExists) {
		t.Errorf("reinstall over an edited desktop file: %v", err)
	}
	if b, _ := os.ReadFile(desktop); string(b) != string(edited) {
		t.Error("edited desktop file replaced")
	}

	var le *LeftoverError
	if err := Uninstall(ctx, testID, nil); !errors.As(err, &le) || len(le.Paths) != 1 || le.Paths[0] != desktop {
		t.Fatalf("Uninstall: %v", err)
	}
	if exists(inst.Target) || exists(extra) || exists(icon) || exists(filepath.Join(realBin, "pad")) {
		t.Error("program, file or command link left")
	}
	os.Remove(desktop)
}

// TestCustomDirStrict: in a folder the caller chose, only hashes count.
// A planned entry with other bytes is refused, and a program that
// app/update replaced is left by Uninstall (LeftoverError).
func TestCustomDirStrict(t *testing.T) {
	f := setup(t, false)
	ctx := context.Background()
	dir := filepath.Join(f.home, "Apps", "Pad")
	opt := &Options{App: App{ID: testID, Name: "Pad"}, Dir: dir}
	inst, err := Install(ctx, opt)
	if err != nil {
		t.Fatal(err)
	}
	r := readRec(t, f)
	user := filepath.Join(dir, "notes.txt")
	os.WriteFile(user, []byte("user's"), 0o644)
	r.Files = append(r.Files, entry{Path: user})
	writeRec(t, f, r)
	files := fstest.MapFS{"a.txt": {Data: []byte("a"), Mode: 0o644}, "notes.txt": {Data: []byte("ours"), Mode: 0o644}}
	if _, err := Install(ctx, &Options{App: opt.App, Dir: dir, Files: files}); !errors.Is(err, ErrExists) {
		t.Errorf("planned entry in a custom folder: %v", err)
	}
	if exists(filepath.Join(dir, "a.txt")) {
		t.Error("Install wrote a file before refusing")
	}
	if b, _ := os.ReadFile(user); string(b) != "user's" {
		t.Error("user file replaced")
	}
	// The same planned entry holding exactly the bytes about to be
	// written (a crash after the rename) does not block a reinstall.
	os.WriteFile(user, []byte("ours"), 0o644)
	if _, err := Install(ctx, &Options{App: opt.App, Dir: dir, Files: files}); err != nil {
		t.Errorf("planned entry with the same bytes: %v", err)
	}
	r = readRec(t, f)
	r.Files = slices.DeleteFunc(r.Files, func(e entry) bool { return e.Path == user || strings.HasSuffix(e.Path, "a.txt") })
	r.Files = append(r.Files, entry{Path: user})
	writeRec(t, f, r)
	os.Remove(filepath.Join(dir, "a.txt"))
	os.WriteFile(user, []byte("user's"), 0o644)
	os.WriteFile(inst.Target, []byte("#!/bin/sh\necho v2\n"), 0o755) // app/update
	if _, err := Install(ctx, opt); err != nil {
		t.Fatalf("reinstall over an updated program: %v", err)
	}
	os.WriteFile(inst.Target, []byte("#!/bin/sh\necho v3\n"), 0o755)
	var le *LeftoverError
	if err := Uninstall(ctx, testID, nil); !errors.As(err, &le) || !slices.Contains(le.Paths, inst.Target) || !slices.Contains(le.Paths, user) {
		t.Fatalf("Uninstall: %v", err)
	}
	if !exists(user) || !exists(inst.Target) {
		t.Error("removed a file whose hash did not match")
	}
}

// TestPlannedCommandLinkNotOurs: a planned command link (Install stopped
// before the rename) does not make Uninstall remove a file the user put
// there later: the name is the caller's, not the ID.
func TestPlannedCommandLinkNotOurs(t *testing.T) {
	f := setup(t, true)
	ctx := context.Background()
	if _, err := Install(ctx, &Options{App: App{ID: testID, Name: "Pad"}, KeepSource: true}); err != nil {
		t.Fatal(err)
	}
	r := readRec(t, f)
	link := filepath.Join(f.bin, "pad")
	os.MkdirAll(f.bin, 0o755)
	os.WriteFile(link, []byte("user's script"), 0o755)
	r.Files = append(r.Files, entry{Path: link})
	writeRec(t, f, r)
	var le *LeftoverError
	if err := Uninstall(ctx, testID, nil); !errors.As(err, &le) || !slices.Contains(le.Paths, link) {
		t.Errorf("Uninstall: %v", err)
	}
	if !exists(link) {
		t.Error("user script removed")
	}
}

// TestPlannedOtherApp: a planned entry naming another app whose ID
// starts with this one is not Install's.
func TestPlannedOtherApp(t *testing.T) {
	f := setup(t, true)
	ctx := context.Background()
	if _, err := Install(ctx, &Options{App: App{ID: testID, Name: "Pad"}, KeepSource: true}); err != nil {
		t.Fatal(err)
	}
	r := readRec(t, f)
	other := filepath.Join(f.data, "applications", testID+".Editor.desktop")
	os.WriteFile(other, []byte("[Desktop Entry]\nName=Other\n"), 0o644)
	r.Files = append(r.Files, entry{Path: other})
	writeRec(t, f, r)
	var le *LeftoverError
	if err := Uninstall(ctx, testID, nil); !errors.As(err, &le) || !slices.Contains(le.Paths, other) {
		t.Errorf("Uninstall: %v", err)
	}
	if !exists(other) {
		t.Error("another app's desktop file removed")
	}
}

// TestUninstallRemovesStrayTemps: a temporary file of a stopped install
// in a folder Install created does not keep that folder.
func TestUninstallRemovesStrayTemps(t *testing.T) {
	f := setup(t, true)
	ctx := context.Background()
	inst, err := Install(ctx, &Options{App: App{ID: testID, Name: "Pad"}, KeepSource: true})
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(inst.Dir, ".radlib-install-123"), []byte("half a copy"), 0o600)
	if err := Uninstall(ctx, testID, nil); err != nil {
		t.Fatalf("Uninstall: %v", err)
	}
	if exists(inst.Dir) {
		t.Error("install folder left")
	}
	_ = f
}

func mimeDefault(t *testing.T, f *fixture, m string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(f.home, ".config", "mimeapps.list"))
	if err != nil {
		return ""
	}
	df, err := desktopentry.ParseBytes(b)
	if err != nil {
		t.Fatal(err)
	}
	if g := df.Group("Default Applications"); g != nil {
		v, _ := g.Get(m)
		return v
	}
	return ""
}

// TestReinstallKeepsUserDefaults: a reinstall with the same types does
// not make the program the default again over the user's own choice.
func TestReinstallKeepsUserDefaults(t *testing.T) {
	f := setup(t, true)
	ctx := context.Background()
	opt := &Options{App: f.app(), KeepSource: true}
	if _, err := Install(ctx, opt); err != nil {
		t.Fatal(err)
	}
	if got := mimeDefault(t, f, "application/x-pad"); got != testID+".desktop;" {
		t.Fatalf("default after install = %q", got)
	}
	p := filepath.Join(f.home, ".config", "mimeapps.list")
	b, _ := os.ReadFile(p)
	os.WriteFile(p, []byte(strings.ReplaceAll(string(b), "application/x-pad="+testID+".desktop;", "application/x-pad=other.desktop;")), 0o644)
	if _, err := Install(ctx, opt); err != nil {
		t.Fatal(err)
	}
	if got := mimeDefault(t, f, "application/x-pad"); got != "other.desktop;" {
		t.Errorf("reinstall reset the user's default to %q", got)
	}
	desktop := filepath.Join(f.data, "applications", testID+".desktop")
	if b, _ := os.ReadFile(desktop); !strings.Contains(string(b), "application/x-pad") {
		t.Errorf("reinstall lost the types in the menu entry:\n%s", b)
	}
	if err := Uninstall(ctx, testID, nil); err != nil {
		t.Fatal(err)
	}
}

// TestDroppedTypesUnregistered: types a newer version no longer lists
// are unregistered by its install.
func TestDroppedTypesUnregistered(t *testing.T) {
	f := setup(t, true)
	ctx := context.Background()
	opt := &Options{App: f.app(), KeepSource: true}
	if _, err := Install(ctx, opt); err != nil {
		t.Fatal(err)
	}
	pkg := filepath.Join(f.data, "mime", "packages", testID+".xml")
	if !exists(pkg) {
		t.Fatal("no MIME package after install")
	}
	opt.App.Types.Files = nil
	if _, err := Install(ctx, opt); err != nil {
		t.Fatal(err)
	}
	if got := mimeDefault(t, f, "application/x-pad"); strings.Contains(got, testID) {
		t.Errorf("dropped type still defaults to the app: %q", got)
	}
	if got := mimeDefault(t, f, "x-scheme-handler/pad"); got != testID+".desktop;" {
		t.Errorf("kept scheme default = %q", got)
	}
	desktop := filepath.Join(f.data, "applications", testID+".desktop")
	if b, _ := os.ReadFile(desktop); strings.Contains(string(b), "application/x-pad") || !strings.Contains(string(b), "x-scheme-handler/pad") {
		t.Errorf("menu entry types:\n%s", b)
	}
	if exists(pkg) {
		t.Error("MIME package of the dropped type left")
	}
	if r := readRec(t, f); r.Types == nil || len(r.Types.Files) != 0 || len(r.Types.Schemes) != 1 {
		t.Errorf("record types = %+v", r.Types)
	}
	if err := Uninstall(ctx, testID, nil); err != nil {
		t.Fatal(err)
	}
}

// TestUninstallRemovesUpdateFiles: what app/update keeps beside the
// program goes with it in the default folder and is reported in an
// Options.Dir folder.
func TestUninstallRemovesUpdateFiles(t *testing.T) {
	f := setup(t, true)
	ctx := context.Background()
	inst, err := Install(ctx, &Options{App: App{ID: testID, Name: "Pad"}, KeepSource: true})
	if err != nil {
		t.Fatal(err)
	}
	base := "." + filepath.Base(inst.Target)
	names := []string{base + ".previous", base + ".new-0123456789ab", base + ".old-a1b2c3d4e5f6"}
	for _, n := range names {
		os.WriteFile(filepath.Join(inst.Dir, n), []byte("x"), 0o755)
	}
	if err := Uninstall(ctx, testID, nil); err != nil {
		t.Fatalf("Uninstall: %v", err)
	}
	if exists(inst.Dir) {
		t.Error("install folder left")
	}

	custom := filepath.Join(f.home, "apps", "pad")
	inst, err = Install(ctx, &Options{App: App{ID: testID, Name: "Pad"}, KeepSource: true, Dir: custom})
	if err != nil {
		t.Fatal(err)
	}
	prev := filepath.Join(custom, base+".previous")
	os.WriteFile(prev, []byte("x"), 0o755)
	var le *LeftoverError
	if err := Uninstall(ctx, testID, nil); !errors.As(err, &le) || !slices.Contains(le.Paths, prev) {
		t.Fatalf("Uninstall in Options.Dir: %v", err)
	}
	if !exists(prev) {
		t.Error("removed an update file in an Options.Dir folder")
	}
}

func TestUpdateFiles(t *testing.T) {
	names := []string{".pad.previous", ".pad.new-0123456789ab", ".pad.old-0123456789ab", ".pad.old-012345", ".pad.new-0123456789zz",
		"pad.previous", ".pad.previous.x", ".pads.previous", ".pad.old-0123456789abc"}
	got := updateFiles(names, "pad")
	want := []string{".pad.previous", ".pad.new-0123456789ab", ".pad.old-0123456789ab"}
	if !slices.Equal(got, want) {
		t.Errorf("updateFiles = %q, want %q", got, want)
	}
}

// TestRecordLock: an Install waits for the lock another Install or
// Uninstall holds.
func TestRecordLock(t *testing.T) {
	f := setup(t, true)
	_ = f
	unlock, err := lockRecords(context.Background(), dirs.Default())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	opt := &Options{App: App{ID: testID, Name: "Pad"}, KeepSource: true}
	if _, err := Install(ctx, opt); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Install under another's lock: %v", err)
	}
	if err := Uninstall(ctx, testID, nil); !errors.Is(err, ErrNotInstalled) {
		t.Errorf("Uninstall of nothing: %v", err)
	}
	unlock()
	if _, err := Install(context.Background(), opt); err != nil {
		t.Fatal(err)
	}
	if err := Uninstall(context.Background(), testID, nil); err != nil {
		t.Fatal(err)
	}
}

// TestUnregisterFailureRetried: when the unregister of a changed set
// fails, the record keeps the old set, so the next Install tries again.
func TestUnregisterFailureRetried(t *testing.T) {
	f := setup(t, true)
	ctx := context.Background()
	opt := &Options{App: f.app(), KeepSource: true}
	if _, err := Install(ctx, opt); err != nil {
		t.Fatal(err)
	}
	old := assocSys
	t.Cleanup(func() { assocSys = old })
	fail := errors.New("unregister failed")
	assocSys.unregister = func(context.Context, assoc.App) error { return fail }
	opt.App.Types.Files = nil
	if _, err := Install(ctx, opt); !errors.Is(err, fail) {
		t.Fatalf("Install = %v", err)
	}
	if r := readRec(t, f); r.Types == nil || len(r.Types.Files) != 1 {
		t.Fatalf("record forgot the old set: %+v", r.Types)
	}
	assocSys = old
	if _, err := Install(ctx, opt); err != nil {
		t.Fatal(err)
	}
	if got := mimeDefault(t, f, "application/x-pad"); strings.Contains(got, testID) {
		t.Errorf("dropped type still the app's: %q", got)
	}
	Uninstall(ctx, testID, nil)
}

// TestReinstallRepairsTypes: a reinstall registers again when the menu
// entry lost the types, though the set did not change.
func TestReinstallRepairsTypes(t *testing.T) {
	f := setup(t, true)
	ctx := context.Background()
	opt := &Options{App: f.app(), KeepSource: true}
	if _, err := Install(ctx, opt); err != nil {
		t.Fatal(err)
	}
	desktop := filepath.Join(f.data, "applications", testID+".desktop")
	os.Remove(desktop)
	if _, err := Install(ctx, opt); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(desktop); !strings.Contains(string(b), "application/x-pad") {
		t.Errorf("types not repaired:\n%s", b)
	}
	if err := Uninstall(ctx, testID, nil); err != nil {
		t.Fatal(err)
	}
}

// TestCustomDirThroughLink: a chosen folder that reaches a standard
// folder through a link higher up is refused, for Install and for a
// changed record.
func TestCustomDirThroughLink(t *testing.T) {
	f := setup(t, true)
	link := filepath.Join(t.TempDir(), "h")
	if err := os.Symlink(f.home, link); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(f.home, "Documents"), 0o755)
	dir := filepath.Join(link, "Documents")
	if _, err := Install(context.Background(), &Options{App: App{ID: testID, Name: "Pad"}, Dir: dir}); err == nil {
		t.Fatal("Install into a standard folder through a link")
	}
	// A standard folder that does not exist yet, through the link.
	if _, err := Install(context.Background(), &Options{App: App{ID: testID, Name: "Pad"}, Dir: filepath.Join(link, "Templates")}); err == nil {
		t.Fatal("Install into a missing standard folder through a link")
	}
	r := &record{Format: recordFormat, State: stateInstalled, ID: testID, Name: "Pad", Dir: dir, CustomDir: true}
	writeRecFile(t, f, r)
	if err := Uninstall(context.Background(), testID, nil); err == nil || !strings.Contains(err.Error(), "standard folder") {
		t.Errorf("Uninstall with a linked standard folder: %v", err)
	}
}

func writeRecFile(t *testing.T, f *fixture, r *record) {
	t.Helper()
	os.MkdirAll(filepath.Join(f.data, "radlib-install"), 0o700)
	writeRec(t, f, r)
}

// TestMovedProgramMode: a moved AppImage gets the mode of a copied one,
// whatever the download had.
func TestMovedProgramMode(t *testing.T) {
	for _, mode := range []fs.FileMode{0o777, 0o755 | fs.ModeSetuid, 0o500} {
		f := setup(t, true)
		if err := os.Chmod(f.src, mode); err != nil {
			t.Fatal(err)
		}
		inst, err := Install(context.Background(), &Options{App: App{ID: testID, Name: "Pad"}})
		if err != nil {
			t.Fatal(err)
		}
		if exists(f.src) {
			t.Error("the AppImage was not moved")
		}
		if fi, err := os.Stat(inst.Target); err != nil || fi.Mode() != 0o755 {
			t.Errorf("source %v: installed with %v %v", mode, fi.Mode(), err)
		}
	}
}

// TestRefusedRecordRecovery: every refusal names the record's file, and
// the steps in the package doc lead to a working install.
func TestRefusedRecordRecovery(t *testing.T) {
	for name, spoil := range map[string]func(t *testing.T, f *fixture, rec string){
		"damaged": func(t *testing.T, f *fixture, rec string) { os.WriteFile(rec, []byte("{"), 0o600) },
		"another home": func(t *testing.T, f *fixture, rec string) {
			b, err := os.ReadFile(rec)
			if err != nil {
				t.Fatal(err)
			}
			os.WriteFile(rec, []byte(strings.ReplaceAll(string(b), f.home, "/var"+f.home)), 0o600)
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := setup(t, true)
			ctx := context.Background()
			opt := &Options{App: f.app(), Command: "pad", KeepSource: true}
			if _, err := Install(ctx, opt); err != nil {
				t.Fatal(err)
			}
			rec := filepath.Join(f.data, "radlib-install", testID+".json")
			spoil(t, f, rec)
			_, ferr := Find(testID)
			_, ierr := Install(ctx, opt)
			uerr := Uninstall(ctx, testID, nil)
			for what, err := range map[string]error{"Find": ferr, "Install": ierr, "Uninstall": uerr} {
				if err == nil || !strings.Contains(err.Error(), rec) {
					t.Errorf("%s: %v, want an error naming %s", what, err, rec)
				}
			}
			if t.Failed() {
				return
			}
			// The app's own data shares the install folder.
			data := filepath.Join(f.data, testID, "notes.db")
			os.WriteFile(data, []byte("x"), 0o644)
			os.Remove(rec)
			f.src = filepath.Join(f.data, testID, testID+".AppImage")
			_, err := Install(ctx, opt)
			for n := 0; errors.Is(err, ErrExists) && n < 20; n++ {
				_, p, _ := strings.Cut(err.Error(), "in the way: ")
				if p == f.src || p == data {
					t.Fatalf("told to delete %s", p)
				}
				if err := os.Remove(p); err != nil {
					t.Fatal(err)
				}
				_, err = Install(ctx, opt)
			}
			if err != nil {
				t.Errorf("Install after the recovery steps: %v", err)
			}
			if err := Uninstall(ctx, testID, nil); err != nil {
				t.Errorf("Uninstall after it: %v", err)
			}
			if !exists(data) || exists(f.src) {
				t.Errorf("after Uninstall: data there %v, program there %v", exists(data), exists(f.src))
			}
		})
	}
}

// TestRefusedRecordRecoveryFiles: the same for a program that takes
// Options.Files from its own folder: it starts from the download, and
// what ErrExists names is moved away.
func TestRefusedRecordRecoveryFiles(t *testing.T) {
	f := setup(t, false)
	ctx := context.Background()
	lib := filepath.Join(filepath.Dir(f.src), "lib.dat")
	if err := os.WriteFile(lib, []byte("lib"), 0o644); err != nil {
		t.Fatal(err)
	}
	opt := &Options{App: App{ID: testID, Name: "Pad"}, Files: os.DirFS(filepath.Dir(f.src))}
	if _, err := Install(ctx, opt); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(f.data, testID)
	os.WriteFile(filepath.Join(dir, "notes.db"), []byte("x"), 0o644)
	os.Remove(filepath.Join(f.data, "radlib-install", testID+".json"))
	aside := t.TempDir()
	var moved []string
	_, err := Install(ctx, opt)
	for errors.Is(err, ErrExists) && len(moved) < 10 {
		_, p, _ := strings.Cut(err.Error(), "in the way: ")
		moved = append(moved, filepath.Base(p))
		if err := os.Rename(p, filepath.Join(aside, filepath.Base(p))); err != nil {
			t.Fatal(err)
		}
		_, err = Install(ctx, opt)
	}
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(moved)
	if !slices.Equal(moved, []string{"lib.dat", "pad"}) {
		t.Errorf("moved away: %q", moved)
	}
	for _, n := range []string{"lib.dat", "pad", "notes.db"} {
		if !exists(filepath.Join(dir, n)) {
			t.Errorf("%s is missing after the recovery", n)
		}
	}
}

// Install and Uninstall leave the user's mimeapps.list as it was, byte
// for byte (#177).
func TestUninstallKeepsMimeappsList(t *testing.T) {
	f := setup(t, true)
	ctx := context.Background()
	p := filepath.Join(f.home, ".config", "mimeapps.list")
	const before = "# mine\r\n[Default Applications]\r\napplication/x-pad=other.desktop\r\nimage/png = a.desktop\r\n\r\n\r\n[Added Associations]\r\ntext/plain=ed.desktop\r\n[Mine]\r\nk=v"
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(before), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Install(ctx, &Options{App: f.app()}); err != nil {
		t.Fatal(err)
	}
	if err := Uninstall(ctx, testID, nil); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(p); err != nil || string(b) != before {
		t.Errorf("mimeapps.list: %v\n got %q\nwant %q", err, b, before)
	}
}

// TestInstallReadOnlyDefaults: a mimeapps.list that is a link to where
// Install cannot write (NixOS, /dev/null, a disk not mounted) stays as it
// is, and everything else is installed, also by an update with other
// types (#177).
func TestInstallReadOnlyDefaults(t *testing.T) {
	const other, ours = "[Default Applications]\ntext/plain=ed.desktop\n", "[Default Applications]\nx-scheme-handler/old=" + testID + ".desktop\n"
	for name, c := range map[string]struct {
		to         string // the link's target; empty: a file in a read-only folder
		list       string
		mode       os.FileMode
		rootWrites bool
	}{
		"store":            {"", other, 0o444, false},
		"store names us":   {"", ours, 0o444, false},
		"read-only folder": {"", other, 0o644, true},
		"device":           {os.DevNull, "", 0, false},
		"folder not there": {"missing", "", 0, false},
	} {
		t.Run(name, func(t *testing.T) {
			if c.rootWrites && os.Geteuid() == 0 {
				t.Skip("root may write there")
			}
			f := setup(t, true)
			ctx := context.Background()
			to := c.to
			if to == "missing" {
				to = filepath.Join(f.home, "not-there", "dot", "mimeapps.list")
			} else if to == "" {
				store := filepath.Join(f.home, "store")
				to = filepath.Join(store, "list")
				os.Mkdir(store, 0o755)
				if err := os.WriteFile(to, []byte(c.list), c.mode); err != nil {
					t.Fatal(err)
				}
				os.Chmod(store, 0o555)
				t.Cleanup(func() { os.Chmod(store, 0o755) })
			}
			list := filepath.Join(f.home, ".config", "mimeapps.list")
			os.MkdirAll(filepath.Dir(list), 0o755)
			if err := os.Symlink(to, list); err != nil {
				t.Fatal(err)
			}
			opt := &Options{App: f.app(), Command: "pad"}
			for i := range 2 {
				if i == 1 { // an update that drops a type
					opt.App.Types.Files = nil
					opt.KeepSource = true
				}
				inst, err := Install(ctx, opt)
				if err != nil {
					t.Fatalf("Install %d: %v", i, err)
				}
				if !errors.Is(inst.DefaultsErr, assoc.ErrDefaults) {
					t.Errorf("Install %d: DefaultsErr = %v", i, inst.DefaultsErr)
				}
				if got, err := os.Readlink(filepath.Join(f.bin, "pad")); err != nil || got != inst.Target {
					t.Errorf("command link: %q %v", got, err)
				}
				if found, err := Find(testID); err != nil || found == nil || found.Partial {
					t.Errorf("Find = %+v, %v", found, err)
				}
				f.src = inst.Target
			}
			b, err := os.ReadFile(filepath.Join(f.data, "applications", testID+".desktop"))
			if err != nil || !strings.Contains(string(b), "MimeType=x-scheme-handler/pad;\n") {
				t.Errorf("desktop file: %q %v", b, err)
			}
			if err := Uninstall(ctx, testID, nil); err != nil && !(c.list == ours && errors.Is(err, assoc.ErrDefaults)) {
				t.Errorf("Uninstall = %v", err)
			}
			if exists(f.src) || exists(filepath.Join(f.bin, "pad")) {
				t.Error("files left")
			}
			if got, err := os.Readlink(list); err != nil || got != to {
				t.Errorf("link: %q %v", got, err)
			}
			if c.to == "" {
				if b, err := os.ReadFile(to); err != nil || string(b) != c.list {
					t.Errorf("list: %q %v", b, err)
				}
			}
		})
	}
}
