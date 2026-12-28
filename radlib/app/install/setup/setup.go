// Package setup is the program inside the Windows setup programs that
// app/build's Builder.WindowsInstaller makes. A program does not import
// it: the build step writes a main package that calls [Main].
//
// The setup program installs the files it carries for the user who runs
// it, with app/install: into %LOCALAPPDATA%\Programs\<Name>, with a Start
// Menu shortcut, the file types and an "Installed apps" entry. It writes
// nothing else, unpacks nothing to a temporary folder, and asks once
// before it starts. The same program without files in it is the
// uninstall.exe beside the installed program.
//
// It never asks for administrator rights and refuses to run with them:
// it would then write where the user, and every program of theirs, can
// change files under its hands.
//
// # For all users
//
// A setup program made with WindowsInstallerOptions.AllUsers installs for
// every user of the computer, with install.InstallAllUsers: into
// Program Files\<Name>, with an entry in everybody's Start menu and in
// "Installed apps", and the file types for all users. Windows asks for
// administrator rights when it starts, and names the publisher there only
// when the file is signed: an unsigned one says "Unknown publisher", which
// people should refuse. It is another file than the setup program for one
// user, and neither becomes the other.
//
// It is made to be started by somebody without administrator rights while
// an administrator types the password. So it keeps nothing of the
// environment, refuses to start with GODEBUG set or beside a folder
// "<setup program>.local" (which redirects DLLs), reads the files it
// installs from its own image and not from its file, writes only where
// administrators can, shows no window that leads to another program, and
// starts nothing: there is no "Open" at the end. uninstall.exe removes the
// one program it was built for and refuses to run from another folder.
//
// What is different: --desktop is refused. Files that are in use go at the
// next restart of Windows, uninstall.exe always. Not covered: a copy that
// a user installed for themselves stays beside it, and its file types win
// for that user; what the program registered for a user at run time
// (sys/notify, sys/autostart) stays after an uninstall; a program whose
// Name changed, or that another kind of setup program put in Program
// Files, has to be uninstalled first. Any user can keep an update from
// finishing by holding a file of the program open; starting the setup
// program again completes it. An older setup program replaces a newer
// version if whoever starts it agrees, or with --allow-downgrade.
//
// # Command line
//
//	--silent, /S        ask nothing and show nothing
//	--desktop           also put a shortcut on the Desktop
//	--allow-downgrade   with --silent, replace a newer version
//
// An update keeps the Desktop shortcut the user chose earlier. The exit
// codes are Windows Installer's where it has one:
//
//	0     done
//	1     failed; with --silent the reason is written to standard error
//	5     refused to run with administrator rights, or for all users without
//	32    uninstall: the program is running, or for all users a file of it is
//	      held open; uninstall again
//	87    wrong arguments
//	1602  the user cancelled
//	1605  uninstall: not installed
//	1638  a newer version is installed
//
// Updating while the program runs works: the running copy goes on, and
// the next start is the new version. When a first install fails, what it
// had written is removed again.
//
// Uninstall removes what app/install recorded, the program's
// notification registration (sys/notify) and its start at login
// (sys/autostart). Both are looked up by App.ID: a program that uses
// another ID there removes them itself (WindowsInstallerOptions.
// AppUninstalls).
//
// uninstall.exe cannot delete itself while it runs, so a copy of it stays
// in %TEMP% (or, when that is on another drive, in
// %LOCALAPPDATA%\radlib-install) until the next install or uninstall of any
// program made this way, or until Temp is cleaned.
//
// # Limits
//
// An update stops at an installed file that the user changed, and names
// it: keep settings elsewhere (sys/dirs). A setup program that is killed
// during a first install leaves files and no "Installed apps" entry; start
// it again to finish. An account whose programs all have administrator
// rights (User Account Control off, or the built-in Administrator) can
// neither install nor uninstall.
//
// The window is in English. The folder cannot be chosen. A setup program
// is for one architecture. Its checksum finds a damaged download, not a
// changed one: that takes a signature (WindowsInstallerOptions.Sign).
//
// # Status
//
// Experimental: new in 0.4.
package setup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strings"

	"git.radon.win/radon/radgo/radlib/app/install"
	"git.radon.win/radon/radgo/radlib/internal/setuppack"
	"git.radon.win/radon/radgo/radlib/internal/vercmp"
)

// Exit codes.
const (
	exitOK           = 0
	exitFailed       = 1
	exitElevated     = 5    // ERROR_ACCESS_DENIED
	exitRunning      = 32   // ERROR_SHARING_VIOLATION
	exitArgs         = 87   // ERROR_INVALID_PARAMETER
	exitCancelled    = 1602 // ERROR_INSTALL_USEREXIT
	exitNotInstalled = 1605 // ERROR_UNKNOWN_PRODUCT
	exitNewer        = 1638 // ERROR_PRODUCT_VERSION
)

