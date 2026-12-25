//go:build unix && !darwin

package assoc

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"git.radon.win/radon/radgo/radlib/encoding/desktopentry"
	"git.radon.win/radon/radgo/radlib/sys/dbus"
	"git.radon.win/radon/radgo/radlib/sys/dirs"
	"git.radon.win/radon/radgo/radlib/sys/mimeinfo"
	"git.radon.win/radon/radgo/radlib/sys/portal"
)

// The MIME database lookups, so tests can use a database of their own.
var (
	mimeIsA        = mimeinfo.IsA
	mimeTypeOfFile = mimeinfo.TypeOfFile
)

// Limits on the desktop files read: they come from packages and from
// anything that wrote to the user's folders.
const (
	maxDesktopFiles = 8192    // per applications folder
	maxDesktopSize  = 1 << 20 // bytes per desktop file
	maxDesktopDepth = 4       // subfolders below applications/
)

// Handlers returns the programs that can open the MIME type ("image/png")
// or URL scheme ("x-scheme-handler/https"), best first, for an "Open
// with" menu: the default handler, then the user's added associations,
// then the programs whose desktop files list the type (the user's before
// the system's, then by name), then those added or listed for a type it is a kind of (a text editor for "text/plain"
// also opens "text/x-go"; "application/octet-stream" counts only when
// asked for). A program the user removed from the type's list in
// mimeapps.list is left out; as in GIO, a file's Removed Associations
// apply to files of lower precedence and to desktop files, not to the
// same file's Added Associations. Aliases of the type count as the type.
// A desktop's own mimeapps.list file (gnome-mimeapps.list) only chooses
// defaults. On Linux it reads the desktop files and mimeapps.list files
// as GIO does, skipping hidden entries and those whose TryExec program
// is missing. The list is empty when nothing handles the type.
//
// Inside a Flatpak or Snap sandbox only the programs visible in the
// sandbox are listed; Open with the portal (which lets the user choose)
// is the way to reach the host's programs there.
func Handlers(mime string) ([]Handler, error) {
	if err := checkMIME(mime); err != nil {
		return nil, err
	}
	d := env()
	apps := scanApps(d)
	byID := make(map[string]*appInfo, len(apps))
	for i := range apps {
		byID[apps[i].id] = &apps[i]
	}

	var out []Handler
	seen := map[string]bool{}
	add := func(a *appInfo, def bool) {
		if a == nil || seen[a.id] || len(out) >= maxHandlers {
			return
		}
		seen[a.id] = true
		out = append(out, a.handler(def))
	}

	def, _ := Default(mime)
	add(byID[def], true)

	// Each mimeapps.list's Removed Associations hide the programs that
	// files of lower precedence and the desktop files associate, not its
	// own Added Associations: GIO reads them in that order too.
	var lists []*desktopentry.File
	for _, path := range mimeappsFiles(d) {
		// Only mimeapps.list itself adds and removes associations; a
		// desktop's own file (gnome-mimeapps.list) only sets defaults.
		if filepath.Base(path) != "mimeapps.list" {
			continue
		}
		if g := readMimeapps(path); g != nil {
			lists = append(lists, g)
		}
	}
	octet := strings.EqualFold(mime, "application/octet-stream")
	// isParent reports a type the asked one is a kind of.
	isParent := func(t string) bool {
		return !sameType(t, mime) && (octet || !strings.EqualFold(t, "application/octet-stream")) && mimeIsA(mime, t)
	}
	removed := map[string]bool{}
	for _, g := range lists {
		if added := g.Group("Added Associations"); added != nil {
			for _, id := range lookupMIME(added, mime) {
				if !removed[id] {
					add(byID[id], false)
				}
			}
		}
		if rm := g.Group("Removed Associations"); rm != nil {
			for _, id := range lookupMIME(rm, mime) {
				removed[id] = true
			}
		}
	}
	// The user's added associations for the types it is a kind of come
	// after the programs that list the type itself, as in GIO.
	var addedParent []*appInfo
	removedParent := map[string]bool{}
	for _, g := range lists {
		if added := g.Group("Added Associations"); added != nil {
			for _, k := range added.Keys() {
				if !isParent(k) {
					continue
				}
				for _, id := range added.Strings(k) {
					if a := byID[id]; a != nil && !removed[id] && !removedParent[id] {
						addedParent = append(addedParent, a)
					}
				}
			}
		}
		if rm := g.Group("Removed Associations"); rm != nil {
			for _, k := range rm.Keys() {
				if isParent(k) {
					for _, id := range rm.Strings(k) {
						removedParent[id] = true
					}
				}
			}
		}
	}

	var exact, parent []*appInfo
	for i := range apps {
		a := &apps[i]
		if seen[a.id] || removed[a.id] {
			continue
		}
		match := 0
		for _, t := range a.mimes {
			if sameType(t, mime) {
				match = 2
				break
			}
			if match == 0 && (octet || !strings.EqualFold(t, "application/octet-stream")) && mimeIsA(mime, t) {
				match = 1
			}
		}
		switch match {
		case 2:
			exact = append(exact, a)
		case 1:
			parent = append(parent, a)
		}
	}
	// The user's programs come before the system's, as the folders are
	// searched; then by name.
	byName := func(a, b *appInfo) int {
		return cmp.Or(cmp.Compare(a.dir, b.dir), cmp.Compare(strings.ToLower(a.name), strings.ToLower(b.name)), cmp.Compare(a.id, b.id))
	}
	slices.SortFunc(exact, byName)
	slices.SortFunc(parent, byName)
	for _, a := range slices.Concat(exact, addedParent, parent) {
		add(a, false)
	}
	return out, nil
}

