package install

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/dirs"
)

// job is one Install run, the part every platform shares.
type job struct {
	ctx    context.Context
	opt    *Options
	d      *dirs.Dirs
	rec    *record
	w      *writer
	dir    string // the install folder
	name   string // the program's file name in dir
	target string // dir/name
	types  typesPlan
	// oldFiles are files of the earlier version where this one has a
	// folder; checkFiles finds them.
	oldFiles []string
}

// newJob reads the old record, if any, and plans the install of the
// program as name in the default folder def or opt.Dir. Nothing is
// written yet.
func newJob(ctx context.Context, opt *Options, d *dirs.Dirs, def, name string) (*job, error) {
	a := &opt.App
	dir, custom := def, false
	if opt.Dir != "" {
		if err := checkCustomDir(d, opt.Dir); err != nil {
			return nil, err
		}
		if !samePathName(opt.Dir, def) {
			dir, custom = opt.Dir, true
		}
	}
	// A folder on a share would install, and then Find, Uninstall and
	// updates would refuse its record (record.check).
	if !localPath(dir) {
		return nil, fmt.Errorf("install: the default folder %q is not on a local drive; set Options.Dir", dir)
	}
	rec := &record{Format: recordFormat, State: stateInstalling, ID: a.ID, Name: a.Name, Version: a.Version, Dir: dir, CustomDir: custom}
	if old, err := readRecord(d, a.ID); err == nil {
		// First: "uninstall first" is no help when Uninstall refuses
		// the record too.
		if err := old.usable(d); err != nil {
			return nil, err
		}
		if opt.Dir != "" && old.CustomDir && samePathName(old.Dir, opt.Dir) {
			// Up to 0.3 the default folder in another case counted as the
			// caller's own.
			dir, custom = opt.Dir, true
			rec.Dir, rec.CustomDir = dir, custom
		}
		if !samePathName(old.Dir, dir) || old.CustomDir != custom {
			return nil, fmt.Errorf("install: already installed in %s; uninstall first to change the folder", old.Dir)
		}
		// Keep what the old install wrote, so Uninstall still finds it.
		rec.Files, rec.Dirs, rec.Types, rec.Registry = old.Files, old.Dirs, old.Types, old.Registry
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	rs, err := rec.roots(d)
	if err != nil {
		return nil, err
	}
	j := &job{
		ctx: ctx, opt: opt, d: d, rec: rec, dir: dir, name: name,
		target: filepath.Join(dir, name),
		w:      &writer{d: d, rec: rec, roots: rs, approved: map[string]bool{}, adopt: opt.Program != "" && !custom},
		types:  planTypes(rec.Types, a.Types),
	}
	rec.Target = j.target
	rec.respell(append([]string{dir, j.target}, rs.owned...))
	return j, nil
}

// respell gives the recorded paths that name one of paths its spelling:
// where case does not count, a new version may write App.Name in another
// one. The other code compares these paths as they are written.
func (r *record) respell(paths []string) {
	for _, p := range paths {
		for i := range r.Files {
			if samePathName(r.Files[i].Path, p) {
				r.Files[i].Path = p
			}
		}
		for i := range r.Dirs {
			if samePathName(r.Dirs[i], p) {
				r.Dirs[i] = p
			}
		}
	}
}

// step reports whether Install should stop.
func (j *job) step() error { return j.ctx.Err() }

// checkFiles refuses, before anything is written, an Options.Files file
// whose place holds something Install did not write (SR0 M3).
func (j *job) checkFiles() error {
	if j.opt.Files == nil {
		return nil
	}
	files := j.opt.Files
	return fs.WalkDir(files, ".", func(p string, de fs.DirEntry, err error) error {
		if err != nil || de.IsDir() || !de.Type().IsRegular() || j.placedAlone(p) {
			return err
		}
		sum := func() (string, error) {
			f, err := files.Open(p)
			if err != nil {
				return "", err
			}
			defer f.Close()
			return hashReader(f)
		}
		full := filepath.Join(j.dir, filepath.FromSlash(p))
		// A file where the new version has a folder.
		for d := filepath.Dir(full); within(d, j.dir); d = filepath.Dir(d) {
			if fi, err := os.Lstat(d); err == nil && !fi.IsDir() && !slices.Contains(j.oldFiles, d) {
				if e, ok := j.rec.entry(d); !ok || samePathName(d, j.target) || !fi.Mode().IsRegular() || e.Link != "" || j.w.check(d, nil) != nil {
					return fmt.Errorf("%w: %s", ErrExists, d)
				}
				j.oldFiles = append(j.oldFiles, d)
			}
		}
		if slices.ContainsFunc(j.oldFiles, func(d string) bool { return within(full, d) }) {
			return nil
		}
		return j.w.check(full, sum)
	})
}

// placedAlone reports whether the file at p in Options.Files is left out
// of the copy: the program is placed on its own, and so is a file of its
// name.
func (j *job) placedAlone(p string) bool {
	return path.Clean(p) == j.name || p == j.opt.Program
}

// copyFiles copies Options.Files into the install folder, without the
// files placedAlone names.
func (j *job) copyFiles() error {
	if j.opt.Files == nil {
		return nil
	}
	files := j.opt.Files
	names := map[string]string{} // the place of each file, and its name
	var places []string
	err := fs.WalkDir(files, ".", func(p string, de fs.DirEntry, err error) error {
		if err == nil && de.Type().IsRegular() && !j.placedAlone(p) {
			full := filepath.Join(j.dir, filepath.FromSlash(p))
			names[full] = p
			places = append(places, full)
		}
		return err
	})
	if err == nil {
		err = j.w.planAll(places, func(place string) (string, error) {
			f, err := files.Open(names[place])
			if err != nil {
				return "", err
			}
			defer f.Close()
			return hashReader(f)
		})
	}
	if err != nil {
		return fmt.Errorf("install: copying files: %w", err)
	}
	for _, p := range j.oldFiles {
		if e, ok := j.rec.entry(p); !ok || !j.w.roots.removeEntry(e) {
			return fmt.Errorf("install: copying files: %w: %s", ErrExists, p)
		}
		j.rec.Files = slices.DeleteFunc(j.rec.Files, func(e entry) bool { return samePathName(e.Path, p) })
	}
	j.w.batch = true
	defer func() { j.w.batch = false }()
	err = fs.WalkDir(files, ".", func(p string, de fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := j.step(); err != nil {
			return err
		}
		full := filepath.Join(j.dir, filepath.FromSlash(p))
		if de.IsDir() {
			return j.w.mkdirAll(full)
		}
		if !de.Type().IsRegular() || j.placedAlone(p) {
			return nil
		}
		fi, err := de.Info()
		if err != nil {
			return err
		}
		f, err := files.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		perm := fs.FileMode(0o644)
		if fi.Mode()&0o111 != 0 {
			perm = 0o755
		}
		return j.w.writeFile(full, f, perm)
	})
	if serr := j.w.save(); err == nil { // what saveSoon left out, also after a failure
		err = serr
	}
	if err != nil {
		return fmt.Errorf("install: copying files: %w", err)
	}
	return nil
}

// removeOld removes what an earlier version installed and this one does
// not have: a library that stays beside the program could still be
// loaded. Uninstall's rules hold, so a file the user changed stays, and
// stays recorded. Only for a setup program, whose Files are all there is.
func (j *job) removeOld(keep ...string) error {
	if j.opt.Program == "" {
		return nil
	}
	have := map[string]bool{}
	for _, k := range keep {
		have[pathKey(k)] = true
	}
	err := fs.WalkDir(j.opt.Files, ".", func(p string, de fs.DirEntry, err error) error {
		if err == nil && !de.IsDir() && !j.placedAlone(p) {
			have[pathKey(filepath.Join(j.dir, filepath.FromSlash(p)))] = true
		}
		return err
	})
	if err != nil {
		return err
	}
	n := len(j.rec.Files)
	j.rec.Files = slices.DeleteFunc(j.rec.Files, func(e entry) bool {
		return !have[pathKey(e.Path)] && within(e.Path, j.dir) && j.w.roots.removeEntry(e)
	})
	if len(j.rec.Files) == n {
		return nil
	}
	return j.w.save()
}

// settle ends what stopped installs left open in the record: which
// content a file has, and files that were planned and are not there, or
// are not what was planned.
func (r *record) settle() {
	r.Files = slices.DeleteFunc(r.Files, func(e entry) bool {
		// A folder is where an earlier version had this file.
		if fi, err := os.Lstat(e.Path); err == nil && fi.IsDir() {
			return true
		} else if e.SHA256 != "" || e.Link != "" {
			return false
		} else if errors.Is(err, fs.ErrNotExist) {
			return true
		}
		if e.Next == "" {
			return false
		}
		cur, err := hashFile(e.Path)
		return err == nil && cur != e.Next
	})
	for i := range r.Files {
		e := &r.Files[i]
		if e.Next == "" {
			continue
		}
		// A file that cannot be read now keeps both: without a hash, any
		// content would count as Install's.
		if cur, err := hashFile(e.Path); err == nil {
			if cur == e.Next {
				e.SHA256 = cur
			}
			e.Next = ""
		}
	}
}

// finish marks the record installed.
func (j *job) finish() (*Installation, error) {
	j.rec.settle()
	j.rec.State = stateInstalled
	j.rec.Installed = sys.now().UTC().Truncate(time.Second)
	if err := j.w.save(); err != nil {
		return nil, err
	}
	a := &j.opt.App
	return &Installation{
		ID: a.ID, Version: a.Version, Dir: j.dir, Target: j.target,
		Installed: j.rec.Installed, DesktopShortcut: desktopShortcut(j.d, j.rec),
		DefaultsErr: j.w.defaultsErr,
	}, nil
}

// desktopShortcut reports whether the record lists a Desktop shortcut
// that is still there. Only Windows has them.
func desktopShortcut(d *dirs.Dirs, r *record) bool {
	if runtime.GOOS != "windows" {
		return false
	}
	pf, err := platformRoots(d, r.ID, r.Name)
	if err != nil {
		return false
	}
	p := filepath.Join(pf.others[1], shortcutName(&App{Name: r.Name}))
	e, ok := r.entry(p)
	if !ok {
		return false
	}
	// Not one the user put there under the same name.
	if sum, err := hashFile(p); err != nil || e.has(sum) {
		return err == nil
	}
	rs, err := r.roots(d)
	if err != nil {
		return false
	}
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	return rs.ourShortcut(p, f, r.Target)
}