// idArg names the app for uninstall.exe, which carries nothing itself.
const idArg = "--id"

// options is the parsed command line.
type options struct {
	silent, desktop, downgrade bool
	remove                     bool // uninstall
	id                         string
}

// parseArgs reads the command line. For all users nothing in it may name
// a program: uninstall.exe knows its own.
func parseArgs(args []string, allUsers bool) (options, error) {
	var o options
	for i := 0; i < len(args); i++ {
		switch a := args[i]; a {
		case "--silent", "/S":
			o.silent = true
		case "--desktop":
			o.desktop = true
		case "--allow-downgrade":
			o.downgrade = true
		case install.UninstallArg:
			o.remove = true
		case idArg:
			if i++; i == len(args) {
				return o, fmt.Errorf("%s needs a value", idArg)
			}
			o.id = args[i]
		default:
			return o, fmt.Errorf("unknown argument %q", a)
		}
	}
	if allUsers {
		if o.id != "" || o.desktop || o.remove && o.downgrade {
			return o, errors.New("these arguments are not for a program that is installed for all users")
		}
		return o, nil
	}
	if o.remove && (o.id == "" || o.desktop || o.downgrade) || !o.remove && o.id != "" {
		return o, errors.New("these arguments do not go together")
	}
	return o, nil
}

// button is what the user pressed.
type button int

const (
	buttonNone   button = iota // the window was closed or could not be shown
	buttonCancel               // Cancel, Close, Escape and the title bar's X
	buttonYes                  // the page's action
)

type icon int

const (
	iconApp icon = iota
	iconWarning
	iconError
)

// page is what the window shows.
type page struct {
	title   string // of the window
	icon    icon
	heading string
	text    string
	details string // folded away at first
	yes     string // label of the action button; "" for none
	cancel  string // label of the other button; "" means Close
	check   string // label of the check box; "" for none
	checked bool
	busy    bool // a moving progress bar, and no way out
}

// window shows one page at a time.
type window interface {
	// ask shows p and waits for a button. checked is the box's state.
	ask(p page) (b button, checked bool)
	// busy shows p and returns.
	busy(p page)
	close()
}

// host is what the setup program uses of the system, so that the tests
// can run it anywhere.
type host struct {
	elevated func() bool
	// always reports whether every program of this account has
	// administrator rights, so that no other way to start this one helps.
	always  func() bool
	payload func() (*setuppack.Payload, error)
	find    func(id string) (*install.Installation, error)
	install func(context.Context, *install.Options) (*install.Installation, error)
	// uninstall runs first, when not nil, once nothing else can change
	// the installation, and stops at its error.
	uninstall func(ctx context.Context, id string, first func(context.Context) error) error
	// cleanup removes what the program registered at run time.
	cleanup  func(ctx context.Context, id string) error
	relaunch func(*install.Installation) error
	// running reports whether the program at path runs now, or an older
	// version of it that an update moved aside.
	running func(path string) bool
	// version is the version the program file at path states, or "".
	version func(path string) string
	window  window
	stderr  io.Writer

	// allUsers, when not nil, makes it a program for all users.
	allUsers *allUsers
}

// allUsers is what differs in a setup program for all users.
type allUsers struct {
	// resetEnv replaces the environment that the caller gave the process.
	resetEnv func() error
	// prepare does what else it takes to go on with administrator rights.
	prepare func() error
	// id is the program that uninstall.exe was built for, or "" in a setup
	// program.
	id string
	// inPlace fails when uninstall.exe does not run from the folder that it
	// uninstalls.
	inPlace func() error
}

// session is one run.
type session struct {
	host
	options
	title string
}

