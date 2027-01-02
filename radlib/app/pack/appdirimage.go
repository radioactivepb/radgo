package pack

import (
	"bytes"
	"debug/elf"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"git.radon.win/radon/radgo/radlib/encoding/desktopentry"
)

// AppImageFromDir builds a single-file AppImage at out from an AppDir
// that is ready: one that another tool filled, such as linuxdeploy, with
// the shared libraries and further programs the app needs. Nothing in
// the folder is added or changed. opt is as for App.AppImage;
// Executable is not used, and the runtime must be for the architecture
// of the AppDir's programs.
//
// Modes come from the disk: 0755 for folders and files that anyone may
// execute, 0644 for other files. So the image cannot be built on
// Windows, which keeps no such mode.
//
// Before writing, the folder is checked: AppRun must be an executable
// file (or lead to one), there must be one desktop entry at the top and
// the icon it names must be there too, and no symbolic link may lead
// out of the folder (an absolute one does). If AppRun is an ELF program
// it must have the runtime's architecture.
//
// Experimental: new in 1.4.
func AppImageFromDir(out, dir string, opt *AppImageOptions) error {
	if opt == nil || opt.Runtime == "" {
		return errors.New("pack: AppImage needs AppImageOptions.Runtime")
	}
	if runtime.GOOS == "windows" {
		return errors.New("pack: an AppImage from an AppDir cannot be built on Windows, which does not keep which files are programs")
	}
	rt, err := runtimeBytes(opt.Runtime, opt.UpdateInfo)
	if err != nil {
		return err
	}
	// dir may be a link; the checks and the walk want the folder.
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return fmt.Errorf("pack: AppDir: %w", err)
	}
	if fi, err := os.Stat(root); err != nil || !fi.IsDir() {
		return fmt.Errorf("pack: AppDir %s is not a folder", dir)
	}
	if err := notInside(root, out); err != nil {
		return err
	}
	if err := checkAppDir(root, rt); err != nil {
		return fmt.Errorf("pack: AppDir %s: %w", dir, err)
	}
	return writeAppImage(out, rt, appDirFS{os.DirFS(root), root, diskMode}, opt)
}

// notInside fails if out would be written into the folder root, and so
// into itself.
func notInside(root, out string) error {
	// Both are compared as absolute paths without links: the working
	// directory may be one that was reached through a link.
	abs, err := filepath.Abs(out)
	if err != nil {
		return err
	}
	if parent, err := filepath.EvalSymlinks(filepath.Dir(abs)); err == nil {
		abs = filepath.Join(parent, filepath.Base(abs))
	}
	folder, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	if folder, err = filepath.EvalSymlinks(folder); err != nil {
		return err
	}
	if rel, err := filepath.Rel(folder, abs); err == nil && filepath.IsLocal(rel) {
		return fmt.Errorf("pack: the AppImage %s would be inside its AppDir", out)
	}
	return nil
}

// diskMode is the mode an entry of a ready AppDir gets in the image.
func diskMode(_ string, m fs.FileMode) fs.FileMode {
	switch {
	case m&fs.ModeSymlink != 0:
		return fs.ModeSymlink | 0o777
	case m.IsDir():
		return fs.ModeDir | 0o755
	case m.IsRegular() && m.Perm()&0o111 != 0:
		return 0o755
	case m.IsRegular():
		return 0o644
	}
	return m // squashfs refuses it
}

