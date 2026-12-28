package setup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/app/install"
	"git.radon.win/radon/radgo/radlib/internal/setuppack"
)

func TestParseArgs(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want options
		bad  bool
	}{
		{"", options{}, false},
		{"--silent --desktop", options{silent: true, desktop: true}, false},
		{"/S --allow-downgrade", options{silent: true, downgrade: true}, false},
		{"--radlib-uninstall --id org.example.Pad --silent", options{silent: true, remove: true, id: "org.example.Pad"}, false},
		{"--radlib-uninstall", options{}, true},
		{"--radlib-uninstall --id", options{}, true},
		{"--radlib-uninstall --id a.b --desktop", options{}, true},
		{"--id a.b", options{}, true},
		{"--quiet", options{}, true},
		{"file.txt", options{}, true},
	} {
		got, err := parseArgs(strings.Fields(tc.in), false)
		if (err != nil) != tc.bad || !tc.bad && got != tc.want {
			t.Errorf("%q: %+v, %v", tc.in, got, err)
		}
	}
}

// fake is a host and a window that write down what happens.
type fake struct {
	t         *testing.T
	log       []string
	answers   []string // "yes", "no", "yes+" and "yes-" with the box set or not
	old       *install.Installation
	findErr   error
	packErr   error
	instErr   error
	uninsErr  error
	elevated  bool
	always    bool
	changed   int // how often another setup program comes first
	noFileVer bool
	fileVer   string // what the installed program file says
	gone      bool   // the record is gone though uninstall failed
	others    bool   // another setup program finished an install
	partial   bool   // the install stopped part way
	removed   bool
	running   int // how many times the program is found running
	opt       *install.Options
	manifest  setuppack.Manifest
	stderr    bytes.Buffer
	pages     []page
	all       *allUsers
}

func (f *fake) add(format string, a ...any) { f.log = append(f.log, fmt.Sprintf(format, a...)) }

func (f *fake) ask(p page) (button, bool) {
	f.pages = append(f.pages, p)
	f.add("ask %s", p.heading)
	if len(f.answers) == 0 {
		f.t.Fatalf("no answer for %+v", p)
	}
	a := f.answers[0]
	f.answers = f.answers[1:]
	switch a {
	case "yes":
		return buttonYes, p.checked
	case "yes+", "yes-":
		return buttonYes, a == "yes+"
	}
	return buttonCancel, p.checked
}
func (f *fake) busy(p page) { f.add("busy %s", p.heading) }
func (f *fake) close()      { f.add("close") }

func (f *fake) run(args ...string) int {
	f.manifest = setuppack.Manifest{ID: "org.example.Pad", Name: "Pad", Version: "1.2", Publisher: "Example", Program: "Pad.exe", Uninstaller: "uninstall.exe", FileVersion: !f.noFileVer}
	return host{
		elevated: func() bool { return f.elevated },
		payload: func() (*setuppack.Payload, error) {
			if f.packErr != nil {
				return nil, f.packErr
			}
			return &setuppack.Payload{Manifest: f.manifest}, nil
		},
		always:  func() bool { return f.always },
		version: func(string) string { return f.fileVer },
		find: func(string) (*install.Installation, error) {
			if f.removed && f.gone {
				return nil, nil
			}
			return f.old, f.findErr
		},
		install: func(_ context.Context, o *install.Options) (*install.Installation, error) {
			f.opt = o
			now := f.old
			if f.changed > 0 {
				f.changed--
				f.old = installed("1.1")
				f.old.Installed = f.old.Installed.Add(time.Duration(f.changed+1) * time.Hour)
				now = f.old
			}
			if err := o.Confirm(now); err != nil {
				f.add("changed")
				return nil, err
			}
			f.add("install desktop=%v", o.DesktopShortcut)
			if f.others {
				f.old = installed("1.2")
			}
			if f.partial {
				now := *f.old
				now.Partial = true
				f.old = &now
			}
			return &install.Installation{ID: o.App.ID}, f.instErr
		},
		uninstall: func(ctx context.Context, id string, first func(context.Context) error) error {
			if first != nil {
				if err := first(ctx); err != nil {
					f.add("undo stopped")
					return err
				}
			}
			f.add("uninstall %s", id)
			f.removed = true
			return f.uninsErr
		},
		cleanup:  func(_ context.Context, id string) error { f.add("cleanup %s", id); return nil },
		relaunch: func(*install.Installation) error { f.add("relaunch"); return nil },
		running:  func(string) bool { f.running--; return f.running >= 0 },
		window:   f, stderr: &f.stderr, allUsers: f.all,
	}.run(context.Background(), args)
}

func installed(version string) *install.Installation {
	return &install.Installation{ID: "org.example.Pad", Version: version, Target: `C:\Users\j\AppData\Local\Programs\Pad\Pad.exe`}
}

