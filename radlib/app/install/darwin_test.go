//go:build darwin

package install

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"git.radon.win/radon/radgo/radlib/sys/assoc"
	"git.radon.win/radon/radgo/radlib/sys/dirs"
)

// Every test here works in t.TempDir: a fake /Applications, ~/Applications
// and Trash. None touches the user's Applications folder or Trash.

const testID = "org.example.Pad"

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

type mfix struct {
	home, system, user, trash, src string
	writable                       bool
}

func macSetup(t *testing.T) *mfix {
	t.Helper()
	root := t.TempDir()
	f := &mfix{home: filepath.Join(root, "home"), system: filepath.Join(root, "Applications"), trash: filepath.Join(root, "Trash"), writable: true}
	f.user = filepath.Join(f.home, "Applications")
	for _, d := range []string{f.system, f.trash} {
		os.MkdirAll(d, 0o755)
	}
	exe := makeBundle(t, filepath.Join(f.home, "Downloads", "Pad.app"), testID)
	f.src = bundleOf(exe)
	oldSys, oldMac, oldAssoc := sys, macSys, assocSys
	t.Cleanup(func() { sys, macSys, assocSys = oldSys, oldMac, oldAssoc })
	d := dirs.New("darwin", nil, f.home, nil, os.Getuid())
	sys.dirs = func() *dirs.Dirs { return d }
	sys.elevated = func() bool { return false }
	sys.managed = func() string { return "" }
	sys.source = func() (string, bool, error) { return exe, false, nil }
	macSys.apps = func(*dirs.Dirs) (string, string) { return f.system, f.user }
	macSys.writable = func(string) bool { return f.writable }
	n := 0
	macSys.trash = func(_ context.Context, p string) error {
		n++
		return os.Rename(p, filepath.Join(f.trash, filepath.Base(p)+"-"+string(rune('a'+n))))
	}
	macSys.original = func(string) (string, error) { return "", errors.New("not in tests") }
	assocSys.register = func(context.Context, assoc.App, assoc.Types) error { return nil }
	assocSys.unregister = func(context.Context, assoc.App) error { return nil }
	return f
}

func TestMacInstallUninstall(t *testing.T) {
	f := macSetup(t)
	ctx := context.Background()
	inst, err := Install(ctx, &Options{App: App{ID: testID, Name: "Pad"}})
	if err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(f.system, "Pad.app")
	if inst.Dir != dest || inst.Target != dest {
		t.Errorf("Installation = %+v", inst)
	}
	if exists(f.src) || !exists(filepath.Join(dest, "Contents", "Info.plist")) {
		t.Error("bundle not moved")
	}
	if found, err := Find(testID); err != nil || found == nil || found.Dir != dest {
		t.Fatalf("Find = %+v, %v", found, err)
	}
	// A reinstall from the installed copy changes nothing.
	sys.source = func() (string, bool, error) { return filepath.Join(dest, "Contents", "MacOS", "pad"), false, nil }
	if _, err := Install(ctx, &Options{App: App{ID: testID, Name: "Pad"}}); err != nil {
		t.Fatalf("reinstall: %v", err)
	}
	if found, err := Find(testID); err != nil || found == nil || !found.Running {
		t.Errorf("Find from the installed copy = %+v, %v", found, err)
	}
	os.MkdirAll(filepath.Join(f.system, ".Pad.app.previous", "Contents"), 0o755)
	makeBundle(t, filepath.Join(f.system, ".Pad.app.previous"), testID)
	if err := Uninstall(ctx, testID, nil); err != nil {
		t.Fatal(err)
	}
	if exists(dest) || exists(filepath.Join(f.system, ".Pad.app.previous")) {
		t.Error("bundle or previous copy not trashed")
	}
	if ents, _ := os.ReadDir(f.trash); len(ents) != 2 {
		t.Errorf("Trash holds %d items", len(ents))
	}
}

