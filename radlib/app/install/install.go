package install

import (
	"context"
	"errors"
	"fmt"
	"image"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode"

	"git.radon.win/radon/radgo/radlib/app/update"
	"git.radon.win/radon/radgo/radlib/internal/appid"
	"git.radon.win/radon/radgo/radlib/internal/appimage"
	"git.radon.win/radon/radgo/radlib/internal/errs"
	"git.radon.win/radon/radgo/radlib/internal/privilege"
	"git.radon.win/radon/radgo/radlib/sys/assoc"
	"git.radon.win/radon/radgo/radlib/sys/dirs"
)

// App describes the program.
type App struct {
	// ID is the reverse-DNS app ID ("org.example.Pad"): letters, digits,
	// ".", "_" and "-", at least two dot-separated labels, none empty or
	// starting with "." or "-", at most 128 bytes. It names the install
	// folder on Linux, the desktop file, the icons and the record.
	ID string
	// Name is shown in menus and in Windows' "Installed apps", and names
	// the Windows install folder: one path component of at most 64
	// bytes, with no separators, control characters, trailing dot or
	// space, and not a Windows device name (CON, NUL, COM1, ...).
	Name string
	// Version is shown in Windows' "Installed apps".
	Version string
	// Publisher is shown in Windows' "Installed apps".
	Publisher string
	// Summary is the desktop file's Comment (Linux).
	Summary string
	// Homepage is the Windows "Installed apps" link.
	Homepage string
	// Categories are the desktop file's Categories ("Utility",
	// "TextEditor"); see the freedesktop.org menu specification.
	Categories []string
	// Types are the URL schemes and file types to register, with the
	// installed program as their handler.
	Types assoc.Types
	// Icon draws the program's icon at a size in pixels; nil means no
	// icon files on Linux. Windows shows the program's own icon resource
	// and does not use it.
	Icon func(size int) image.Image
}

// Options configures Install.
type Options struct {
	App App
	// Dir is the install folder; empty means the platform default
	// (Linux: ~/.local/share/<ID>; Windows:
	// %LOCALAPPDATA%\Programs\<Name>). It must be absolute and must not
	// be a root, the home folder, a standard folder (Documents,
	// ~/.config, ...) or a folder that holds one. On Windows it, and the
	// default folder, must be on a local drive: where the default is on a
	// share, set Dir.
	//
	// Only the user should be able to write to it and to the folders above
	// it, as whoever else can may replace the program or put a DLL beside
	// it. Install does not check this. On Windows other users can usually
	// write to a new folder at the top of a drive (C:\App, D:\Apps\App):
	// when the user picks the folder, offer one in their profile.
	Dir string
	// Files are extra files copied into Dir beside the program (an
	// embed.FS, or os.DirFS of an unpacked tarball). Nil means none.
	Files fs.FS
	// Program is the slash path of a file in Files to install, instead of
	// the running program: a setup program installs the program it
	// carries. It is installed as <Name>.exe, last, and is not also copied
	// under its own name. Empty means the running program. It must satisfy
	// fs.ValidPath and name a regular file in Files. ErrManaged then does
	// not look at where the running program is. Windows only: elsewhere
	// Install returns an error that matches ErrUnsupported.
	//
	// Experimental: new in 0.4.
	Program string
	// Uninstaller is the slash path of a file in Files that the
	// "Installed apps" entry runs instead of the installed program, with
	// UninstallArgs; its quiet command adds "--silent". It is copied as
	// the other Files are, and it must call Uninstall. Empty means the
	// installed program. It must name a regular file in Files that is not
	// Program. Windows only: elsewhere Install returns an error that
	// matches ErrUnsupported.
	//
	// Experimental: new in 0.4.
	Uninstaller string
	// KeepSource leaves the AppImage (Linux) or the .app bundle (macOS)
	// where it was. False moves it, as people expect from an installer.
	KeepSource bool
	// DesktopShortcut also puts a shortcut on the Desktop (Windows).
	DesktopShortcut bool
	// Command also makes ~/.local/bin/<Command> a link to the installed
	// program (Linux); empty means none. One path component.
	Command string
	// Confirm, when not nil, is called with what is installed now, or nil,
	// once no other Install or Uninstall can change it and before
	// anything is written. Its error stops Install, which returns it. A
	// program that asked the user first checks here that its question
	// still holds.
	//
	// Experimental: new in 0.4.
	Confirm func(old *Installation) error
	// UninstallArgs are the arguments of the uninstall command (Windows);
	// nil means [UninstallArg]. IsUninstall knows only UninstallArg.
	UninstallArgs []string
}

// UninstallArg is the argument the Windows uninstall entry passes by
// default; see IsUninstall.
const UninstallArg = "--radlib-uninstall"