// HandlersForFile returns Handlers for the type of the file at path, as
// sys/mimeinfo's TypeOfFile tells it (from its name and first bytes;
// "inode/directory" for a folder). A symbolic link that leads to no file
// is an error.
func HandlersForFile(path string) ([]Handler, error) {
	t, err := mimeTypeOfFile(path)
	if err == nil && t == "inode/symlink" {
		// What TypeOfFile calls a link it cannot follow.
		_, err = os.Stat(path)
	}
	if err != nil {
		return nil, fmt.Errorf("assoc: %w", err)
	}
	return Handlers(t)
}

// lookupMIME returns what a mimeapps.list group lists for the type, under
// whatever name of it: every key that is the type, an alias of it or a
// differently cased spelling, in file order, as GIO reads them.
func lookupMIME(g *desktopentry.Group, mime string) []string {
	var out []string
	for _, k := range g.Keys() {
		if sameType(k, mime) {
			out = append(out, g.Strings(k)...)
		}
	}
	return out
}

// sameType reports whether two names are one type: equal but for case, or
// aliases.
func sameType(a, b string) bool {
	return strings.EqualFold(a, b) || mimeIsA(a, b) && mimeIsA(b, a)
}

func readMimeapps(path string) *desktopentry.File {
	b, err := readLimited(path, maxDesktopSize)
	if err != nil {
		return nil
	}
	f, err := desktopentry.ParseBytes(b)
	if err != nil {
		return nil
	}
	return f
}

func readLimited(path string, max int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, fmt.Errorf("assoc: %s is larger than %d bytes", path, max)
	}
	return b, nil
}

// appInfo is an installed desktop entry that can be started.
type appInfo struct {
	id, path   string
	name, icon string
	mimes      []string
	dir        int // which applications folder, the user's being 0
}

func (a *appInfo) handler(def bool) Handler {
	return Handler{ID: a.id, Name: a.name, Icon: a.icon, Default: def}
}

