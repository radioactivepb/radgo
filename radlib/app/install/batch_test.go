//go:build linux

package install

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func manyFiles(n int, content string) fstest.MapFS {
	m := fstest.MapFS{}
	for i := range n {
		m[fmt.Sprintf("d%d/a fairly long file name, as some packages have %d.txt", i%50, i)] = &fstest.MapFile{Data: []byte(content)}
	}
	return m
}

// TestManyFiles: an install of thousands of files can be found, updated
// and uninstalled again (its record used to grow past what Find reads),
// and does not write the record for each file.
func TestManyFiles(t *testing.T) {
	n := 6000
	if testing.Short() {
		n = 500
	}
	f := setup(t, false)
	ctx := context.Background()
	for _, content := range []string{"one", "two"} {
		if _, err := Install(ctx, &Options{App: App{ID: testID, Name: "Pad"}, Files: manyFiles(n, content), KeepSource: true}); err != nil {
			t.Fatal(err)
		}
		if inst, err := Find(testID); err != nil || inst == nil || inst.Partial {
			t.Fatalf("Find: %+v, %v", inst, err)
		}
	}
	if err := Uninstall(ctx, testID, nil); err != nil {
		t.Fatal(err)
	}
	if exists(filepath.Join(f.data, testID)) {
		t.Error("the install folder stayed")
	}
}

// TestStoppedUpdateIsKnown: an update that stops between two saves of the
// record leaves no file that a third version, or Uninstall, takes for
// the user's.
func TestStoppedUpdateIsKnown(t *testing.T) {
	for _, uninstall := range []bool{false, true} {
		f := setup(t, false)
		opt := func(content string) *Options {
			return &Options{App: App{ID: testID, Name: "Pad"}, Files: manyFiles(20, content), KeepSource: true}
		}
		ctx := context.Background()
		if _, err := Install(ctx, opt("one")); err != nil {
			t.Fatal(err)
		}
		// The record as it is on disk while files are being replaced.
		stop, cancel := context.WithCancel(ctx)
		rec := filepath.Join(f.data, "radlib-install", testID+".json")
		var saved []byte
		files := &stopFS{MapFS: opt("two").Files.(fstest.MapFS), after: 30, stop: func() {
			saved, _ = os.ReadFile(rec)
			cancel()
		}}
		o := opt("two")
		o.Files = files
		if _, err := Install(stop, o); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		if err := os.WriteFile(rec, saved, 0o600); err != nil { // as after a power cut
			t.Fatal(err)
		}
		if !strings.Contains(string(saved), "|") {
			t.Fatal("the record does not name the new content")
		}
		if uninstall {
			if err := Uninstall(ctx, testID, nil); err != nil {
				t.Error(err)
			}
			continue
		}
		if _, err := Install(ctx, opt("three")); err != nil {
			t.Error(err)
		}
		if b, _ := os.ReadFile(rec); strings.Contains(string(b), "|") {
			t.Error("a finished record still names content to come")
		}
	}
}

// stopFS calls stop at the after-th Open of a file.
type stopFS struct {
	fstest.MapFS
	after int
	stop  func()
}

func (s *stopFS) Open(name string) (fs.File, error) {
	if strings.HasSuffix(name, ".txt") {
		if s.after--; s.after == 0 {
			s.stop()
		}
	}
	return s.MapFS.Open(name)
}

// TestConfirm: Confirm sees what is installed now, and its error leaves
// everything as it was.
func TestConfirm(t *testing.T) {
	setup(t, false)
	ctx := context.Background()
	no := errors.New("no")
	var got []*Installation
	opt := &Options{App: App{ID: testID, Name: "Pad", Version: "1"}, KeepSource: true, Confirm: func(old *Installation) error {
		got = append(got, old)
		return no
	}}
	if _, err := Install(ctx, opt); err != no || got[0] != nil {
		t.Fatal(err, got)
	}
	if inst, err := Find(testID); inst != nil || err != nil {
		t.Fatalf("installed all the same: %+v, %v", inst, err)
	}
	c := opt.Confirm
	opt.Confirm = nil
	if _, err := Install(ctx, opt); err != nil {
		t.Fatal(err)
	}
	opt.Confirm, opt.App.Version = c, "2"
	if _, err := Install(ctx, opt); err != no || got[1] == nil || got[1].Version != "1" || time.Since(got[1].Installed) > time.Hour {
		t.Fatal(err, got)
	}
}

