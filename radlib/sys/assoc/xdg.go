//go:build unix && !darwin

package assoc

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"git.radon.win/radon/radgo/radlib/encoding/desktopentry"
	"git.radon.win/radon/radgo/radlib/sys/dirs"
)

// env is where RegisterContext writes, so tests can redirect it.
var env = dirs.Default

// RegisterContext makes the program the default handler of the types.
// On Linux it writes (or updates) the program's desktop file under
// ~/.local/share/applications, a shared-mime-info package for file types
// with Patterns, and the defaults in ~/.config/mimeapps.list, then
// refreshes the desktop's caches when the tools are installed. In
// mimeapps.list the program goes first in each type's list, ahead of the
// earlier choice, also in the defaults listed under an alias of the type,
// and it is taken out of what was removed from the type under any name.
// Nothing else changes; a group added for it carries
// a comment, so that UnregisterContext can take it away again. That is
// best effort: a program that rewrites the file may drop the comment, and
// the empty group then stays. If mimeapps.list is a symbolic link, the
// file it points to is edited, and the link stays. If that file cannot be
// written, is marked read-only, or lies in a folder that does not exist,
// nothing is changed there: the rest is still registered, and the error
// matches ErrDefaults, unless the program is the default already.
//
// The ID must be usable as a file name, schemes must follow RFC 3986 and
// MIME types be type/subtype: anything else is refused before a file is
// written.
//
// ctx bounds the cache refresh, which runs update-desktop-database and
// update-mime-database (each also capped at 20 seconds). If ctx ends, the
// tools are stopped and the error wraps ctx.Err(); the files written
// before that stay in place, and desktops pick them up on their own.
func RegisterContext(ctx context.Context, app App, t Types) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("assoc: %w", err)
	}
	if err := checkID(app.ID); err != nil {
		return err
	}
	d := env()
	var mimes []string
	for _, s := range t.Schemes {
		if err := checkScheme(s); err != nil {
			return err
		}
		mimes = append(mimes, "x-scheme-handler/"+strings.ToLower(s))
	}
	var defined []FileType
	for _, f := range t.Files {
		if f.MIME == "" {
			return errors.New("assoc: FileType without MIME")
		}
		if err := checkMIME(f.MIME); err != nil {
			return err
		}
		mimes = append(mimes, f.MIME)
		if len(f.Patterns) > 0 {
			defined = append(defined, f)
		}
	}
	if err := writeDesktop(d, app, mimes); err != nil {
		return err
	}
	if len(defined) > 0 {
		if err := writeMIME(d, app.ID, defined); err != nil {
			return err
		}
	}
	listErr := setDefaults(d, app.ID+".desktop", mimes, true)
	if listErr != nil {
		// A read-only list may name the program already.
		if ok, err := IsDefault(app, t); ok && err == nil {
			listErr = nil
		}
	}
	return errors.Join(listErr, refresh(ctx, d))
}

// UnregisterContext removes what RegisterContext wrote: the defaults
// pointing at the program, its MIME package, and the desktop file if
// RegisterContext created it. The other entries of mimeapps.list stay as
// they are, byte for byte; an entry that named the program before it
// registered is removed too. A symbolic link there is never removed or
// replaced. If mimeapps.list names the program but cannot be written, the
// rest is still removed and the error matches ErrDefaults. ctx bounds the
// cache refresh, as for RegisterContext.
func UnregisterContext(ctx context.Context, app App) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("assoc: %w", err)
	}
	if err := checkID(app.ID); err != nil {
		return err
	}
	d := env()
	desktop := app.ID + ".desktop"
	// A mimeapps.list that cannot be written (a link into a read-only
	// store) must not keep the program's own files from being removed.
	listErr := setDefaults(d, desktop, nil, false)
	os.Remove(filepath.Join(d.DataHome(), "mime", "packages", app.ID+".xml"))
	path := filepath.Join(d.DataHome(), "applications", desktop)
	if b, err := os.ReadFile(path); err == nil {
		if f, err := desktopentry.ParseBytes(b); err == nil {
			if g := f.Group("Desktop Entry"); g != nil && g.Bool("X-Radlib-Assoc") {
				os.Remove(path)
			}
		}
	}
	return errors.Join(listErr, refresh(ctx, d))
}