// scanApps reads the desktop files in the applications folders, the
// user's first: the first file with an ID wins, as the specification
// says, even when it is hidden (which hides the ID altogether).
func scanApps(d *dirs.Dirs) []appInfo {
	lang := messagesLocale()
	var out []appInfo
	taken := map[string]bool{}
	for rank, dir := range append([]string{d.DataHome()}, d.DataDirs()...) {
		if dir == "" {
			continue
		}
		root := filepath.Join(dir, "applications")
		n := 0
		filepath.WalkDir(root, func(path string, e fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			rel, _ := filepath.Rel(root, path)
			if e.IsDir() {
				if rel != "." && strings.Count(rel, string(filepath.Separator)) >= maxDesktopDepth {
					return fs.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".desktop") {
				return nil
			}
			if n++; n > maxDesktopFiles {
				return fs.SkipAll
			}
			id := strings.ReplaceAll(filepath.ToSlash(rel), "/", "-")
			if taken[id] {
				return nil
			}
			taken[id] = true
			if a, ok := loadApp(path, id, lang); ok {
				a.dir = rank
				out = append(out, a)
			}
			return nil
		})
	}
	return out
}

// loadApp reads a desktop file. It reports false for an entry that is
// not a startable application: hidden, not Type=Application, without
// Exec, or whose TryExec program is missing.
func loadApp(path, id, lang string) (appInfo, bool) {
	b, err := readLimited(path, maxDesktopSize)
	if err != nil {
		return appInfo{}, false
	}
	f, err := desktopentry.ParseBytes(b)
	if err != nil {
		return appInfo{}, false
	}
	g := f.Group("Desktop Entry")
	if g == nil || g.Bool("Hidden") {
		return appInfo{}, false
	}
	if t, _ := g.Get("Type"); t != "Application" {
		return appInfo{}, false
	}
	if x, _ := g.Get("Exec"); x == "" {
		return appInfo{}, false
	}
	if te, _ := g.Get("TryExec"); te != "" {
		if _, err := exec.LookPath(te); err != nil {
			return appInfo{}, false
		}
	}
	a := appInfo{id: id, path: path, name: g.Localized("Name", lang), icon: g.Localized("Icon", lang), mimes: g.Strings("MimeType")}
	if a.name == "" {
		a.name = strings.TrimSuffix(id, ".desktop")
	}
	return a, true
}

// messagesLocale is the POSIX locale for messages, as setlocale reads it.
func messagesLocale() string {
	for _, v := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if s := os.Getenv(v); s != "" {
			if s == "C" || s == "POSIX" || strings.HasPrefix(s, "C.") {
				return ""
			}
			return s
		}
	}
	return ""
}

// findApp finds an installed application by desktop file ID.
func findApp(d *dirs.Dirs, id string) (appInfo, bool) {
	if !strings.HasSuffix(id, ".desktop") || strings.ContainsAny(id, "/\\") || hasControl(id) {
		return appInfo{}, false
	}
	for _, a := range scanApps(d) {
		if a.id == id {
			return a, true
		}
	}
	return appInfo{}, false
}

