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
//	5     refused to run with administrator rights
//	32    uninstall: the program is running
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
// AppUninstalls). A running program cannot delete its own file, so
// uninstall.exe moves itself to %TEMP%; see app/install.
//
// # Limits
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

func parseArgs(args []string) (options, error) {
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
	elevated  func() bool
	payload   func() (*setuppack.Payload, error)
	find      func(id string) (*install.Installation, error)
	install   func(context.Context, *install.Options) (*install.Installation, error)
	uninstall func(ctx context.Context, id string) error
	// cleanup removes what the program registered at run time.
	cleanup  func(ctx context.Context, id string) error
	relaunch func(*install.Installation) error
	// running reports whether the program at path runs now.
	running func(path string) bool
	window  window
	stderr  io.Writer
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
	o, err := parseArgs(args)
	s.options = o
	if err != nil {
		return s.fail(exitArgs, "Setup was started with wrong arguments", err)
	}
	if o.remove {
		s.title = "Uninstall"
	}
	if h.elevated() {
		return s.fail(exitElevated, "Start this again without administrator rights",
			errors.New("The program is installed for your user account only, and that needs no administrator rights. Open the file with a double-click instead of \"Run as administrator\"."))
	}
	if o.remove {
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
	old, err := s.find(m.ID)
	if err != nil {
		return s.fail(exitFailed, m.Name+" cannot be installed", err)
	}
	newer := old != nil && !old.Partial && vercmp.Compare(old.Version, m.Version) > 0
	desktop := s.desktop || old != nil && old.DesktopShortcut
	if s.silent {
		if newer && !s.downgrade {
			return s.fail(exitNewer, "A newer version is installed",
				fmt.Errorf("%s %s is installed; --allow-downgrade replaces it with %s.", m.Name, old.Version, m.Version))
		}
	} else {
		ask := askInstall(m, old, newer)
		ask.title, ask.checked = s.title, desktop
		b, checked := s.window.ask(ask)
		if b != buttonYes {
			return exitCancelled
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
	}
	if m.Uninstaller != "" {
		opt.UninstallArgs = []string{install.UninstallArg, idArg, m.ID}
	}
	inst, err := s.install(ctx, opt)
	if err != nil {
		if old == nil {
			// Leave nothing of an install that did not work. If it failed
			// before it wrote anything there is no record, and
			// ErrNotInstalled says so.
			if uerr := s.uninstall(ctx, m.ID); uerr != nil && !errors.Is(uerr, install.ErrNotInstalled) {
				err = errors.Join(err, uerr)
			}
		}
		return s.fail(exitFailed, m.Name+" was not installed", err)
	}
	if s.silent {
		return exitOK
	}
	b, _ := s.window.ask(page{
		title: s.title, heading: m.Name + " is installed",
		text: "You find it in the Start menu.",
		yes:  "Open " + m.Name,
	})
	if b == buttonYes {
		if err := s.relaunch(inst); err != nil {
			s.fail(exitOK, m.Name+" is installed but did not start", err)
		}
	}
	return exitOK
}

// askInstall is the first page of an install over old.
func askInstall(m *setuppack.Manifest, old *install.Installation, newer bool) page {
	name := strings.TrimSpace(m.Name + " " + m.Version)
	p := page{
		heading: "Install " + name + "?",
		yes:     "Install", cancel: "Cancel",
		check: "Put a shortcut on the desktop",
	}
	var text []string
	switch {
	case old == nil:
	case old.Partial:
		text = append(text, "An earlier install stopped part way. This one finishes it.")
	case newer:
		p.icon = iconWarning
		p.heading = "Replace " + strings.TrimSpace(m.Name+" "+old.Version) + " with the older " + name + "?"
		text = append(text, "A newer version is installed. The older one may not be able to read files and settings that the newer one saved.")
		p.yes = "Replace"
	case vercmp.Compare(old.Version, m.Version) == 0:
		p.heading = "Install " + name + " again?"
		text = append(text, "This version is installed already. Installing it again repairs it.")
	default:
		p.heading = "Update " + m.Name + " to " + m.Version + "?"
		text = append(text, strings.TrimSpace("Installed now: "+old.Version))
		p.yes = "Update"
	}
	if m.Summary != "" {
		text = append(text, m.Summary)
	}
	if m.Publisher != "" {
		text = append(text, "Publisher, as this file states: "+m.Publisher)
	}
	text = append(text, "It is installed for your user account only.")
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
	err = s.uninstall(ctx, s.id)
	var left *install.LeftoverError
	if err != nil && !errors.As(err, &left) {
		return s.fail(exitFailed, name+" was not uninstalled completely", err)
	}
	// After the files: a refused uninstall keeps the program whole.
	if cerr := s.cleanup(ctx, s.id); cerr != nil {
		fmt.Fprintln(s.stderr, "cleaning up:", cerr)
	}
	done := page{title: s.title, heading: name + " is uninstalled"}
	if left != nil {
		fmt.Fprintln(s.stderr, message(err))
		done.text = "Some files were changed or added after the install and were left in place."
		done.details = strings.Join(left.Paths, "\n")
	}
	if !s.silent {
		s.window.ask(done)
	}
	return exitOK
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