// installed reports whether the desktop file ID names a program that can
// be a default: the first file with that ID in the applications folders
// (a "vendor-app.desktop" may be vendor/app.desktop), unless it is Hidden
// or its TryExec program is missing, as GIO and xdg-mime decide.
func installed(d *dirs.Dirs, id string) bool {
	if id == "" || strings.ContainsAny(id, "/\\") {
		return false
	}
	for _, dir := range append([]string{d.DataHome()}, d.DataDirs()...) {
		if dir == "" {
			continue
		}
		path := desktopPath(filepath.Join(dir, "applications"), id, maxDesktopDepth)
		if path == "" {
			continue
		}
		b, err := readLimited(path, maxDesktopSize)
		if err != nil {
			return false
		}
		f, err := desktopentry.ParseBytes(b)
		if err != nil {
			return false
		}
		g := f.Group("Desktop Entry")
		if g == nil {
			return true
		}
		if g.Bool("Hidden") {
			return false
		}
		if te, _ := g.Get("TryExec"); te != "" {
			if _, err := exec.LookPath(te); err != nil {
				return false
			}
		}
		return true
	}
	return false
}

// desktopPath returns the file of a desktop file ID under root, or "".
func desktopPath(root, id string, depth int) string {
	p := filepath.Join(root, id)
	if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
		return p
	}
	for i := 1; depth > 0 && i < len(id)-1; i++ {
		if id[i] != '-' || id[:i] == ".." || id[:i] == "." {
			continue
		}
		sub := filepath.Join(root, id[:i])
		if fi, err := os.Stat(sub); err == nil && fi.IsDir() {
			if p := desktopPath(sub, id[i+1:], depth-1); p != "" {
				return p
			}
		}
	}
	return ""
}

