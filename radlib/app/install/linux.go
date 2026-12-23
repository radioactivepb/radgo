//go:build unix && !darwin

package install

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/png"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"git.radon.win/radon/radgo/radlib/encoding/desktopentry"
	"git.radon.win/radon/radgo/radlib/sys/assoc"
	"git.radon.win/radon/radgo/radlib/sys/dirs"
)

// systemPrefixes hold programs a package manager or the system owns.
var systemPrefixes = []string{"/usr/", "/bin/", "/sbin/", "/lib/", "/lib64/", "/opt/", "/snap/", "/app/", "/nix/store/", "/gnu/store/"}

// platformRoots returns the default install folder and the folders
// Install writes menus, icons and links to.
func platformRoots(d *dirs.Dirs, id, _ string) (*folders, error) {
	data := d.DataHome()
	if data == "" || !filepath.IsAbs(data) || d.BinHome() == "" {
		return nil, errors.New("install: no home folder")
	}
	f := &folders{
		def: filepath.Join(data, id),
		others: []string{
			filepath.Join(data, "applications"),
			filepath.Join(data, "icons", "hicolor"),
			d.BinHome(),
		},
		owned: []string{filepath.Join(data, "applications", id+".desktop")},
	}
	for _, n := range iconSizes {
		f.owned = append(f.owned, iconPath(data, n, id))
	}
	return f, nil
}

func install(ctx context.Context, opt *Options) (*Installation, error) {
	a := &opt.App
	src, isAppImage, err := sys.source()
	if err != nil {
		return nil, fmt.Errorf("install: finding the running program: %w", err)
	}
	for _, p := range systemPrefixes {
		if strings.HasPrefix(src, p) {
			return nil, fmt.Errorf("%w (runs from %s)", ErrManaged, src)
		}
	}
	d := sys.dirs()
	pf, err := platformRoots(d, a.ID, a.Name)
	if err != nil {
		return nil, err
	}
	def := pf.def
	name := filepath.Base(src)
	if isAppImage {
		name = a.ID + ".AppImage"
	}
	j, err := newJob(ctx, opt, d, def, name)
	if err != nil {
		return nil, err
	}
	w, rec, dir, target := j.w, j.rec, j.dir, j.target
	data := d.DataHome()
	desktop := filepath.Join(data, "applications", a.ID+".desktop")
	var link string
	if opt.Command != "" {
		link = filepath.Join(d.BinHome(), opt.Command)
	}

	// Refuse before writing anything (SR0 M3). Each write checks again.
	if err := checkDesktopFree(w, desktop); err != nil {
		return nil, err
	}
	if link != "" {
		if err := w.checkLink(link); err != nil {
			return nil, err
		}
	}
	if !samePath(src, target) {
		if err := w.check(target, nil); err != nil {
			return nil, err
		}
	}
	if a.Icon != nil {
		for _, n := range iconSizes {
			if err := w.check(iconPath(data, n, a.ID), nil); err != nil {
				return nil, err
			}
		}
	}
	if err := j.checkFiles(); err != nil {
		return nil, err
	}
	if err := w.save(); err != nil {
		return nil, err
	}

	if err := w.mkdirAll(dir); err != nil {
		return nil, err
	}
	if err := j.copyFiles(); err != nil {
		return nil, err
	}
	if err := j.step(); err != nil {
		return nil, err
	}
	if !samePath(src, target) {
		if err := placeProgram(w, src, target, isAppImage && !opt.KeepSource); err != nil {
			return nil, fmt.Errorf("install: copying the program: %w", err)
		}
	} else if _, ok := rec.entry(target); !ok {
		if err := w.plan(target); err != nil {
			return nil, err
		}
		if err := w.rehash(target); err != nil {
			return nil, err
		}
	}

	icon := ""
	if a.Icon != nil {
		hicolor := filepath.Join(data, "icons", "hicolor")
		for _, n := range iconSizes {
			if err := j.step(); err != nil {
				return nil, err
			}
			img := a.Icon(n)
			if img == nil {
				continue
			}
			var buf bytes.Buffer
			if err := png.Encode(&buf, img); err != nil {
				return nil, fmt.Errorf("install: icon %d: %w", n, err)
			}
			if err := w.writeFile(iconPath(data, n, a.ID), &buf, 0o644); err != nil {
				return nil, err
			}
			icon = a.ID
		}
		now := sys.now()
		os.Chtimes(hicolor, now, now) // icon caches look at the theme folder's time
	}

	app := assoc.App{ID: a.ID, Name: a.Name, Exec: []string{target}, Icon: icon}
	if err := unregisterOld(ctx, w, j.types, app); err != nil {
		return nil, err
	}
	e := desktopentry.Entry{
		Type: "Application", Name: a.Name, Comment: a.Summary, Icon: icon,
		Exec: desktopentry.QuoteArgs([]string{target}), TryExec: target,
		Categories: a.Categories,
		Extra:      map[string]string{"X-Radlib-Install": "true"},
	}
	if !j.types.unregister {
		// The types are registered already (planTypes): keep them, and
		// any the program registered itself at run time.
		e.MimeType = keptTypes(w, desktop)
		// A menu entry that lost them (deleted, edited) is a repair:
		// register again.
		for _, m := range mimeNames(&a.Types) {
			if !slices.Contains(e.MimeType, m) {
				j.types.register = true
			}
		}
	}
	if !emptyTypes(&a.Types) || len(e.MimeType) > 0 {
		e.Exec += " %U"
	}
	if err := w.writeFile(desktop, bytes.NewReader(e.File().Bytes()), 0o644); err != nil {
		return nil, err
	}
	if j.types.register {
		err := registerNew(ctx, w, j.types, app, a.Types)
		// assoc adds MimeType to our desktop file in place, also when it
		// fails later on: record the new content either way, so Uninstall
		// still knows the file as ours.
		if herr := w.rehash(desktop); err == nil {
			err = herr
		}
		if err != nil {
			return nil, err
		}
	}
	if j.types.unregister && !j.types.register {
		// unregisterOld refreshed while the old entry still named the
		// types; a registration would have refreshed again.
		refreshDesktopDatabase(ctx, data)
	}
	if link != "" {
		if err := w.symlink(target, link); err != nil {
			return nil, err
		}
	}
	return j.finish()
}