// run is the whole program; it returns the exit code.
func (h host) run(ctx context.Context, args []string) int {
	defer h.window.close()
	s := &session{host: h, title: "Setup"}
	// Never a window when a script asked for none.
	s.silent = slices.Contains(args, "--silent") || slices.Contains(args, "/S")
	if h.allUsers != nil {
		// Before anything else, as a window loads much of Windows.
		if code := s.startAllUsers(); code != exitOK {
			return code
		}
	}
	o, err := parseArgs(args, h.allUsers != nil)
	if err != nil {
		return s.fail(exitArgs, "Setup was started with wrong arguments", err)
	}
	s.options = o
	if a := h.allUsers; a != nil {
		switch {
		case a.id != "":
			s.remove, s.id = true, a.id
		case o.remove:
			return s.fail(exitArgs, "This program only installs", errors.New("To uninstall, open Settings, Apps, Installed apps."))
		}
	}
	if s.remove {
		s.title = "Uninstall"
	}
	if a := h.allUsers; a != nil {
		if s.remove {
			if err := a.inPlace(); err != nil {
				return s.fail(exitFailed, "This program is not where it was installed",
					fmt.Errorf("To uninstall, open Settings, Apps, Installed apps. (%w)", err))
			}
		}
	} else if h.elevated() {
		if h.always() {
			return s.fail(exitElevated, "This Windows account always has administrator rights",
				errors.New("User Account Control is off, or this is the built-in Administrator account. The program is installed for one user, without administrator rights, which is not possible here. Use another account, or turn User Account Control on."))
		}
		return s.fail(exitElevated, "Start this again without administrator rights",
			errors.New("The program is installed for your user account only, and that needs no administrator rights. Open the file with a double-click instead of \"Run as administrator\"."))
	}
	if s.remove {
		return s.runUninstall(ctx)
	}
	p, err := h.payload()
	switch {
	case errors.Is(err, setuppack.ErrNoPayload):
		return s.fail(exitArgs, "This program only uninstalls",
			errors.New("To uninstall, open Settings, Apps, Installed apps."))
	case errors.Is(err, setuppack.ErrDamaged):
		return s.failDetails(exitFailed, "This setup file is damaged", "Download it again.", err)
	case err != nil:
		return s.fail(exitFailed, "The setup file cannot be read", err)
	}
	return s.runInstall(ctx, p)
}

// startAllUsers checks and prepares a process for all users. It shows no
// window before the environment is no longer the caller's.
func (s *session) startAllUsers() int {
	a := s.allUsers
	if a.id != "" {
		s.title = "Uninstall"
	}
	if !s.elevated() { // nothing to gain here
		return s.fail(exitElevated, "This needs administrator rights",
			errors.New("Start it again and agree when Windows asks."))
	}
	if err := a.resetEnv(); err != nil {
		fmt.Fprintf(s.stderr, "%s cannot start safely. %s\n", s.title, message(err))
		return exitFailed
	}
	if err := a.prepare(); err != nil {
		return s.fail(exitFailed, s.title+" cannot start safely", err)
	}
	return exitOK
}

// fail reports err and returns code.
func (s *session) fail(code int, heading string, err error) int {
	return s.report(code, heading, message(err), "")
}

// failDetails is fail with a plain sentence for the user and err folded
// away.
func (s *session) failDetails(code int, heading, text string, err error) int {
	return s.report(code, heading, text, message(err))
}

func (s *session) report(code int, heading, text, details string) int {
	fmt.Fprintf(s.stderr, "%s. %s\n", heading, strings.TrimSpace(text+" "+details))
	if !s.silent {
		s.window.ask(page{title: s.title, icon: iconError, heading: heading, text: text, details: details})
	}
	return code
}

// message is err's text without the package name in front.
func message(err error) string {
	t := err.Error()
	for _, p := range []string{"install: ", "setuppack: "} {
		t = strings.TrimPrefix(t, p)
	}
	return t
}

func (s *session) runInstall(ctx context.Context, p *setuppack.Payload) int {
	m := &p.Manifest
	s.title = m.Name + " Setup"
	for try := 0; ; try++ {
		code, again := s.tryInstall(ctx, p)
		if !again {
			return code
		}
		if try == 5 {
			return s.fail(exitFailed, m.Name+" was not installed", errChanged)
		}
	}
}

// errChanged means that another setup program installed or removed the
// program between the question and the install.
var errChanged = errors.New("another setup program is changing it at the same time")

// errComplete stops an undo that would remove a whole installation.
var errComplete = errors.New("the installation is complete")

