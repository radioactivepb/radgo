//go:build darwin

package install

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"git.radon.win/radon/radgo/radlib/internal/lsreg"
	"git.radon.win/radon/radgo/radlib/sys/assoc"
	"git.radon.win/radon/radgo/radlib/sys/dirs"
	"git.radon.win/radon/radgo/radlib/sys/trash"
)

// macHost is what the macOS install reads from and changes, so tests
// can point it at temporary folders.
type macHost struct {
	// apps returns /Applications and ~/Applications.
	apps     func(d *dirs.Dirs) (system, user string)
	writable func(dir string) bool
	trash    func(ctx context.Context, path string) error
	// original returns the path a translocated bundle was opened from.
	original func(path string) (string, error)
	// register tells Launch Services about the bundle at path.
	register func(path string) error
}

var macSys = macHost{
	apps: func(d *dirs.Dirs) (string, string) {
		if d.Home() == "" {
			return "/Applications", ""
		}
		return "/Applications", filepath.Join(d.Home(), "Applications")
	},
	writable: func(dir string) bool { return syscall.Access(dir, 2) == nil }, // W_OK
	trash:    trash.Move,
	original: originalPath,
	register: lsreg.RegisterBundle,
}

// The bundle is registered by the App.ID that Install checked against its
// Info.plist. assoc.RegisterContext would ask the running program's own
// bundle, which has no identifier once its files have moved (#106).
func init() { assocSys.register = setDefaults }

func setDefaults(ctx context.Context, app assoc.App, t assoc.Types) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("install: %w", err)
	}
	files := make([]lsreg.File, len(t.Files))
	for i, f := range t.Files {
		files[i] = lsreg.File{MIME: f.MIME, UTI: f.UTI}
	}
	if err := lsreg.SetDefaults(app.ID, t.Schemes, files); err != nil {
		return fmt.Errorf("install: registering the file types: %w", err)
	}
	return nil
}

func platformRoots(d *dirs.Dirs, id, name string) (*folders, error) {
	system, user := macSys.apps(d)
	return macFolders(system, user, name)
}

func install(ctx context.Context, opt *Options) (*Installation, error) {
	a := &opt.App
	if opt.Dir != "" {
		return nil, errors.New("install: Options.Dir is not supported on macOS")
	}
	exe, _, err := sys.source()
	if err != nil {
		return nil, fmt.Errorf("install: finding the running program: %w", err)
	}
	src := bundleOf(exe)
	if src == "" {
		return nil, errNotBundle
	}
	if translocated(src) {
		if src, err = macSys.original(src); err != nil {
			return nil, fmt.Errorf("install: finding where the app was opened from: %w", err)
		}
	}
	if id, err := bundleID(src); err != nil {
		return nil, err
	} else if id != a.ID {
		return nil, fmt.Errorf("install: the bundle's identifier %q is not App.ID %q", id, a.ID)
	}
	d := sys.dirs()
	pf, err := platformRoots(d, a.ID, a.Name)
	if err != nil {
		return nil, err
	}
	// The folder: the one an earlier install used, else /Applications
	// when it is writable (it is for an admin user), else ~/Applications.
	def := pf.def
	if old, err := readRecord(d, a.ID); err == nil && old.Dir == pf.alt[0] {
		def = old.Dir
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	} else if err != nil && !macSys.writable(filepath.Dir(pf.def)) {
		def = pf.alt[0]
	}
	j, err := newJob(ctx, opt, d, def, "")
	if err != nil {
		return nil, err
	}
	dest := j.dir
	if !samePath(src, dest) {
		// SR0 M2: only a bundle of the same app is moved to the Trash.
		if _, err := os.Lstat(dest); err == nil {
			if id, err := bundleID(dest); err != nil || id != a.ID {
				return nil, fmt.Errorf("%w: %s", ErrExists, dest)
			}
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}
	if err := j.w.save(); err != nil {
		return nil, err
	}
	if err := j.step(); err != nil {
		return nil, err
	}
	if !samePath(src, dest) {
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return nil, err
		}
		// The old copy moves aside first and goes to the Trash only once
		// the new one is in place; if placing fails, it comes back.
		var old string
		if _, err := os.Lstat(dest); err == nil {
			// Check again just before: SR0 M2.
			if id, err := bundleID(dest); err != nil || id != a.ID {
				return nil, fmt.Errorf("%w: %s", ErrExists, dest)
			}
			// The name app/update uses for a copy moved aside, so a later
			// Uninstall finds it if this install stops part way.
			old = filepath.Join(filepath.Dir(dest), "."+filepath.Base(dest)+".old-"+randomHex(6))
			if err := os.Rename(dest, old); err != nil {
				return nil, err
			}
		}
		if err := placeBundle(ctx, src, dest, !opt.KeepSource); err != nil {
			if old != "" {
				if rerr := os.Rename(old, dest); rerr != nil {
					return nil, fmt.Errorf("install: moving the app: %w (the old copy stays at %s: %v)", err, old, rerr)
				}
			}
			return nil, fmt.Errorf("install: moving the app: %w", err)
		}
		if old != "" {
			if err := macSys.trash(ctx, old); err != nil {
				return nil, fmt.Errorf("install: moving the old copy (%s) to the Trash: %w", old, err)
			}
		}
	}
	// Launch Services takes the types from the bundle's Info.plist, so it
	// must know the bundle in its new place before the app can become
	// their default (see planTypes). If either fails, the app stays where
	// it is and the record says Partial: Uninstall and a second Install
	// both work from there.
	app := assoc.App{ID: a.ID, Name: a.Name}
	if j.types.register {
		if err := macSys.register(dest); err != nil {
			return nil, fmt.Errorf("install: registering the app: %w", err)
		}
	}
	if err := unregisterOld(ctx, j.w, j.types, app); err != nil {
		return nil, err
	}
	if err := registerNew(ctx, j.w, j.types, app, a.Types); err != nil {
		return nil, err
	}
	return j.finish()
}