// OpenWith opens the files or URLs with the handler, as choosing it in
// an "Open with" menu does. Relative paths are made absolute. It returns
// once the program has started, without waiting for it; ctx is checked
// only before then and does not stop the program.
//
// On Linux h.ID names the desktop file (any installed one, not only one
// from Handlers). The program is started from its Exec line, once for
// all targets when the line takes a list (%F, %U) or none, and once per
// target when it takes one (%f, %u). An Exec line with a target field
// code inside a longer argument (sh -c "viewer %f") is refused, so a
// file name never reaches a shell as text. A program that takes paths
// (%f, %F) gets file: URLs as paths, and a URL on another host is
// refused. A Terminal=true program is refused, as there is no standard
// way to find the user's terminal; D-Bus activation is not used. The
// program does not inherit DESKTOP_STARTUP_ID or XDG_ACTIVATION_TOKEN.
// When no installed desktop file has the ID, the error wraps
// fs.ErrNotExist.
func OpenWith(ctx context.Context, h Handler, targets ...string) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("assoc: %w", err)
	}
	if len(targets) == 0 {
		return errors.New("assoc: open with: no targets")
	}
	a, ok := findApp(env(), h.ID)
	if !ok {
		return fmt.Errorf("assoc: open with %q: %w", h.ID, errNoHandler)
	}
	b, err := readLimited(a.path, maxDesktopSize)
	if err != nil {
		return fmt.Errorf("assoc: open with: %w", err)
	}
	f, err := desktopentry.ParseBytes(b)
	if err != nil {
		return fmt.Errorf("assoc: open with %s: %w", h.ID, err)
	}
	e := f.Entry()
	if e.Terminal {
		return fmt.Errorf("assoc: open with %s: the program runs in a terminal", h.ID)
	}
	runs, err := expandExec(e.Exec, targets, e.Icon, a.name, a.path)
	if err != nil {
		return fmt.Errorf("assoc: open with %s: %w", h.ID, err)
	}
	for _, args := range runs {
		if err := startDetached(args, e.Path); err != nil {
			return fmt.Errorf("assoc: open with %s: %w", h.ID, err)
		}
	}
	return nil
}

// expandExec turns an Exec line and targets into the command lines to
// run: one for a line that takes a list (%F, %U) or no target at all,
// one per target for a line that takes one (%f, %u). A target field
// code must be a whole argument; a line such as sh -c "viewer %f",
// which would hand the target to a shell as text, is refused.
func expandExec(execLine string, targets []string, icon, name, path string) ([][]string, error) {
	args, err := desktopentry.SplitExec(execLine)
	if err != nil {
		return nil, err
	}
	if len(args) == 0 {
		return nil, desktopentry.ErrExec
	}
	var list, single, files bool
	for _, a := range args {
		code := a
		a = strings.ReplaceAll(a, "%%", "")
		hasF, hasU := strings.Contains(a, "%f"), strings.Contains(a, "%u")
		hasFL, hasUL := strings.Contains(a, "%F"), strings.Contains(a, "%U")
		if (hasF || hasU || hasFL || hasUL) && code != "%f" && code != "%u" && code != "%F" && code != "%U" {
			// A target pasted into a longer argument, such as
			// sh -c "viewer %f", would reach a shell or option parser
			// as text: refuse rather than guess at its quoting.
			return nil, fmt.Errorf("%w: field code inside the argument %q", desktopentry.ErrExec, code)
		}
		list = list || hasFL || hasUL
		single = single || hasF || hasU
		files = files || hasF || hasFL
	}
	ts := make([]string, 0, len(targets))
	for _, t := range targets {
		t, err := execTarget(t, files)
		if err != nil {
			return nil, err
		}
		ts = append(ts, t)
	}
	if list || !single || len(ts) == 1 {
		a, err := desktopentry.Expand(execLine, ts, icon, name, path)
		if err != nil {
			return nil, err
		}
		return [][]string{a}, nil
	}
	var out [][]string
	for _, t := range ts {
		a, err := desktopentry.Expand(execLine, []string{t}, icon, name, path)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, nil
}

// execTarget makes a target fit for a program's command line: a path
// becomes absolute (so it cannot pass for an option), and a file: URL
// becomes a path when the program takes paths.
func execTarget(t string, files bool) (string, error) {
	if t == "" || hasControl(t) {
		return "", fmt.Errorf("invalid target %q", t)
	}
	if u, err := url.Parse(t); err == nil && len(u.Scheme) > 1 && !filepath.IsAbs(t) {
		if !files {
			return t, nil
		}
		if !strings.EqualFold(u.Scheme, "file") {
			return "", fmt.Errorf("the program opens files, not %s URLs", u.Scheme)
		}
		p, ok := fileURLPath(u, "linux")
		if !ok {
			return "", fmt.Errorf("%s is on another host", t)
		}
		return p, nil
	}
	return filepath.Abs(t)
}

// startDetached starts a program in a session of its own, so it outlives
// this one and its terminal, and reaps it when it exits.
func startDetached(args []string, dir string) error {
	p, err := exec.LookPath(args[0])
	if err != nil {
		return err
	}
	cmd := exec.Command(p, args[1:]...)
	cmd.Args[0] = args[0]
	// This program's activation token was used up when it started; a
	// stale one would make the desktop refuse the new window the focus.
	cmd.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool {
		return strings.HasPrefix(kv, "DESKTOP_STARTUP_ID=") || strings.HasPrefix(kv, "XDG_ACTIVATION_TOKEN=")
	})
	if dir != "" {
		if fi, err := os.Stat(dir); err == nil && fi.IsDir() {
			cmd.Dir = dir
		}
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}

// The file manager's D-Bus interface (freedesktop.org file manager
// interface, which Nautilus, Dolphin, Nemo, Caja, Thunar and PCManFM
// implement).
const (
	fm1Name  = "org.freedesktop.FileManager1"
	fm1Path  = "/org/freedesktop/FileManager1"
	fm1Iface = "org.freedesktop.FileManager1"
)

// Reveal shows the files or folders selected in the file manager, as a
// "Show in folder" command does. Each path must exist; relative paths
// are made absolute. ctx bounds the request (on Linux, starting the file
// manager may take a while), not the window it opens.
//
// On Linux it asks the file manager through D-Bus
// (org.freedesktop.FileManager1.ShowItems), which opens each folder
// with its items selected. Without that service (as inside a Flatpak
// sandbox with no access to it) it asks the desktop portal's
// OpenDirectory to show the first path's folder, and as a last resort
// opens the folder holding it with Open, without a selection.
func Reveal(ctx context.Context, paths ...string) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("assoc: %w", err)
	}
	abs, err := revealPaths(paths)
	if err != nil {
		return err
	}
	err = revealFM1(ctx, abs)
	if err == nil {
		return nil
	}
	if ctx.Err() != nil || !revealFallback(err) {
		return fmt.Errorf("assoc: reveal: %w", err)
	}
	if err := revealPortal(ctx, abs[0]); err == nil {
		return nil
	} else if ctx.Err() != nil {
		return fmt.Errorf("assoc: reveal: %w", err)
	}
	return Open(ctx, filepath.Dir(abs[0]))
}