// refreshDesktopDatabase rebuilds mimeinfo.cache from the desktop files
// there are now, when the tool is installed. A failure is not an error:
// desktops skip entries whose file is gone.
func refreshDesktopDatabase(ctx context.Context, data string) {
	p, err := exec.LookPath("update-desktop-database")
	if err != nil {
		return
	}
	apps := filepath.Join(data, "applications")
	if _, err := os.Stat(apps); err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	exec.CommandContext(ctx, p, apps).Run()
}

// keptTypes returns the MimeType list of the desktop file Install is
// about to replace, when that file is radlib's: types the program
// registered with sys/assoc at run time survive a reinstall.
func keptTypes(w *writer, desktop string) []string {
	if fi, err := os.Lstat(desktop); err != nil || !fi.Mode().IsRegular() || fi.Size() > 1<<20 || w.check(desktop, nil) != nil {
		return nil
	}
	b, err := os.ReadFile(desktop)
	if err != nil {
		return nil
	}
	f, err := desktopentry.ParseBytes(b)
	if err != nil {
		return nil
	}
	if g := f.Group("Desktop Entry"); g != nil {
		return g.Strings("MimeType")
	}
	return nil
}

func iconPath(data string, n int, id string) string {
	return filepath.Join(data, "icons", "hicolor", fmt.Sprintf("%dx%d", n, n), "apps", id+".png")
}

// checkDesktopFree refuses to replace a desktop file that neither this
// install's record nor radlib wrote (SR0 M3). One the record does not
// list but radlib marked (X-Radlib-Install from an install whose record
// is gone, X-Radlib-Assoc from sys/assoc) may be replaced. One the
// record lists but someone changed (a menu editor keeps the marker) is
// the user's now.
func checkDesktopFree(w *writer, desktop string) error {
	err := w.check(desktop, nil)
	if _, listed := w.rec.entry(desktop); err == nil || listed {
		return err
	}
	fi, err := os.Lstat(desktop)
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() || fi.Size() > 1<<20 {
		return fmt.Errorf("%w: %s", ErrExists, desktop)
	}
	b, err := os.ReadFile(desktop)
	if err != nil {
		return err
	}
	f, err := desktopentry.ParseBytes(b)
	if err == nil {
		if g := f.Group("Desktop Entry"); g != nil && (g.Bool("X-Radlib-Install") || g.Bool("X-Radlib-Assoc")) {
			w.approved[desktop] = true
			return nil
		}
	}
	return fmt.Errorf("%w: %s", ErrExists, desktop)
}

// placeProgram puts the program at target: a rename when move is set and
// both are on one file system, otherwise a copy (and then, with move,
// the source is removed).
func placeProgram(w *writer, src, target string, move bool) error {
	if fi, err := os.Lstat(target); err == nil && fi.IsDir() {
		return fmt.Errorf("%s is in the way (a folder)", target)
	}
	if move {
		if err := w.check(target, func() (string, error) { return hashFile(src) }); err != nil {
			return err
		}
		if err := w.plan(target); err != nil {
			return err
		}
		// The mode a copy gets, not the download's, which may let others
		// write the program. A file of another owner cannot be changed:
		// that one is copied.
		if os.Chmod(src, 0o755) == nil && os.Rename(src, target) == nil {
			return w.rehash(target)
		}
	}
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	err = w.writeFile(target, f, 0o755)
	f.Close()
	if err == nil && move {
		os.Remove(src)
	}
	return err
}

func uninstall(ctx context.Context, d *dirs.Dirs, r *record) error {
	rs, err := r.roots(d)
	if err != nil {
		return err
	}
	// Always: the program may have registered types at run time. A
	// failure here does not stop the removal of files (it is reported
	// with them), so Uninstall can always finish.
	assocErr := assocSys.unregister(ctx, assoc.App{ID: r.ID, Name: r.Name})
	var left []string
	for i := len(r.Files) - 1; i >= 0; i-- {
		if !rs.removeEntry(r.Files[i]) {
			left = append(left, r.Files[i].Path)
		}
	}
	left = append(left, rs.removeUpdateFiles()...)
	left = append(left, rs.removeDirs(r.Dirs)...)
	if data := d.DataHome(); data != "" {
		now := sys.now()
		os.Chtimes(filepath.Join(data, "icons", "hicolor"), now, now)
		// Unregistering refreshed the database while the menu entry was
		// still there (#178).
		refreshDesktopDatabase(ctx, data)
	}
	if err := r.remove(d); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if len(left) > 0 {
		return errors.Join(assocErr, &LeftoverError{Paths: left})
	}
	return assocErr
}

func relaunch(target string, args []string) error {
	cmd := exec.Command(target, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, nil, nil
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
