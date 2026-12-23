package install

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"git.radon.win/radon/radgo/radlib/internal/winname"
)

// This file holds the Windows install's decisions as pure functions, so
// they are tested on every system.

// uninstallBase is the key, under HKEY_CURRENT_USER, that holds the
// "Installed apps" entries. A variable so Windows tests use a key of
// their own.
var uninstallBase = `Software\Microsoft\Windows\CurrentVersion\Uninstall\`

// uninstallKey is the only key Uninstall deletes for an app (SR0 I9:
// whatever the record lists).
func uninstallKey(id string) string { return uninstallBase + id }

// uninstallValueNames are every value uninstallValues may write; the
// only values Uninstall deletes.
var uninstallValueNames = []string{"DisplayName", "DisplayIcon", "InstallLocation", "UninstallString",
	"QuietUninstallString", "InstallDate", "NoModify", "NoRepair", "EstimatedSize",
	"DisplayVersion", "Publisher", "URLInfoAbout"}

// regValue is one registry value of the uninstall entry.
type regValue struct {
	name  string
	str   string
	dword uint32
	isDW  bool
}

// escapeArg quotes s by the CommandLineToArgvW rules, as
// syscall.EscapeArg does on Windows.
func escapeArg(s string) string {
	if s == "" {
		return `""`
	}
	needsBackslash, hasSpace := false, false
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '"', '\\':
			needsBackslash = true
		case ' ', '\t':
			hasSpace = true
		}
	}
	if !needsBackslash && !hasSpace {
		return s
	}
	if !needsBackslash {
		return `"` + s + `"`
	}
	var b strings.Builder
	if hasSpace {
		b.WriteByte('"')
	}
	slashes := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		default:
			slashes = 0
		case '\\':
			slashes++
		case '"':
			for ; slashes > 0; slashes-- {
				b.WriteByte('\\')
			}
			b.WriteByte('\\')
		}
		b.WriteByte(c)
	}
	if hasSpace {
		for ; slashes > 0; slashes-- {
			b.WriteByte('\\')
		}
		b.WriteByte('"')
	}
	return b.String()
}

// commandLine is the program in quotes (a program path never holds a
// quote, and the first argument is not read with the backslash rules)
// followed by the arguments, each quoted by escapeArg.
func commandLine(program string, args []string) (string, error) {
	if strings.ContainsAny(program, "\"\x00") {
		return "", fmt.Errorf("install: program path %q holds a quote or NUL", program)
	}
	parts := []string{`"` + program + `"`}
	for _, a := range args {
		if strings.IndexFunc(a, unicode.IsControl) >= 0 {
			return "", fmt.Errorf("install: uninstall argument %q holds a control character", a)
		}
		parts = append(parts, escapeArg(a))
	}
	return strings.Join(parts, " "), nil
}

// uninstallValues are the values of the "Installed apps" entry.
func uninstallValues(a *App, opt *Options, dir, target string, size int64, now time.Time) ([]regValue, error) {
	args := opt.UninstallArgs
	if args == nil {
		args = []string{UninstallArg}
	}
	if len(args) == 0 {
		return nil, errors.New("install: UninstallArgs is empty: the program could not tell an uninstall from a start")
	}
	program, quietArgs := target, args
	if opt.Uninstaller != "" {
		// The uninstaller shows a window unless it is asked not to.
		program = filepath.Join(dir, filepath.FromSlash(opt.Uninstaller))
		quietArgs = append(slices.Clone(args), "--silent")
	}
	cmd, err := commandLine(program, args)
	if err != nil {
		return nil, err
	}
	quiet, err := commandLine(program, quietArgs)
	if err != nil {
		return nil, err
	}
	vals := []regValue{
		{name: "DisplayName", str: a.Name},
		{name: "DisplayIcon", str: target + ",0"},
		{name: "InstallLocation", str: dir},
		{name: "UninstallString", str: cmd},
		{name: "QuietUninstallString", str: quiet},
		{name: "InstallDate", str: now.Format("20060102")},
		{name: "NoModify", dword: 1, isDW: true},
		{name: "NoRepair", dword: 1, isDW: true},
		{name: "EstimatedSize", dword: sizeKB(size), isDW: true},
	}
	for _, v := range []regValue{{name: "DisplayVersion", str: a.Version}, {name: "Publisher", str: a.Publisher}, {name: "URLInfoAbout", str: a.Homepage}} {
		if v.str != "" {
			vals = append(vals, v)
		}
	}
	return vals, nil
}

// emptyValues names the values that uninstallValues left out of vals. An
// earlier version may have written them.
func emptyValues(vals []regValue) []string {
	var out []string
	for _, n := range uninstallValueNames {
		if !slices.ContainsFunc(vals, func(v regValue) bool { return v.name == n }) {
			out = append(out, n)
		}
	}
	return out
}

// sizeKB is size in the unit of EstimatedSize.
func sizeKB(size int64) uint32 { return uint32(min((size+1023)/1024, 1<<32-1)) }

// checkWindowsFiles refuses, before anything is written, what in
// Options.Files Windows would not keep as written: a name it reads as
// something else, and two names it takes for one, also with exe, the
// installed program's name. program and uninstaller are Options.Program
// and Options.Uninstaller, which must name regular files in files.
func checkWindowsFiles(files fs.FS, exe, program, uninstaller string) error {
	for _, o := range []struct{ what, p string }{{"Program", program}, {"Uninstaller", uninstaller}} {
		if o.p != "" && (files == nil || !fs.ValidPath(o.p)) {
			return fmt.Errorf("install: Options.%s %q is not a file in Options.Files", o.what, o.p)
		}
	}
	if program != "" && program == uninstaller {
		return fmt.Errorf("install: Options.Uninstaller %q is the program", uninstaller)
	}
	if files == nil {
		return nil
	}
	var set winname.Set
	regular := map[string]bool{}
	err := fs.WalkDir(files, ".", func(p string, de fs.DirEntry, err error) error {
		if err != nil || p == "." {
			return err
		}
		if !de.IsDir() && !de.Type().IsRegular() {
			return nil // never written
		}
		if err := set.Add(p, de.IsDir()); err != nil {
			return err
		}
		regular[p] = !de.IsDir()
		// A file of the program's own name is the program, as when Files
		// is the folder the program runs from. Anything else there under
		// that name would be lost or replaced.
		if strings.EqualFold(p, exe) && p != program && (program != "" || p != exe || de.IsDir()) {
			return fmt.Errorf("file name %q is the installed program's", p)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("install: Options.Files: %w", err)
	}
	for _, o := range []struct{ what, p string }{{"Program", program}, {"Uninstaller", uninstaller}} {
		if o.p != "" && !regular[o.p] {
			return fmt.Errorf("install: Options.%s %q is not a regular file in Options.Files", o.what, o.p)
		}
	}
	return nil
}

// shortcut is what a Start Menu or Desktop shortcut holds.
type shortcut struct {
	Target, Args, Dir, Icon, Description, AUMID string
}

// shortcutFor is the shortcut Install writes for the installed program.
// It starts the program in the user's home folder, not the install
// folder: Windows cannot remove a folder that is a process's working
// folder, which would stop the program's own Uninstall.
func shortcutFor(a *App, home, target string) shortcut {
	return shortcut{Target: target, Dir: home, Icon: target, Description: a.Summary, AUMID: a.ID}
}

// shortcutName is the file name of the app's shortcuts.
func shortcutName(a *App) string { return a.Name + ".lnk" }

// windowsFolders lays out the Windows folders for an app: the install
// folder <UserProgramFiles>\<Name> and the Start Menu and Desktop
// shortcuts, which are the files folders.owned names.
func windowsFolders(programFiles, startMenu, desktop, name string) (*folders, error) {
	for _, p := range []string{programFiles, startMenu, desktop} {
		if p == "" || !filepath.IsAbs(p) {
			return nil, errors.New("install: the user's program, Start Menu or Desktop folder is unknown")
		}
	}
	lnk := name + ".lnk"
	return &folders{
		def:    filepath.Join(programFiles, name),
		others: []string{startMenu, desktop},
		owned:  []string{filepath.Join(startMenu, lnk), filepath.Join(desktop, lnk)},
	}, nil
}

// managedWindows reports whether src runs from a folder that an
// installer with administrator rights or the Store owns: Program Files
// or WindowsApps. Install leaves such a program alone (ErrManaged).
func managedWindows(src string, programFiles []string) bool {
	low := strings.ToLower(filepath.Clean(src))
	if strings.Contains(low, `\windowsapps\`) {
		return true
	}
	for _, p := range programFiles {
		if p == "" {
			continue
		}
		pl := strings.ToLower(filepath.Clean(p))
		if strings.HasPrefix(low, pl+`\`) {
			return true
		}
	}
	return false
}