func TestRun(t *testing.T) {
	withShortcut := installed("1.1")
	withShortcut.DesktopShortcut = true
	partial := installed("9")
	partial.Partial = true
	boom := errors.New("install: disk full")
	const un = "--radlib-uninstall --id org.example.Pad"
	for _, tc := range []struct {
		name string
		f    fake
		args string
		code int
		want string // the log
	}{
		{"install", fake{answers: []string{"yes+", "yes"}}, "", 0,
			"ask Install Pad 1.2?|busy Installing Pad|install desktop=true|ask Pad is installed|relaunch|close"},
		{"do not open", fake{answers: []string{"yes", "no"}}, "", 0,
			"ask Install Pad 1.2?|busy Installing Pad|install desktop=false|ask Pad is installed|close"},
		{"cancel", fake{answers: []string{"no"}}, "", 1602, "ask Install Pad 1.2?|close"},
		{"silent", fake{}, "--silent", 0, "install desktop=false|close"},
		{"silent desktop", fake{}, "/S --desktop", 0, "install desktop=true|close"},
		{"silent update keeps the shortcut", fake{old: withShortcut}, "--silent", 0, "install desktop=true|close"},
		{"update drops the shortcut", fake{old: withShortcut, answers: []string{"yes-", "no"}}, "", 0,
			"ask Update Pad to 1.2?|busy Installing Pad|install desktop=false|ask Pad is installed|close"},
		{"again", fake{old: installed("1.2.0"), answers: []string{"no"}}, "", 1602, "ask Install Pad 1.2 again?|close"},
		{"partial and newer", fake{old: partial}, "--silent", 1638, "close"},
		{"updated itself", fake{old: installed("1.0"), fileVer: "2.0"}, "--silent", 1638, "close"},
		{"a version of its own", fake{old: installed("1.0"), fileVer: "10.0", noFileVer: true}, "--silent", 0, "install desktop=false|close"},
		{"older file than record", fake{old: installed("1.0"), fileVer: "0.9"}, "--silent", 0, "install desktop=false|close"},
		{"another setup came first", fake{changed: 1, answers: []string{"yes", "no"}}, "", 1602,
			"ask Install Pad 1.2?|busy Installing Pad|changed|ask Update Pad to 1.2?|close"},
		{"another setup came first, silent", fake{changed: 1}, "--silent", 0, "changed|install desktop=false|close"},
		{"never settles", fake{changed: 99}, "--silent", 1, "changed|changed|changed|changed|changed|changed|close"},
		{"undo spares a whole install", fake{instErr: boom, others: true}, "--silent", 1, "install desktop=false|undo stopped|close"},
		{"downgrade", fake{old: installed("1.10"), answers: []string{"yes", "no"}}, "", 0,
			"ask Replace Pad 1.10 with the older Pad 1.2?|busy Installing Pad|install desktop=false|ask Pad is installed|close"},
		{"silent downgrade", fake{old: installed("1.10")}, "--silent", 1638, "close"},
		{"allowed downgrade", fake{old: installed("1.10")}, "--silent --allow-downgrade", 0, "install desktop=false|close"},
		{"failed install is undone", fake{instErr: boom}, "--silent", 1, "install desktop=false|uninstall org.example.Pad|close"},
		{"failed update is not", fake{instErr: boom, old: installed("1")}, "--silent", 1, "install desktop=false|close"},
		{"failure is shown", fake{instErr: boom, uninsErr: install.ErrNotInstalled, answers: []string{"yes", "no"}}, "", 1,
			"ask Install Pad 1.2?|busy Installing Pad|install desktop=false|uninstall org.example.Pad|ask Pad was not installed|close"},
		{"administrator", fake{elevated: true}, "--silent", 5, "close"},
		{"administrator uninstall", fake{elevated: true, old: installed("1")}, un + " --silent", 5, "close"},
		{"damaged", fake{packErr: setuppack.ErrDamaged, answers: []string{"no"}}, "", 1, "ask This setup file is damaged|close"},
		{"no payload", fake{packErr: setuppack.ErrNoPayload, answers: []string{"no"}}, "", 87, "ask This program only uninstalls|close"},
		{"bad record", fake{findErr: boom}, "--silent", 1, "close"},
		{"bad arguments", fake{}, "--silent --what", 87, "close"},
		{"bad arguments first", fake{}, "/quiet /S", 87, "close"},
		{"always administrator", fake{elevated: true, always: true, answers: []string{"no"}}, "", 5,
			"ask This Windows account always has administrator rights|close"},

		{"uninstall", fake{old: installed("1.2"), answers: []string{"yes", "no"}}, un, 0,
			"ask Uninstall Pad?|busy Uninstalling Pad|uninstall org.example.Pad|cleanup org.example.Pad|ask Pad is uninstalled|close"},
		{"keep it", fake{old: installed("1.2"), answers: []string{"no"}}, un, 1602, "ask Uninstall Pad?|close"},
		{"silent uninstall", fake{old: installed("1.2")}, un + " --silent", 0, "uninstall org.example.Pad|cleanup org.example.Pad|close"},
		{"not installed", fake{}, un + " --silent", 1605, "close"},
		{"running", fake{old: installed("1"), running: 1, answers: []string{"yes", "yes", "no"}}, un, 0,
			"ask Uninstall Pad?|ask Pad is running|busy Uninstalling Pad|uninstall org.example.Pad|cleanup org.example.Pad|ask Pad is uninstalled|close"},
		{"running, give up", fake{old: installed("1"), running: 9, answers: []string{"yes", "no"}}, un, 1602, "ask Uninstall Pad?|ask Pad is running|close"},
		{"running, silent", fake{old: installed("1"), running: 9}, un + " --silent", 32, "close"},
		{"refused uninstall keeps the rest", fake{old: installed("1"), uninsErr: boom}, un + " --silent", 1, "uninstall org.example.Pad|close"},
		{"files gone, registry not", fake{old: installed("1"), gone: true, uninsErr: errors.Join(boom, &install.LeftoverError{Paths: []string{"x"}})}, un + " --silent", 1,
			"uninstall org.example.Pad|cleanup org.example.Pad|close"},
		{"left over", fake{old: installed("1"), uninsErr: errors.Join(&install.LeftoverError{Paths: []string{"x"}}), gone: true}, un + " --silent", 0,
			"uninstall org.example.Pad|cleanup org.example.Pad|close"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := tc.f
			f.t = t
			code := f.run(strings.Fields(tc.args)...)
			if got := strings.Join(f.log, "|"); code != tc.code || got != tc.want {
				t.Errorf("code %d, want %d\n got %s\nwant %s", code, tc.code, got, tc.want)
			}
			if silent := strings.Contains(tc.args, "S") || strings.Contains(tc.args, "--silent"); silent && code != 0 && f.stderr.Len() == 0 {
				t.Error("silent failure says nothing")
			}
			if len(f.answers) != 0 {
				t.Errorf("answers left: %q", f.answers)
			}
		})
	}
}