// tryInstall asks and installs. again means that what is installed
// changed meanwhile, so the question has to be asked again.
func (s *session) tryInstall(ctx context.Context, p *setuppack.Payload) (code int, again bool) {
	m := &p.Manifest
	old, err := s.find(m.ID)
	if err != nil {
		return s.fail(exitFailed, m.Name+" cannot be installed", err), false
	}
	has := s.installedVersion(old, m.FileVersion)
	newer := old != nil && vercmp.Compare(has, m.Version) > 0
	desktop := s.desktop || old != nil && old.DesktopShortcut // never for all users
	if s.silent {
		if newer && !s.downgrade {
			return s.fail(exitNewer, "A newer version is installed",
				fmt.Errorf("%s %s is installed; --allow-downgrade replaces it with %s.", m.Name, has, m.Version)), false
		}
	} else {
		ask := askInstall(m, old, has, newer, s.allUsers != nil)
		ask.title, ask.checked = s.title, desktop
		b, checked := s.window.ask(ask)
		if b != buttonYes {
			return exitCancelled, false
		}
		desktop = checked
		s.window.busy(page{title: s.title, heading: "Installing " + m.Name, busy: true})
	}

	opt := &install.Options{
		App: install.App{
			ID: m.ID, Name: m.Name, Version: m.Version, Publisher: m.Publisher,
			Summary: m.Summary, Homepage: m.Homepage, Types: m.Types,
		},
		Files:           p.Files,
		Program:         m.Program,
		Uninstaller:     m.Uninstaller,
		DesktopShortcut: desktop,
		Confirm: func(now *install.Installation) error {
			if (old == nil) != (now == nil) || old != nil &&
				(old.Version != now.Version || old.Partial != now.Partial || !old.Installed.Equal(now.Installed) || s.installedVersion(now, m.FileVersion) != has) {
				return errChanged
			}
			return nil
		},
	}
	if m.Uninstaller != "" {
		opt.UninstallArgs = []string{install.UninstallArg, idArg, m.ID}
		if s.allUsers != nil {
			opt.UninstallArgs = nil // it knows its own ID
		}
	}
	// inst.DefaultsErr is not shown: only Linux sets it.
	inst, err := s.install(ctx, opt)
	switch {
	case errors.Is(err, errChanged):
		return 0, true
	case errors.Is(err, install.ErrExists):
		if old == nil {
			// It can come up part way too.
			if uerr := s.undo(ctx, m.ID); uerr != nil && !errors.Is(uerr, install.ErrNotInstalled) && !errors.Is(uerr, errComplete) {
				err = errors.Join(err, uerr)
			}
		}
		return s.failDetails(exitFailed, m.Name+" was not installed",
			"A file or folder is in the way that this program did not put there, or that was changed since. Move the one named below to another folder, then start setup again.", err), false
	case err != nil && old != nil:
		// Install says so in the record before it changes anything.
		if now, ferr := s.find(m.ID); ferr == nil && now != nil && !now.Partial && now.Installed.Equal(old.Installed) {
			return s.failDetails(exitFailed, m.Name+" was not updated", "The installed version is as it was before.", err), false
		}
		return s.failDetails(exitFailed, m.Name+" was not updated completely",
			"Start setup again to finish. Until then "+m.Name+" may not work.", err), false
	case err != nil:
		// Leave nothing of a first install that did not work. If it failed
		// before it wrote anything there is no record, and ErrNotInstalled
		// says so. Another setup program may have finished one since.
		uerr := s.undo(ctx, m.ID)
		if uerr != nil && !errors.Is(uerr, install.ErrNotInstalled) && !errors.Is(uerr, errComplete) {
			err = errors.Join(err, uerr)
		}
		return s.fail(exitFailed, m.Name+" was not installed", err), false
	}
	if s.silent {
		return exitOK, false
	}
	done := page{
		title: s.title, heading: m.Name + " is installed",
		text: "You find it in the Start menu.",
		yes:  "Open " + m.Name,
	}
	if s.allUsers != nil {
		// Started from here it would have administrator rights.
		done.yes = ""
	}
	b, _ := s.window.ask(done)
	if b == buttonYes {
		if err := s.relaunch(inst); err != nil {
			s.fail(exitOK, m.Name+" is installed but did not start", err)
		}
	}
	return exitOK, false
}

// undo removes an install that stopped part way, and no other.
func (s *session) undo(ctx context.Context, id string) error {
	return s.uninstall(ctx, id, func(context.Context) error {
		inst, err := s.find(id)
		if err == nil && inst != nil && !inst.Partial {
			err = errComplete
		}
		return err
	})
}

// installedVersion is the version of old: what the record says, or what
// the program file says when that is newer, since app/update replaces the
// program and not the record.
func (s *session) installedVersion(old *install.Installation, fromFile bool) string {
	if old == nil {
		return ""
	}
	if !fromFile {
		return old.Version
	}
	if v := s.version(old.Target); v != "" && vercmp.Compare(v, old.Version) > 0 {
		return v
	}
	return old.Version
}

