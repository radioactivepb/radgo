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
	"time"

	"git.radon.win/radon/radgo/radlib/encoding/desktopentry"
	"git.radon.win/radon/radgo/radlib/sys/dirs"
)

// env is where Register writes, so tests can redirect it.
var env = dirs.Default

// RegisterContext makes the program the default handler of the types.
// On Linux it writes (or updates) the program's desktop file under
// ~/.local/share/applications, a shared-mime-info package for file types
// with Patterns, and the defaults in ~/.config/mimeapps.list, then
// refreshes the desktop's caches when the tools are installed. In
// mimeapps.list the program goes first in each type's list, ahead of the
// earlier choice, and nothing else changes; a group added for it carries
// a comment, so that UnregisterContext can take it away again.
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
	if err := setDefaults(d, app.ID+".desktop", mimes, true); err != nil {
		return err
	}
	return refresh(ctx, d)
}

// UnregisterContext removes what RegisterContext wrote: the defaults
// pointing at the program, its MIME package, and the desktop file if
// RegisterContext created it. The rest of mimeapps.list stays as it is,
// byte for byte. ctx bounds the cache refresh, as for
// RegisterContext.
func UnregisterContext(ctx context.Context, app App) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("assoc: %w", err)
	}
	if err := checkID(app.ID); err != nil {
		return err
	}
	d := env()
	desktop := app.ID + ".desktop"
	if err := setDefaults(d, desktop, nil, false); err != nil {
		return err
	}
	os.Remove(filepath.Join(d.DataHome(), "mime", "packages", app.ID+".xml"))
	path := filepath.Join(d.DataHome(), "applications", desktop)
	if b, err := os.ReadFile(path); err == nil {
		if f, err := desktopentry.ParseBytes(b); err == nil {
			if g := f.Group("Desktop Entry"); g != nil && g.Bool("X-Radlib-Assoc") {
				os.Remove(path)
			}
		}
	}
	return refresh(ctx, d)
}

// findDesktop finds an installed desktop file by name.
func findDesktop(d *dirs.Dirs, name string) string {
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
// replaced, not followed. A file replaced keeps its permissions.
func writeFile(path string, b []byte) error {
	dir, base := filepath.Split(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	var rnd [8]byte
	rand.Read(rnd[:]) // never fails on Go 1.24 and later
	tmp := filepath.Join(dir, "."+base+".tmp-"+hex.EncodeToString(rnd[:]))
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if fi, serr := os.Lstat(path); err == nil && serr == nil && fi.Mode().IsRegular() {
		err = f.Chmod(fi.Mode().Perm())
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

func writeMIME(d *dirs.Dirs, id string, types []FileType) error {
	return writeFile(filepath.Join(d.DataHome(), "mime", "packages", id+".xml"), MIMEPackage(types))
}

// setDefaults adds (or, with add false, removes) desktop as the default
// for mimes in the user's mimeapps.list. With add false and mimes nil,
// every default naming desktop is removed. Only desktop's own entries
// change; a file with nothing to change is not written.
func setDefaults(d *dirs.Dirs, desktop string, mimes []string, add bool) error {
	path := filepath.Join(d.ConfigHome(), "mimeapps.list")
	old, err := os.ReadFile(path)
	if err == nil {
		if _, err := desktopentry.ParseBytes(old); err != nil {
			return fmt.Errorf("assoc: %s: %v", path, err)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	} else if !add {
		return nil
	}
	f := splitText(string(old))
	f.isNew = err != nil
	if add {
		for _, m := range mimes {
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
		if f.prune() {
			if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			return nil
		}
	}
	if s := f.String(); s != string(old) {
		return writeFile(path, []byte(s))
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
// order and skips handlers that aren't installed.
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
		for _, name := range g.Strings(mime) {
			if findDesktop(d, name) != "" {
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