// findDesktop finds an installed desktop file by name.
func findDesktop(d *dirs.Dirs, name string) string {
	if name == "" { // an empty item of a list
		return ""
	}
	for _, dir := range append([]string{d.DataHome()}, d.DataDirs()...) {
		p := filepath.Join(dir, "applications", name)
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

func writeDesktop(d *dirs.Dirs, app App, mimes []string) error {
	name := app.ID + ".desktop"
	user := filepath.Join(d.DataHome(), "applications", name)
	if b, err := os.ReadFile(user); err == nil {
		// Update the user's (or our earlier) desktop file in place.
		f, err := desktopentry.ParseBytes(b)
		if err != nil {
			return err
		}
		g := f.AddGroup("Desktop Entry")
		have := g.Strings("MimeType")
		for _, m := range mimes {
			if !slices.Contains(have, m) {
				have = append(have, m)
			}
		}
		g.SetStrings("MimeType", have)
		return writeFile(user, f.Bytes())
	}
	if sys := findDesktop(d, name); sys != "" {
		// An installed desktop file (a package or Flatpak) exists. If it
		// already lists the types, defaults are all we need; otherwise
		// shadow it with a user copy that adds them.
		b, err := os.ReadFile(sys)
		if err != nil {
			return err
		}
		f, err := desktopentry.ParseBytes(b)
		if err != nil {
			return err
		}
		g := f.AddGroup("Desktop Entry")
		have := g.Strings("MimeType")
		missing := false
		for _, m := range mimes {
			if !slices.Contains(have, m) {
				have = append(have, m)
				missing = true
			}
		}
		if !missing {
			return nil
		}
		g.SetStrings("MimeType", have)
		return writeFile(user, f.Bytes())
	}
	exec, err := app.exec()
	if err != nil {
		return err
	}
	e := desktopentry.Entry{
		Name: app.Name, Icon: app.Icon, MimeType: mimes,
		Exec:  desktopentry.QuoteArgs(exec) + " %U",
		Extra: map[string]string{"X-Radlib-Assoc": "true"},
	}
	if e.Name == "" {
		e.Name = app.ID
	}
	return writeFile(user, e.File().Bytes())
}

// writeFile writes atomically, creating the directory. The temporary
// file has a random name and is made new (O_EXCL), so a link or file
// already there is never written through. A link at path itself is
// replaced, not followed (setDefaults follows it first). A file replaced
// keeps its permissions; if they cannot be set, the write fails only
// when the new file would be more open than the old one. It keeps its
// owner and group too where the system allows it; root, which could lock
// the owner out of a private file, fails if it cannot.
func writeFile(path string, b []byte) error {
	dir, base := filepath.Split(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	var rnd [8]byte
	rand.Read(rnd[:]) // never fails on Go 1.24 and later
	tmp := filepath.Join(dir, "."+base+".tmp-"+hex.EncodeToString(rnd[:]))
	// Made with the old file's permissions (less the umask), so that a
	// private file is at no time readable by others.
	mode, keep := fs.FileMode(0o644), false
	var owner *syscall.Stat_t
	if fi, serr := os.Lstat(path); serr == nil && fi.Mode().IsRegular() {
		mode, keep = fi.Mode().Perm(), true
		owner, _ = fi.Sys().(*syscall.Stat_t)
	}
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil && owner != nil {
		err = keepOwner(f, owner)
	}
	if err == nil && keep {
		if cerr := chmod(f, mode); cerr != nil {
			if fi, serr := f.Stat(); serr != nil || fi.Mode().Perm()&^mode != 0 {
				err = cerr
			}
		}
	}
	if err == nil {
		// On disk before it takes the name: after a power cut some file
		// systems would otherwise leave an empty mimeapps.list.
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

// keepOwner gives f the owner and group of old. Only root fails when it
// cannot: another user has made f their own file, which they can use.
func keepOwner(f *os.File, old *syscall.Stat_t) error {
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && st.Uid == old.Uid && st.Gid == old.Gid {
		return nil
	}
	if err := chown(f, int(old.Uid), int(old.Gid)); err != nil && os.Geteuid() == 0 {
		return err
	}
	return nil
}

// chmod and chown are replaced by tests: some file systems refuse them.
var (
	chmod = (*os.File).Chmod
	chown = (*os.File).Chown
)

// followLink returns the file that path leads to through symbolic links,
// and whether there was a link. The file need not exist.
func followLink(path string) (target string, link bool, err error) {
	target = path
	for range 40 {
		fi, err := os.Lstat(target)
		if errors.Is(err, fs.ErrNotExist) || err == nil && fi.Mode()&fs.ModeSymlink == 0 {
			return target, link, nil
		} else if err != nil {
			return "", false, err
		}
		to, err := os.Readlink(target)
		if err != nil {
			return "", false, err
		}
		link = true
		if !filepath.IsAbs(to) {
			// ".." in to starts from the real folder of the link, so
			// the two are not joined with filepath.Join.
			dir, _ := filepath.Split(target)
			if dir, err = filepath.EvalSymlinks(dir); err != nil {
				return "", false, err
			}
			to = dir + string(filepath.Separator) + to
		}
		dir, base := filepath.Split(to)
		if real, err := filepath.EvalSymlinks(dir); err == nil {
			to = filepath.Join(real, base)
		}
		target = to
	}
	return "", false, &fs.PathError{Op: "open", Path: path, Err: syscall.ELOOP}
}

func writeMIME(d *dirs.Dirs, id string, types []FileType) error {
	return writeFile(filepath.Join(d.DataHome(), "mime", "packages", id+".xml"), MIMEPackage(types))
}

// setDefaults adds (or, with add false, removes) desktop as the default
// for mimes in the user's mimeapps.list. With add false and mimes nil,
// every default naming desktop is removed. Only desktop's own entries
// change; a file with nothing to change is not written. A link (dotfiles
// kept elsewhere) is followed: its target is edited and the link stays.
// Every error matches ErrDefaults.
func setDefaults(d *dirs.Dirs, desktop string, mimes []string, add bool) error {
	path := filepath.Join(d.ConfigHome(), "mimeapps.list")
	if err := editDefaults(path, desktop, mimes, add); err != nil {
		return fmt.Errorf("%w: %s: %w", ErrDefaults, path, err)
	}
	return nil
}

func editDefaults(path, desktop string, mimes []string, add bool) error {
	target, link, err := followLink(path)
	if err != nil {
		return err
	}
	readOnly := false
	// Writing renames over the target, so it must be a plain file.
	if fi, err := os.Stat(target); err == nil && link {
		if !fi.Mode().IsRegular() {
			if !add && !fi.IsDir() {
				return nil // nothing of ours is in a device
			}
			return fmt.Errorf("links to %s, which is not a file", target)
		}
		// The rename needs no permission for the file itself, and the
		// folder may give its own: a user's own /nix/store does.
		readOnly = fi.Mode().Perm()&0o222 == 0
	}
	old, err := os.ReadFile(target)
	if err == nil {
		if _, err := desktopentry.ParseBytes(old); err != nil {
			return err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	} else if !add {
		return nil
	} else if link {
		// Folders missing behind a link are not ours to make: a disk may
		// not be mounted.
		if _, err := os.Stat(filepath.Dir(target)); err != nil {
			return err
		}
	}
	f := splitText(string(old))
	f.isNew, f.link = err != nil, link
	if add {
		for _, m := range mimes {
			// Default reads every name of the type in file order, so an
			// earlier choice under an alias would win.
			f.promote("Default Applications", desktop, func(key string) bool { return sameType(key, m) })
			f.prepend("Default Applications", m, desktop)
			f.prepend("Added Associations", m, desktop)
		}
		// A user's earlier "remove this association" would win; undo it.
		if len(mimes) > 0 {
			f.drop("Removed Associations", desktop, mimes)
		}
	} else {
		f.drop("Default Applications", desktop, mimes)
		f.drop("Added Associations", desktop, mimes)
		if f.prune() && !readOnly {
			if err := os.Remove(target); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			return nil
		}
	}
	if s := f.String(); s != string(old) {
		if readOnly {
			return &fs.PathError{Op: "write", Path: target, Err: fs.ErrPermission}
		}
		return writeFile(target, []byte(s))
	}
	return nil
}

// refresh updates the desktop database and MIME caches, when the tools
// are installed. Desktops also watch these directories themselves, so a
// tool's own failure is not an error; only ctx ending is.
func refresh(ctx context.Context, d *dirs.Dirs) error {
	run := func(name string, args ...string) {
		if ctx.Err() != nil {
			return
		}
		if p, err := exec.LookPath(name); err == nil {
			ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
			defer cancel()
			exec.CommandContext(ctx, p, args...).Run()
		}
	}
	apps := filepath.Join(d.DataHome(), "applications")
	if _, err := os.Stat(apps); err == nil {
		run("update-desktop-database", apps)
	}
	mime := filepath.Join(d.DataHome(), "mime")
	if _, err := os.Stat(filepath.Join(mime, "packages")); err == nil {
		run("update-mime-database", mime)
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("assoc: refreshing desktop caches: %w", err)
	}
	return nil
}

// mimeappsFiles lists the mimeapps.list files in lookup order.
func mimeappsFiles(d *dirs.Dirs) []string {
	var desktops []string
	for _, s := range strings.Split(os.Getenv("XDG_CURRENT_DESKTOP"), ":") {
		if s != "" {
			desktops = append(desktops, strings.ToLower(s))
		}
	}
	var out []string
	add := func(dir string) {
		for _, de := range desktops {
			out = append(out, filepath.Join(dir, de+"-mimeapps.list"))
		}
		out = append(out, filepath.Join(dir, "mimeapps.list"))
	}
	add(d.ConfigHome())
	for _, c := range d.ConfigDirs() {
		add(c)
	}
	add(filepath.Join(d.DataHome(), "applications"))
	for _, dd := range d.DataDirs() {
		add(filepath.Join(dd, "applications"))
	}
	return out
}

// Default returns the desktop file name (or bundle identifier on macOS)
// of the default handler for a MIME type or "x-scheme-handler/<scheme>",
// or "" if there is none. On Linux it follows the mimeapps.list lookup
// order, counting an alias of the type as the type, and skips handlers
// that aren't installed, are Hidden or whose TryExec program is missing.
// It answers from the [Default Applications] groups only: where those
// have nothing, GIO and xdg-mime go on to the first program that lists
// the type, which Handlers returns first.
func Default(mime string) (string, error) {
	d := env()
	for _, path := range mimeappsFiles(d) {
		b, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		f, err := desktopentry.ParseBytes(b)
		if err != nil {
			continue
		}
		g := f.Group("Default Applications")
		if g == nil {
			continue
		}
		for _, name := range lookupMIME(g, mime) {
			if installed(d, name) {
				return name, nil
			}
		}
	}
	return "", nil
}

// IsDefault reports whether app is the default handler of every type.
func IsDefault(app App, t Types) (bool, error) {
	var mimes []string
	for _, s := range t.Schemes {
		mimes = append(mimes, "x-scheme-handler/"+strings.ToLower(s))
	}
	for _, f := range t.Files {
		mimes = append(mimes, f.MIME)
	}
	for _, m := range mimes {
		got, err := Default(m)
		if err != nil || got != app.ID+".desktop" {
			return false, err
		}
	}
	return true, nil
}

// Open opens a URL or file with its default handler: through the XDG
// desktop portal when it runs, else xdg-open.
//
// Open does not judge the target: any URL scheme reaches its handler, and
// a handler may run a program. Check a target that comes from a document,
// a message or another program first, and open only the schemes you expect
// (http, https and mailto for a link).
func Open(ctx context.Context, target string) error {
	if p, err := exec.LookPath("xdg-open"); err == nil {
		var stderr bytes.Buffer
		cmd := exec.CommandContext(ctx, p, optionSafe(target))
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("assoc: xdg-open: %v: %s", err, strings.TrimSpace(stderr.String()))
		}
		return nil
	}
	return openPortal(ctx, target)
}