// Installation is what Install wrote, as its record says.
type Installation struct {
	ID      string
	Version string
	// Dir is the install folder.
	Dir string
	// Target is the installed program (the AppImage on Linux when one
	// was installed): what app/update replaces. Set Updater.Target to it.
	Target    string
	Installed time.Time
	// Partial means Install stopped part way. Uninstall removes what it
	// wrote; Install again finishes it.
	Partial bool
	// Running means the running program is this installed copy.
	Running bool
	// DesktopShortcut means the Desktop shortcut Install made is still
	// there (Windows). An update that should keep it passes it on as
	// Options.DesktopShortcut, since Install removes one it is not asked
	// for.
	//
	// Experimental: new in 0.4.
	DesktopShortcut bool
	// DefaultsErr is set by Install (Linux) when the program is installed
	// and its types are registered, but the user's mimeapps.list could not
	// be changed, so that it may not be their default program. It matches
	// assoc.ErrDefaults. A later Install of the same types does not try
	// again, so nil then does not mean the program is the default (see
	// assoc.IsDefault): tell the user, who can choose it. An update that
	// drops types may leave the list still naming the program for them.
	DefaultsErr error
}

// UninstallOptions configures Uninstall.
type UninstallOptions struct {
	// OnUninstall runs first, for the program's own cleanup (sys/autostart,
	// notify.Unregister, settings). Its error stops the uninstall before
	// anything is removed.
	OnUninstall func(ctx context.Context) error
}

// Errors.
var (
	ErrManaged      = errors.New("install: installed by a package manager")
	ErrElevated     = errors.New("install: refusing to run with administrator rights")
	ErrExists       = errors.New("install: a file install did not create is in the way")
	ErrNotInstalled = errors.New("install: not installed")
	ErrUnsupported  = errs.Unsupported("install: not supported on this system")
)

// LeftoverError lists what Uninstall left in place: files whose content
// changed since Install wrote them, files outside the folders Install
// writes to (a changed record), and files it could not remove.
type LeftoverError struct {
	Paths []string
}

func (e *LeftoverError) Error() string {
	return fmt.Sprintf("install: %d files left in place: %s", len(e.Paths), strings.Join(e.Paths, ", "))
}

// IsUninstall reports whether args (os.Args) ask for an uninstall: an
// argument after the program name is UninstallArg.
func IsUninstall(args []string) bool {
	return len(args) > 1 && slices.Contains(args[1:], UninstallArg)
}

// host is what the package reads from the system, so tests can replace it.
type host struct {
	dirs     func() *dirs.Dirs
	elevated func() bool
	managed  func() string
	// source returns the running program: the AppImage file (appImage
	// true) or the resolved executable.
	source func() (path string, appImage bool, err error)
	now    func() time.Time
}

var sys = host{
	dirs:     dirs.Default,
	elevated: privilege.Elevated,
	managed:  update.Managed,
	source:   runningSource,
	now:      time.Now,
}

