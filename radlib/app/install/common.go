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
		dir, custom = opt.Dir, opt.Dir != def
	}
	rec := &record{Format: recordFormat, State: stateInstalling, ID: a.ID, Name: a.Name, Version: a.Version, Dir: dir, CustomDir: custom}
	if old, err := readRecord(d, a.ID); err == nil {
		// First: "uninstall first" is no help when Uninstall refuses
		// the record too.
		if err := old.usable(d); err != nil {
			return nil, err
		}
		if old.Dir != dir || old.CustomDir != custom {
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
		w:      &writer{d: d, rec: rec, roots: rs, approved: map[string]bool{}},
		types:  planTypes(rec.Types, a.Types),
	}
	rec.Target = j.target
	return j, nil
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
		return j.w.check(filepath.Join(j.dir, filepath.FromSlash(p)), sum)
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
	err := fs.WalkDir(files, ".", func(p string, de fs.DirEntry, err error) error {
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
	if err != nil {
		return fmt.Errorf("install: copying files: %w", err)
	}
	return nil
}

// finish marks the record installed.
func (j *job) finish() (*Installation, error) {
	j.rec.State = stateInstalled
	j.rec.Installed = sys.now().UTC().Truncate(time.Second)
	if err := j.w.save(); err != nil {
		return nil, err
	}
	a := &j.opt.App
	return &Installation{
		ID: a.ID, Version: a.Version, Dir: j.dir, Target: j.target,
		Installed: j.rec.Installed, DesktopShortcut: desktopShortcut(j.d, j.rec),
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
	if _, ok := r.entry(p); !ok {
		return false
	}
	_, err = os.Lstat(p)
	return err == nil
}