func TestMacUserApplications(t *testing.T) {
	f := macSetup(t)
	f.writable = false
	inst, err := Install(context.Background(), &Options{App: App{ID: testID, Name: "Pad"}, KeepSource: true})
	if err != nil {
		t.Fatal(err)
	}
	if inst.Dir != filepath.Join(f.user, "Pad.app") || !exists(f.src) {
		t.Errorf("Installation = %+v; source kept: %v", inst, exists(f.src))
	}
	if err := Uninstall(context.Background(), testID, nil); err != nil {
		t.Fatal(err)
	}
}

// TestMacOtherBundleInTheWay: SR0 M2, a bundle of another app at the
// destination is never trashed; one of the same app is.
func TestMacOtherBundleInTheWay(t *testing.T) {
	f := macSetup(t)
	other := filepath.Join(f.system, "Pad.app")
	makeBundle(t, other, "org.other.Pad")
	if _, err := Install(context.Background(), &Options{App: App{ID: testID, Name: "Pad"}}); !errors.Is(err, ErrExists) {
		t.Fatalf("Install = %v", err)
	}
	if id, _ := bundleID(other); id != "org.other.Pad" || !exists(f.src) {
		t.Error("other bundle or source touched")
	}
	os.RemoveAll(other)
	makeBundle(t, other, testID)
	if _, err := Install(context.Background(), &Options{App: App{ID: testID, Name: "Pad"}}); err != nil {
		t.Fatalf("over an older copy: %v", err)
	}
	if ents, _ := os.ReadDir(f.trash); len(ents) != 1 {
		t.Error("older copy not trashed")
	}
}

// TestMacTamperedRecord: Uninstall trashes nothing whose identifier is
// not the record's, and refuses a record naming another folder.
func TestMacTamperedRecord(t *testing.T) {
	f := macSetup(t)
	ctx := context.Background()
	inst, err := Install(ctx, &Options{App: App{ID: testID, Name: "Pad"}})
	if err != nil {
		t.Fatal(err)
	}
	os.RemoveAll(inst.Dir)
	makeBundle(t, inst.Dir, "org.other.App")
	var le *LeftoverError
	if err := Uninstall(ctx, testID, nil); !errors.As(err, &le) || !exists(inst.Dir) {
		t.Fatalf("Uninstall of another app's bundle: %v", err)
	}
	d := sys.dirs()
	r := &record{Format: recordFormat, State: stateInstalled, ID: testID, Name: "Pad", Dir: filepath.Join(f.home, "Documents", "Pad.app")}
	r.Target = r.Dir
	if err := r.save(d); err != nil {
		t.Fatal(err)
	}
	if err := Uninstall(ctx, testID, nil); err == nil {
		t.Error("Uninstall accepted a record outside the Applications folders")
	}
}

func TestMacRefusals(t *testing.T) {
	f := macSetup(t)
	if _, err := Install(context.Background(), &Options{App: App{ID: "org.example.Other", Name: "Pad"}}); err == nil {
		t.Error("Install accepted a bundle of another ID")
	}
	if _, err := Install(context.Background(), &Options{App: App{ID: testID, Name: "Pad"}, Dir: f.user}); err == nil {
		t.Error("Options.Dir accepted on macOS")
	}
	sys.source = func() (string, bool, error) { return "/usr/local/bin/pad", false, nil }
	if _, err := Install(context.Background(), &Options{App: App{ID: testID, Name: "Pad"}}); !errors.Is(err, errNotBundle) {
		t.Errorf("Install outside a bundle = %v", err)
	}
}

func TestMacCustomDirRecord(t *testing.T) {
	f := macSetup(t)
	b := filepath.Join(f.home, "src", "Pad.app")
	makeBundle(t, b, testID)
	r := &record{Format: recordFormat, State: stateInstalled, ID: testID, Name: "Pad", Dir: b, Target: b, CustomDir: true}
	if err := r.save(sys.dirs()); err != nil {
		t.Fatal(err)
	}
	if err := Uninstall(context.Background(), testID, nil); err == nil || !exists(b) {
		t.Errorf("Uninstall of a chosen-folder record on macOS: %v", err)
	}
}