// askInstall is the first page of an install over old, whose version is
// has.
func askInstall(m *setuppack.Manifest, old *install.Installation, has string, newer, allUsers bool) page {
	name := strings.TrimSpace(m.Name + " " + m.Version)
	p := page{
		heading: "Install " + name + "?",
		yes:     "Install", cancel: "Cancel",
		check: "Put a shortcut on the desktop",
	}
	var text []string
	switch {
	case old == nil:
	case newer:
		p.icon = iconWarning
		p.heading = "Replace " + strings.TrimSpace(m.Name+" "+has) + " with the older " + name + "?"
		text = append(text, "A newer version is installed. The older one may not be able to read files and settings that the newer one saved.")
		p.yes = "Replace"
	case old.Partial:
		text = append(text, "An earlier install stopped part way. This one finishes it.")
	case vercmp.Compare(has, m.Version) == 0:
		p.heading = "Install " + name + " again?"
		text = append(text, "This version is installed already. Installing it again repairs it.")
	default:
		p.heading = "Update " + m.Name + " to " + m.Version + "?"
		text = append(text, strings.TrimSpace("Installed now: "+has))
		p.yes = "Update"
	}
	if m.Summary != "" {
		text = append(text, m.Summary)
	}
	if m.Publisher != "" {
		text = append(text, "Publisher, as this file states: "+m.Publisher)
	}
	if allUsers {
		p.check = ""
		text = append(text, "It is installed for everybody who uses this computer.")
	} else {
		text = append(text, "It is installed for your user account only.")
	}
	p.text = strings.Join(text, "\n\n")
	return p
}

func (s *session) runUninstall(ctx context.Context) int {
	inst, err := s.find(s.id)
	if err != nil {
		return s.fail(exitFailed, "The program cannot be uninstalled", err)
	}
	if inst == nil {
		return s.fail(exitNotInstalled, "The program is not installed", fmt.Errorf("Nothing is recorded for %q.", s.id))
	}
	name := programName(inst.Target)
	if name == "" { // the record names no program
		name = s.id
	}
	s.title = "Uninstall " + name
	if !s.silent {
		b, _ := s.window.ask(page{
			title: s.title, heading: "Uninstall " + name + "?",
			text: "Your documents stay.",
			yes:  "Uninstall", cancel: "Cancel",
		})
		if b != buttonYes {
			return exitCancelled
		}
	}
	for s.running(inst.Target) {
		if s.silent {
			return s.fail(exitRunning, name+" is running", errors.New("Close it first."))
		}
		b, _ := s.window.ask(page{
			title: s.title, icon: iconWarning, heading: name + " is running",
			text: "Save your work and close it, then try again.",
			yes:  "Try again", cancel: "Cancel",
		})
		if b != buttonYes {
			return exitCancelled
		}
	}
	if !s.silent {
		s.window.busy(page{title: s.title, heading: "Uninstalling " + name, busy: true})
	}
	err = s.uninstall(ctx, s.id, nil)
	// After the files, and only when they are gone: a refused uninstall
	// keeps the program whole.
	gone := err == nil
	if err != nil {
		now, ferr := s.find(s.id)
		gone = ferr == nil && now == nil
	}
	if gone {
		if cerr := s.cleanup(ctx, s.id); cerr != nil {
			fmt.Fprintln(s.stderr, "cleaning up:", cerr)
		}
	}
	left, other := splitLeftovers(err)
	if other != nil {
		return s.fail(exitFailed, name+" was not uninstalled completely", err)
	}
	if left != nil && !gone && s.allUsers != nil {
		return s.failDetails(exitRunning, name+" was not uninstalled completely",
			"Another program holds files of it open. Close it, or restart Windows, then uninstall "+name+" again.", left)
	}
	done := page{title: s.title, heading: name + " is uninstalled"}
	if left != nil {
		fmt.Fprintln(s.stderr, message(err))
		done.text = "Some files are left: they were changed after the install, or are in use."
		done.details = strings.Join(left.Paths, "\n")
	}
	if !s.silent {
		s.window.ask(done)
	}
	return exitOK
}

// splitLeftovers takes the list of files left out of Uninstall's error.
func splitLeftovers(err error) (left *install.LeftoverError, other error) {
	if j, ok := err.(interface{ Unwrap() []error }); ok {
		for _, e := range j.Unwrap() {
			l, o := splitLeftovers(e)
			if l != nil {
				left = l
			}
			other = errors.Join(other, o)
		}
		return left, other
	}
	if errors.As(err, &left) {
		return left, nil
	}
	return nil, err
}

// programName is the app's name as app/install names its program.
func programName(target string) string {
	return strings.TrimSuffix(target[strings.LastIndexAny(target, `\/`)+1:], ".exe")
}

// openPayload reads the payload of the setup program f. f must stay open
// while the payload is used.
func openPayload(f fs.File) (*setuppack.Payload, error) {
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	r, ok := f.(io.ReaderAt)
	if !ok {
		return nil, errors.New("setup: not a regular file")
	}
	return setuppack.Open(r, fi.Size())
}