// TestInstallOptions: what the manifest says reaches app/install, and the
// uninstall command finds the app again.
func TestInstallOptions(t *testing.T) {
	f := &fake{t: t}
	if code := f.run("--silent"); code != 0 {
		t.Fatal(code)
	}
	o := f.opt
	if o.App.ID != "org.example.Pad" || o.App.Name != "Pad" || o.App.Version != "1.2" || o.App.Publisher != "Example" || o.Program != "Pad.exe" || o.Uninstaller != "uninstall.exe" {
		t.Errorf("%+v", o)
	}
	got, err := parseArgs(append(slices.Clone(o.UninstallArgs), "--silent"), false)
	if err != nil || got != (options{silent: true, remove: true, id: "org.example.Pad"}) {
		t.Errorf("%q: %+v, %v", o.UninstallArgs, got, err)
	}
}

func TestDowngradePage(t *testing.T) {
	p := askInstall(&setuppack.Manifest{Name: "Pad", Version: "1.0"}, installed("2.0"), "2.0", true, false)
	if p.icon != iconWarning || p.yes != "Replace" || !strings.Contains(p.text, "newer version is installed") {
		t.Errorf("%+v", p)
	}
}

// TestFailedUpdate: only an update that stopped part way asks for another
// one. A refused one changed nothing.
func TestFailedUpdate(t *testing.T) {
	for _, partial := range []bool{false, true} {
		f := &fake{t: t, old: installed("1.0"), instErr: errors.New("boom"), partial: partial}
		if code := f.run("--silent"); code != 1 {
			t.Errorf("code %d", code)
		}
		if got := f.stderr.String(); strings.Contains(got, "Start setup again") != partial || strings.Contains(got, "as it was") == partial || !strings.Contains(got, "boom") {
			t.Errorf("stopped part way %v: %q", partial, got)
		}
	}
}

