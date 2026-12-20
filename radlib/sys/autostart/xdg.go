//go:build unix && !darwin

package autostart

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"git.radon.win/radon/radgo/radlib/encoding/desktopentry"
	"git.radon.win/radon/radgo/radlib/sys/dirs"
	"git.radon.win/radon/radgo/radlib/sys/portal"
)

func sandboxed() bool {
	if _, err := os.Stat("/.flatpak-info"); err == nil {
		return true
	}
	return os.Getenv("SNAP") != ""
}

func userPath(id string) string {
	return filepath.Join(dirs.Default().ConfigHome(), "autostart", id+".desktop")
}

// Enable starts the program at login from now on.
func Enable(ctx context.Context, a App) error {
	if err := checkID(a.ID); err != nil {
		return err
	}
	if sandboxed() {
		return viaPortal(ctx, a, true)
	}
	cmd, err := a.command()
	if err != nil {
		return err
	}
	name := a.Name
	if name == "" {
		name = a.ID
	}
	e := desktopentry.Entry{
		Name: name, Icon: a.Icon, Exec: desktopentry.QuoteArgs(cmd),
		Extra: map[string]string{"X-GNOME-Autostart-enabled": "true"},
	}
	path := userPath(a.ID)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, e.File().Bytes(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func viaPortal(ctx context.Context, a App, on bool) error {
	p, err := portal.Open()
	if err != nil {
		return err
	}
	defer p.Close()
	o := portal.BackgroundOptions{Reason: a.Reason, Autostart: on}
	if len(a.Exec) > 0 || len(a.Args) > 0 {
		cmd := a.Exec
		if len(cmd) == 0 {
			cmd = []string{filepath.Base(os.Args[0])}
		}
		o.CommandLine = append(append([]string{}, cmd...), a.Args...)
	}
	_, granted, err := p.RequestBackground(ctx, o)
	if err != nil {
		return err
	}
	if on && !granted {
		return errors.New("autostart: the user or desktop declined")
	}
	return nil
}

// systemEntry finds an autostart entry installed for all users.
func systemEntry(id string) string {
	for _, dir := range dirs.Default().ConfigDirs() {
		p := filepath.Join(dir, "autostart", id+".desktop")
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

// Disable stops starting the program at login. An entry installed for
// all users (in /etc/xdg/autostart) is hidden for this user.
func Disable(ctx context.Context, id string) error {
	if err := checkID(id); err != nil {
		return err
	}
	if sandboxed() {
		return viaPortal(ctx, App{ID: id}, false)
	}
	path := userPath(id)
	if systemEntry(id) != "" {
		e := desktopentry.Entry{Name: id, Hidden: true}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		return os.WriteFile(path, e.File().Bytes(), 0o644)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Enabled reports whether the program starts at login.
func Enabled(id string) (bool, error) {
	if err := checkID(id); err != nil {
		return false, err
	}
	check := func(path string) (exists, on bool) {
		b, err := os.ReadFile(path)
		if err != nil {
			return false, false
		}
		f, err := desktopentry.ParseBytes(b)
		if err != nil {
			return true, false
		}
		g := f.Group("Desktop Entry")
		if g == nil || g.Bool("Hidden") {
			return true, false
		}
		if v, ok := g.Get("X-GNOME-Autostart-enabled"); ok && v == "false" {
			return true, false
		}
		return true, true
	}
	if exists, on := check(userPath(id)); exists {
		return on, nil
	}
	if p := systemEntry(id); p != "" {
		_, on := check(p)
		return on, nil
	}
	return false, nil
}
