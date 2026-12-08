//go:build unix && !darwin

package assoc

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"git.radon.win/radon/radlib-go/encoding/desktopentry"
	"git.radon.win/radon/radlib-go/sys/dirs"
)

// env is where Register writes, so tests can redirect it.
var env = dirs.Default

// Register makes the program the default handler of the types. On Linux
// it writes (or updates) the program's desktop file under
// ~/.local/share/applications, a shared-mime-info package for file types
// with Patterns, and the defaults in ~/.config/mimeapps.list, then
// refreshes the desktop's caches when the tools are installed.
func Register(app App, t Types) error {
	if app.ID == "" {
		return errors.New("assoc: App.ID is empty")
	}
	d := env()
	var mimes []string
	for _, s := range t.Schemes {
		mimes = append(mimes, "x-scheme-handler/"+strings.ToLower(s))
	}
	var defined []FileType
	for _, f := range t.Files {
		if f.MIME == "" {
			return errors.New("assoc: FileType without MIME")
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
	refresh(d)
	return nil
}

// Unregister removes what Register wrote: the defaults pointing at the
// program, its MIME package, and the desktop file if Register created it.
func Unregister(app App) error {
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
	refresh(d)
	return nil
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
	e := desktopentry.Entry{
		Name: app.Name, Icon: app.Icon, MimeType: mimes,
		Exec:  desktopentry.QuoteExec(append(slices.Clone(app.exec()), "%U")),
		Extra: map[string]string{"X-Radlib-Assoc": "true"},
	}
	if e.Name == "" {
		e.Name = app.ID
	}
	return writeFile(user, e.File().Bytes())
}

// writeFile writes atomically, creating the directory.
func writeFile(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

type mimeInfo struct {
	XMLName xml.Name   `xml:"mime-info"`
	NS      string     `xml:"xmlns,attr"`
	Types   []mimeType `xml:"mime-type"`
}

type mimeType struct {
	Type    string     `xml:"type,attr"`
	Comment string     `xml:"comment,omitempty"`
	Icon    *mimeIcon  `xml:"icon,omitempty"`
	Globs   []mimeGlob `xml:"glob"`
}

type mimeIcon struct {
	Name string `xml:"name,attr"`
}

type mimeGlob struct {
	Pattern string `xml:"pattern,attr"`
}

// MIMEPackage returns a shared-mime-info package defining the file
// types, as Register installs it; packagers can ship it in
// /usr/share/mime/packages instead.
func MIMEPackage(types []FileType) []byte {
	info := mimeInfo{NS: "http://www.freedesktop.org/standards/shared-mime-info"}
	for _, f := range types {
		mt := mimeType{Type: f.MIME, Comment: f.Description}
		if f.Icon != "" {
			mt.Icon = &mimeIcon{Name: f.Icon}
		}
		for _, p := range f.Patterns {
			mt.Globs = append(mt.Globs, mimeGlob{Pattern: p})
		}
		info.Types = append(info.Types, mt)
	}
	b, _ := xml.MarshalIndent(info, "", "  ")
	return append([]byte(xml.Header), append(b, '\n')...)
}

func writeMIME(d *dirs.Dirs, id string, types []FileType) error {
	return writeFile(filepath.Join(d.DataHome(), "mime", "packages", id+".xml"), MIMEPackage(types))
}

// setDefaults adds (or, with add false, removes) desktop as the default
// for mimes in the user's mimeapps.list. With add false and mimes nil,
// every default naming desktop is removed.
func setDefaults(d *dirs.Dirs, desktop string, mimes []string, add bool) error {
	path := filepath.Join(d.ConfigHome(), "mimeapps.list")
	f := &desktopentry.File{}
	if b, err := os.ReadFile(path); err == nil {
		if f, err = desktopentry.ParseBytes(b); err != nil {
			return fmt.Errorf("assoc: %s: %v", path, err)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	} else if !add {
		return nil
	}
	def := f.AddGroup("Default Applications")
	added := f.AddGroup("Added Associations")
	if add {
		for _, m := range mimes {
			def.Set(m, desktop+";")
			list := added.Strings(m)
			list = slices.DeleteFunc(list, func(s string) bool { return s == desktop })
			added.SetStrings(m, append([]string{desktop}, list...))
		}
		// A user's earlier "remove this association" would win; undo it.
		if rm := f.Group("Removed Associations"); rm != nil {
			for _, m := range mimes {
				list := slices.DeleteFunc(rm.Strings(m), func(s string) bool { return s == desktop })
				rm.SetStrings(m, list)
			}
		}
	} else {
		for _, g := range []*desktopentry.Group{def, added} {
			for _, k := range g.Keys() {
				if mimes != nil && !slices.Contains(mimes, k) {
					continue
				}
				list := slices.DeleteFunc(g.Strings(k), func(s string) bool { return s == desktop })
				g.SetStrings(k, list)
			}
		}
	}
	return writeFile(path, f.Bytes())
}

// refresh updates the desktop database and MIME caches, when the tools
// are installed. Desktops also watch these directories themselves.
func refresh(d *dirs.Dirs) {
	run := func(name string, args ...string) {
		if p, err := exec.LookPath(name); err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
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
		cmd := exec.CommandContext(ctx, p, target)
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("assoc: xdg-open: %v: %s", err, strings.TrimSpace(stderr.String()))
		}
		return nil
	}
	return openPortal(ctx, target)
}