// revealFallback reports an error that means "no file manager service"
// rather than a failure of the one that answered.
func revealFallback(err error) bool {
	var ce *dbus.CallError
	if !errors.As(err, &ce) {
		return true // no session bus
	}
	return dbus.NoService(err) || ce.Name == "org.freedesktop.DBus.Error.AccessDenied" ||
		ce.Name == "org.freedesktop.DBus.Error.UnknownMethod" || ce.Name == "org.freedesktop.DBus.Error.UnknownObject" ||
		ce.Name == "org.freedesktop.DBus.Error.UnknownInterface"
}

func revealFM1(ctx context.Context, paths []string) error {
	c, err := dbus.SessionClientContext(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	uris := make([]string, len(paths))
	for i, p := range paths {
		uris[i] = (&url.URL{Scheme: "file", Path: p}).String()
	}
	_, err = c.Call(ctx, fm1Name, fm1Path, fm1Iface, "ShowItems", "ass", uris, startupID())
	return err
}

// startupID passes on the activation token the program was started with,
// so the desktop lets the file manager's window take the focus.
func startupID() string {
	if s := os.Getenv("XDG_ACTIVATION_TOKEN"); s != "" {
		return s
	}
	return os.Getenv("DESKTOP_STARTUP_ID")
}

func revealPortal(ctx context.Context, path string) error {
	p, err := portal.Open(ctx)
	if err != nil {
		return err
	}
	defer p.Close()
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return p.OpenDirectory(ctx, "", f)
}