// placeBundle moves (or with move false copies) the bundle src to dest:
// a rename on one volume, otherwise a copy beside dest and a rename,
// then the source goes to the Trash. The quarantine attribute is kept:
// Install does not bypass Gatekeeper.
func placeBundle(ctx context.Context, src, dest string, move bool) error {
	if move {
		err := os.Rename(src, dest)
		if err == nil || !errors.Is(err, syscall.EXDEV) {
			return err
		}
	}
	tmp, err := os.MkdirTemp(filepath.Dir(dest), ".radlib-install-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	// ditto keeps symlinks (framework Versions/Current), modes, extended
	// attributes (quarantine) and ACLs, which a code signature needs.
	staged := filepath.Join(tmp, filepath.Base(dest))
	if out, err := exec.CommandContext(ctx, "/usr/bin/ditto", src, staged).CombinedOutput(); err != nil {
		os.RemoveAll(tmp) // only the copy just made
		return fmt.Errorf("ditto: %v: %s", err, strings.TrimSpace(string(out)))
	}
	if err := os.Rename(staged, dest); err != nil {
		os.RemoveAll(tmp)
		return err
	}
	if move {
		// The app is in place: a source that cannot go to the Trash (a
		// read-only disk image) stays where it is.
		macSys.trash(ctx, src)
	}
	return nil
}

// uninstall moves the bundle to the Trash, when it is a folder (not a
// link) in one of the two Applications folders and its identifier is
// the record's ID; with it go what app/update left beside it. Nothing
// is deleted: the user can take it back from the Trash.
func uninstall(ctx context.Context, d *dirs.Dirs, r *record) error {
	if _, err := r.roots(d); err != nil {
		return err
	}
	assocErr := assocSys.unregister(ctx, assoc.App{ID: r.ID, Name: r.Name})
	var left []string
	trashOurs := func(p string) {
		fi, err := os.Lstat(p)
		if errors.Is(err, fs.ErrNotExist) {
			return
		}
		if err != nil || !fi.IsDir() {
			left = append(left, p)
			return
		}
		if id, err := bundleID(p); err != nil || id != r.ID || macSys.trash(ctx, p) != nil {
			left = append(left, p)
		}
	}
	trashOurs(r.Dir)
	if names, err := readNames(filepath.Dir(r.Dir)); err == nil {
		for _, n := range updateFiles(names, filepath.Base(r.Dir)) {
			trashOurs(filepath.Join(filepath.Dir(r.Dir), n))
		}
	}
	if err := r.remove(d); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if len(left) > 0 {
		return errors.Join(assocErr, &LeftoverError{Paths: left})
	}
	return assocErr
}

func randomHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func readNames(dir string) ([]string, error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.Readdirnames(-1)
}

func relaunch(target string, args []string) error {
	if !strings.HasSuffix(target, ".app") {
		return errNotBundle
	}
	cmd := exec.Command("/usr/bin/open", append([]string{"-n", target, "--args"}, args...)...)
	return cmd.Run()
}