// A setup program for all users needs the rights that the other refuses,
// takes no program from its command line, and starts nothing.
func TestAllUsers(t *testing.T) {
	boom := errors.New("boom")
	for _, tc := range []struct {
		name string
		f    fake
		un   bool // uninstall.exe
		env  error
		prep error
		away error
		args string
		code int
		want string
	}{
		{name: "install", f: fake{elevated: true, answers: []string{"yes", "no"}}, code: 0,
			want: "env|prepare|ask Install Pad 1.2?|busy Installing Pad|install desktop=false|ask Pad is installed|close"},
		{name: "silent", f: fake{elevated: true}, args: "--silent", want: "env|prepare|install desktop=false|close"},
		{name: "always elevated", f: fake{elevated: true, always: true}, args: "--silent", want: "env|prepare|install desktop=false|close"},
		{name: "no rights", args: "--silent", code: 5, want: "close"},
		{name: "unsafe environment", f: fake{elevated: true}, env: boom, code: 1, want: "env|close"}, // and no window
		{name: "unsafe", f: fake{elevated: true}, prep: boom, args: "--silent", code: 1, want: "env|prepare|close"},
		{name: "older", f: fake{elevated: true, old: installed("2.0")}, args: "--silent", code: 1638, want: "env|prepare|close"},
		{name: "older, asked for", f: fake{elevated: true, old: installed("2.0")}, args: "--silent --allow-downgrade", want: "env|prepare|install desktop=false|close"},
		{name: "damaged", f: fake{elevated: true, packErr: setuppack.ErrDamaged}, args: "--silent", code: 1, want: "env|prepare|close"},
		{name: "undo", f: fake{elevated: true, instErr: boom}, args: "--silent", code: 1, want: "env|prepare|install desktop=false|uninstall org.example.Pad|close"},
		{name: "desktop", f: fake{elevated: true}, args: "--silent --desktop", code: 87, want: "env|prepare|close"},
		{name: "names a program", f: fake{elevated: true}, args: "--silent --radlib-uninstall --id org.example.Other", code: 87, want: "env|prepare|close"},
		{name: "setup does not uninstall", f: fake{elevated: true}, args: "--silent --radlib-uninstall", code: 87, want: "env|prepare|close"},

		{name: "uninstall", un: true, f: fake{elevated: true, old: installed("1.2"), answers: []string{"yes", "no"}}, args: "--radlib-uninstall",
			want: "env|prepare|place|ask Uninstall Pad?|busy Uninstalling Pad|uninstall org.example.Pad|cleanup org.example.Pad|ask Pad is uninstalled|close"},
		{name: "uninstall, double-click", un: true, f: fake{elevated: true, old: installed("1.2"), answers: []string{"no"}}, code: 1602,
			want: "env|prepare|place|ask Uninstall Pad?|close"},
		{name: "uninstall elsewhere", un: true, f: fake{elevated: true, old: installed("1.2")}, away: boom, args: "--silent", code: 1, want: "env|prepare|place|close"},
		{name: "uninstall, a file held", un: true, f: fake{elevated: true, old: installed("1.2"), uninsErr: &install.LeftoverError{Paths: []string{"a"}}, answers: []string{"yes", "no"}}, code: 32,
			want: "env|prepare|place|ask Uninstall Pad?|busy Uninstalling Pad|uninstall org.example.Pad|ask Pad was not uninstalled completely|close"},
		{name: "uninstall, a file of others", un: true, f: fake{elevated: true, old: installed("1.2"), gone: true, uninsErr: &install.LeftoverError{Paths: []string{"a"}}}, args: "--silent",
			want: "env|prepare|place|uninstall org.example.Pad|cleanup org.example.Pad|close"},
		{name: "wrong argument, with a window", f: fake{elevated: true, answers: []string{"no"}}, args: "--what", code: 87, want: "env|prepare|ask Setup was started with wrong arguments|close"},
		{name: "uninstall without rights", un: true, f: fake{old: installed("1.2")}, args: "--silent", code: 5, want: "close"},
		{name: "uninstall another", un: true, f: fake{elevated: true, old: installed("1.2")}, args: "--silent --id org.example.Other", code: 87, want: "env|prepare|close"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := tc.f
			f.t = t
			f.all = &allUsers{
				resetEnv: func() error { f.add("env"); return tc.env },
				prepare:  func() error { f.add("prepare"); return tc.prep },
				inPlace:  func() error { f.add("place"); return tc.away },
			}
			if tc.un {
				f.all.id = "org.example.Pad"
			}
			code := f.run(strings.Fields(tc.args)...)
			if got := strings.Join(f.log, "|"); code != tc.code || got != tc.want {
				t.Errorf("exit code %d, want %d\n%s\nwant\n%s\n%s", code, tc.code, got, tc.want, f.stderr.String())
			}
			for _, p := range f.pages {
				if strings.Contains(p.text, "your user account") || p.check != "" || strings.HasPrefix(p.yes, "Open") {
					t.Errorf("page for one user: %+v", p)
				}
			}
			if f.opt != nil && (f.opt.UninstallArgs != nil || f.opt.DesktopShortcut) {
				t.Errorf("%+v", f.opt)
			}
		})
	}
}