func runningSource() (string, bool, error) {
	if p, ok := appimage.Path(); ok {
		return p, true, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return "", false, err
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	return exe, false, nil
}

// Find returns the installation of the program with this ID, or nil and
// no error when there is none. Like Install it refuses to run with
// administrator rights (ErrElevated): the record is the user's file.
func Find(id string) (*Installation, error) {
	if sys.elevated() {
		return nil, ErrElevated
	}
	if err := checkID(id); err != nil {
		return nil, err
	}
	d := sys.dirs()
	r, err := readRecord(d, id)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := r.usable(d); err != nil {
		return nil, err
	}
	inst := &Installation{
		ID: r.ID, Version: r.Version, Dir: r.Dir, Target: r.Target,
		Installed: r.Installed, Partial: r.State != stateInstalled,
	}
	if src, _, err := sys.source(); err == nil && r.Target != "" {
		if b := bundleOf(src); b != "" && runtime.GOOS == "darwin" {
			src = b // the target is the bundle
		}
		inst.Running = samePath(src, r.Target)
	}
	inst.DesktopShortcut = desktopShortcut(d, r)
	return inst, nil
}

// Install installs the program for the current user and returns what it
// wrote. Installing again over an existing installation of the same ID
// replaces it (an upgrade or a repair). Install never deletes a file it
// did not write: a file or link in its way (a desktop file, icon,
// command link or file in Dir) that its record does not list with that
// content gives ErrExists. A Windows shortcut Install wrote is replaced
// while it still starts the program, with any change made to it.
//
// ctx is checked between files; when it ends, Install stops and the
// record says what was written, so Uninstall removes it.
func Install(ctx context.Context, opt *Options) (*Installation, error) {
	if opt == nil {
		return nil, errors.New("install: nil Options")
	}
	if sys.elevated() {
		return nil, ErrElevated
	}
	if err := checkApp(&opt.App); err != nil {
		return nil, err
	}
	if opt.Command != "" {
		if err := checkComponent("Command", opt.Command); err != nil {
			return nil, err
		}
	}
	if (opt.Program != "" || opt.Uninstaller != "") && runtime.GOOS != "windows" {
		return nil, fmt.Errorf("install: Options.Program and Options.Uninstaller are for Windows: %w", ErrUnsupported)
	}
	// ErrManaged is about the program that installs itself; a setup
	// program installs the one it carries, wherever it runs from.
	if opt.Program == "" {
		if m := sys.managed(); m != "" {
			return nil, fmt.Errorf("%w (%s)", ErrManaged, m)
		}
	}
	d := sys.dirs()
	if _, err := platformRoots(d, opt.App.ID, opt.App.Name); err != nil {
		return nil, err
	}
	// Windows reads some names as something else; refuse them before
	// anything is written.
	if runtime.GOOS == "windows" {
		if err := checkWindowsFiles(opt.Files, opt.App.Name+".exe", opt.Program, opt.Uninstaller); err != nil {
			return nil, err
		}
	}
	unlock, err := lockRecords(ctx, d)
	if err != nil {
		return nil, err
	}
	defer unlock()
	if opt.Confirm != nil {
		old, err := Find(opt.App.ID)
		if err == nil {
			err = opt.Confirm(old)
		}
		if err != nil {
			return nil, err
		}
	}
	return install(ctx, opt)
}

// Uninstall removes the installation of the program with this ID: its
// file type registrations, menu entries, icons, links, files and the
// folders Install created, then the record. It runs opt.OnUninstall
// first. Files it leaves (see the package doc) are listed in a
// *LeftoverError; the record is removed even then. On Linux it can
// return an error matching assoc.ErrDefaults after everything else was
// removed, when mimeapps.list still names the program and could not be
// changed.
func Uninstall(ctx context.Context, id string, opt *UninstallOptions) error {
	if sys.elevated() {
		return ErrElevated
	}
	if err := checkID(id); err != nil {
		return err
	}
	d := sys.dirs()
	if _, err := recordPath(d, id); err != nil {
		return err
	}
	if _, err := readRecord(d, id); errors.Is(err, fs.ErrNotExist) {
		return ErrNotInstalled // without creating the records folder
	}
	unlock, err := lockRecords(ctx, d)
	if err != nil {
		return err
	}
	defer unlock()
	r, err := readRecord(d, id)
	if errors.Is(err, fs.ErrNotExist) {
		return ErrNotInstalled
	}
	if err != nil {
		return err
	}
	// Check the record before the program's own cleanup runs, so a
	// record Uninstall will refuse does not cost the user their settings.
	if err := r.usable(d); err != nil {
		return err
	}
	if opt != nil && opt.OnUninstall != nil {
		if err := opt.OnUninstall(ctx); err != nil {
			return err
		}
	}
	return uninstall(ctx, d, r)
}

// Relaunch starts the installed copy with args, detached from this
// process, and returns once it has started. The caller then exits.
func Relaunch(inst *Installation, args ...string) error {
	if sys.elevated() {
		return ErrElevated
	}
	if inst == nil || inst.Target == "" || !filepath.IsAbs(inst.Target) {
		return errors.New("install: Relaunch needs an Installation with an absolute Target")
	}
	return relaunch(inst.Target, args)
}

// checkID applies SR0 M1 to an app ID.
func checkID(id string) error {
	if err := appid.ID(id); err != nil {
		return fmt.Errorf("install: App.ID %q is not a reverse-DNS ID: %w", id, err)
	}
	return nil
}

// checkComponent applies SR0 M1 to a name used as one path component.
func checkComponent(what, s string) error {
	if err := appid.Name(s); err != nil {
		return fmt.Errorf("install: %s %q: %w", what, s, err)
	}
	return nil
}

func checkApp(a *App) error {
	if err := checkID(a.ID); err != nil {
		return err
	}
	if err := checkComponent("App.Name", a.Name); err != nil {
		return err
	}
	for what, s := range map[string]string{"App.Version": a.Version, "App.Publisher": a.Publisher, "App.Summary": a.Summary, "App.Homepage": a.Homepage} {
		if err := appid.Text(s); err != nil {
			return fmt.Errorf("install: %s %w", what, err)
		}
	}
	for _, c := range a.Categories {
		if c == "" || strings.ContainsAny(c, ";=[]\\") || strings.IndexFunc(c, unicode.IsControl) >= 0 {
			return fmt.Errorf("install: bad category %q", c)
		}
	}
	return nil
}

// samePath reports whether two paths name the same file.
func samePath(a, b string) bool {
	if a == b {
		return true
	}
	fa, err1 := os.Stat(a)
	fb, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(fa, fb)
}
