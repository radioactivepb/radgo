package install

import (
	"context"
	"path/filepath"
	"testing"

	"git.radon.win/radon/radgo/radlib/sys/dirs"
)

// The decision Install makes on Windows when a new version changes only the
// case of the install folder's name: it is the same folder, and what the
// record says of it takes the new spelling, so that Uninstall, which looks
// at the paths as they are written, still finds the folder. With a folder of
// the caller's own (Options.Dir), because Linux names its own by App.ID.
func TestNewJobCaseOnly(t *testing.T) {
	f := setup(t, false)
	old := foldCase
	defer func() { foldCase = old }()
	was, now := filepath.Join(f.home, "Apps", "Pad"), filepath.Join(f.home, "Apps", "PAD")
	other := filepath.Join(f.home, "Apps", "Pad Pro")
	d := dirs.Default()
	rec := &record{
		Format: recordFormat, State: stateInstalled, ID: testID, Name: "Pad", Dir: was, CustomDir: true, Target: filepath.Join(was, "Pad.exe"),
		Dirs:  []string{was, filepath.Join(was, "lib")},
		Files: []entry{{Path: filepath.Join(was, "Pad.exe"), SHA256: "1"}, {Path: filepath.Join(was, "lib", "x"), SHA256: "2"}},
	}
	if err := rec.save(d); err != nil {
		t.Fatal(err)
	}
	job := func(dir string) (*job, error) {
		return newJob(context.Background(), &Options{App: App{ID: testID, Name: "PAD"}, Dir: dir}, d, filepath.Join(f.data, testID), "PAD.exe")
	}
	if _, err := job(now); err == nil {
		t.Error("where case counts, another folder was accepted")
	}
	foldCase = true
	if _, err := job(other); err == nil {
		t.Error("another folder was accepted")
	}
	// Up to 0.3 the default folder in another case was recorded as the
	// caller's own.
	if j, err := newJob(context.Background(), &Options{App: App{ID: testID, Name: "PAD"}, Dir: was}, d, now, "PAD.exe"); err != nil || !j.rec.CustomDir || j.rec.Dir != was {
		t.Errorf("the default folder in another case: %+v, %v", j, err)
	}
	j, err := job(now)
	if err != nil {
		t.Fatal(err)
	}
	r := j.rec
	if r.Dir != now || r.Target != filepath.Join(now, "PAD.exe") || !r.CustomDir {
		t.Errorf("record: Dir %q, Target %q, CustomDir %v", r.Dir, r.Target, r.CustomDir)
	}
	if e, ok := r.entry(r.Target); !ok || e.Path != r.Target || e.SHA256 != "1" || len(r.Files) != 2 {
		t.Errorf("files: %+v", r.Files)
	}
	if _, rel, ok := j.w.roots.locateDir(r.Dirs[0]); !ok || rel != "PAD" {
		t.Errorf("Uninstall does not find the folder %q", r.Dirs[0])
	}
}