// TestUserFileAtPlannedPlace: a file that the user makes where a stopped
// update would have put one stays the user's.
func TestUserFileAtPlannedPlace(t *testing.T) {
	f := setup(t, false)
	ctx, app := context.Background(), App{ID: testID, Name: "Pad"}
	if _, err := Install(ctx, &Options{App: app, KeepSource: true}); err != nil {
		t.Fatal(err)
	}
	stop, cancel := context.WithCancel(ctx)
	v2 := &Options{App: app, KeepSource: true, Files: &stopFS{MapFS: fstest.MapFS{"a.txt": {Data: []byte("a")}, "settings.txt": {Data: []byte("new")}}, after: 3, stop: cancel}}
	if _, err := Install(stop, v2); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	mine := filepath.Join(f.data, testID, "settings.txt")
	if exists(mine) {
		t.Fatal("the update was to stop before settings.txt")
	}
	if err := os.WriteFile(mine, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Install(ctx, v2); !errors.Is(err, ErrExists) {
		t.Errorf("update over the user's file: %v", err)
	}
	if _, err := Install(ctx, &Options{App: app, KeepSource: true}); err != nil {
		t.Fatal(err)
	}
	var le *LeftoverError // the folder that holds it
	if err := Uninstall(ctx, testID, nil); !errors.As(err, &le) {
		t.Error(err)
	}
	if b, _ := os.ReadFile(mine); string(b) != "mine" {
		t.Errorf("the user's file is %q", b)
	}
}

// TestSameContentIsNotOurs: a program that installs again from its own
// install folder does not take the data in it for its files.
func TestSameContentIsNotOurs(t *testing.T) {
	f := setup(t, false)
	ctx, app := context.Background(), App{ID: testID, Name: "Pad"}
	if _, err := Install(ctx, &Options{App: app, KeepSource: true}); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(f.data, testID)
	notes := filepath.Join(dir, "notes.db")
	os.WriteFile(notes, []byte("x"), 0o600)
	if _, err := Install(ctx, &Options{App: app, KeepSource: true, Files: os.DirFS(dir)}); !errors.Is(err, ErrExists) {
		t.Errorf("Install: %v", err)
	}
	var le *LeftoverError // the folder that holds it
	if err := Uninstall(ctx, testID, nil); !errors.As(err, &le) {
		t.Error(err)
	}
	if !exists(notes) {
		t.Error("the user's data is gone")
	}
}

// TestUnreadableAtPlannedPlace: the same when the file could not be read
// by the install in between.
func TestUnreadableAtPlannedPlace(t *testing.T) {
	r := &record{}
	mine := filepath.Join(t.TempDir(), "settings.txt")
	if err := os.WriteFile(mine, []byte("mine"), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadFile(mine); err == nil {
		t.Skip("this user can read every file")
	}
	r.setEntry(entry{Path: mine, Next: "planned"})
	r.settle()
	if e, ok := r.entry(mine); ok && e.SHA256 == "" && e.Next == "" {
		t.Error("any content at the place now counts as Install's")
	}
}

// TestKilledLeavesNoTemp: Uninstall also removes what a killed install
// left in the folders below the install folder.
func TestKilledLeavesNoTemp(t *testing.T) {
	f := setup(t, false)
	ctx := context.Background()
	opt := &Options{App: App{ID: testID, Name: "Pad"}, KeepSource: true, Files: fstest.MapFS{"data/x/a.txt": {Data: []byte("a")}}}
	if _, err := Install(ctx, opt); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(f.data, testID)
	for _, d := range []string{"", "data", "data/x"} {
		if err := os.WriteFile(filepath.Join(dir, d, ".radlib-install-123"), []byte("half"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := Uninstall(ctx, testID, nil); err != nil {
		t.Error(err)
	}
	if exists(dir) {
		t.Error("the install folder is still there")
	}
}

// TestFileBecomesFolder: a new version may have a folder where the old
// one had a file, but not where the user changed that file.
func TestFileBecomesFolder(t *testing.T) {
	f := setup(t, false)
	ctx := context.Background()
	put := func(name string) error {
		_, err := Install(ctx, &Options{App: App{ID: testID, Name: "Pad"}, KeepSource: true, Files: fstest.MapFS{name: {Data: []byte("1")}}})
		return err
	}
	lib := filepath.Join(f.data, testID, "lib")
	if err := put("lib"); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(lib, []byte("changed"), 0o600)
	if err := put("lib/a"); !errors.Is(err, ErrExists) {
		t.Errorf("over a changed file: %v", err)
	}
	os.WriteFile(lib, []byte("1"), 0o600)
	if err := put("lib/a"); err != nil {
		t.Fatal(err)
	}
	if !exists(filepath.Join(lib, "a")) {
		t.Error("lib/a is not there")
	}
	if err := put("lib"); !errors.Is(err, ErrExists) {
		t.Errorf("a file over a folder: %v", err)
	}
	if err := Uninstall(ctx, testID, nil); err != nil {
		t.Error(err)
	}
	if exists(filepath.Dir(lib)) {
		t.Error("the install folder is still there")
	}
}