// checkAppDir checks that the AppDir at root makes an AppImage that
// starts, with the runtime rt.
func checkAppDir(root string, rt []byte) error {
	var entries []string // desktop entries at the top
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == root {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		switch {
		case d.Type()&fs.ModeSymlink != 0:
			if _, err := resolveIn(root, rel); err != nil {
				return err
			}
		case !d.IsDir() && !d.Type().IsRegular():
			return fmt.Errorf("%s is not a file, folder or link", rel)
		}
		if !strings.Contains(rel, "/") && strings.HasSuffix(rel, ".desktop") {
			entries = append(entries, rel)
		}
		return nil
	})
	if err != nil {
		return err
	}
	apprun, fi, err := fileIn(root, "AppRun")
	if err != nil {
		return fmt.Errorf("AppRun: %w", err)
	}
	if fi.Mode().Perm()&0o111 == 0 {
		return errors.New("AppRun is not executable")
	}
	if err := sameMachine(apprun, rt); err != nil {
		return err
	}
	if len(entries) != 1 {
		return fmt.Errorf("there must be one desktop entry at the top, not %d (%s)", len(entries), strings.Join(entries, ", "))
	}
	p, _, err := fileIn(root, entries[0])
	if err != nil {
		return fmt.Errorf("%s: %w", entries[0], err)
	}
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()
	de, err := desktopentry.Parse(f)
	if err != nil {
		return fmt.Errorf("%s: %w", entries[0], err)
	}
	g := de.Group("Desktop Entry")
	if g == nil {
		return fmt.Errorf("%s has no [Desktop Entry] group", entries[0])
	}
	icon, _ := g.Get("Icon")
	if icon == "" || strings.ContainsAny(icon, `/\`) {
		return fmt.Errorf("%s: Icon must name an icon at the top of the folder, not %q", entries[0], icon)
	}
	names := []string{icon + ".png", icon + ".svg", icon + ".xpm"}
	if slices.Contains([]string{".png", ".svg", ".xpm"}, path.Ext(icon)) {
		names = append(names, icon)
	}
	for _, n := range names {
		if _, _, err := fileIn(root, n); err == nil {
			return nil
		}
	}
	return fmt.Errorf("%s names the icon %q, but there is no %s at the top", entries[0], icon, strings.Join(names[:3], " or "))
}

// fileIn returns the path of the regular file that name, a slash path
// below root, is or leads to.
func fileIn(root, name string) (string, fs.FileInfo, error) {
	rel, err := resolveIn(root, name)
	if err != nil {
		return "", nil, err
	}
	p := filepath.Join(root, filepath.FromSlash(rel))
	fi, err := os.Lstat(p)
	if err != nil {
		return "", nil, err
	}
	if !fi.Mode().IsRegular() {
		return "", nil, fmt.Errorf("%s is not a file", name)
	}
	return p, fi, nil
}

// resolveIn follows the links in name, a slash path below root, and
// returns the path it leads to. It fails if the way leaves root, as it
// would in the mounted image too, even if it comes back by the folder's
// name. What does not exist stays as it is.
func resolveIn(root, name string) (string, error) {
	var done []string
	todo := strings.Split(name, "/")
	links := 0
	for len(todo) > 0 {
		c := todo[0]
		todo = todo[1:]
		switch c {
		case "", ".":
			continue
		case "..":
			if len(done) == 0 {
				return "", fmt.Errorf("the link %s leads out of the folder", name)
			}
			done = done[:len(done)-1]
			continue
		}
		done = append(done, c)
		p := filepath.Join(root, filepath.Join(done...))
		fi, err := os.Lstat(p)
		if err != nil || fi.Mode()&fs.ModeSymlink == 0 {
			continue
		}
		if links++; links > 40 {
			return "", fmt.Errorf("the link %s goes in a circle", name)
		}
		target, err := os.Readlink(p)
		if err != nil {
			return "", err
		}
		if filepath.IsAbs(target) {
			return "", fmt.Errorf("the link %s leads out of the folder, to %s", name, target)
		}
		done = done[:len(done)-1]
		todo = append(strings.Split(filepath.ToSlash(target), "/"), todo...)
	}
	return path.Join(done...), nil
}

// sameMachine fails if the file at p is an ELF program for another
// architecture than the runtime rt. A script passes.
func sameMachine(p string, rt []byte) error {
	f, err := elf.Open(p)
	if err != nil {
		return nil
	}
	defer f.Close()
	r, err := elf.NewFile(bytes.NewReader(rt))
	if err != nil {
		return fmt.Errorf("runtime: %w", err)
	}
	if f.Machine != r.Machine {
		return fmt.Errorf("AppRun is a program for %s, and the runtime for %s", f.Machine, r.Machine)
	}
	return nil
}
