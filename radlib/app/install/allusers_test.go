package install

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"git.radon.win/radon/radgo/radlib/sys/assoc"
)

// machineFake is a Windows computer in a temporary folder.
type machineFake struct {
	pf, menu string
	elevated bool
	bad      string // a folder that a user can change
	reg      map[string]map[string]string
	types    *assoc.Types
	log      []string
	regErr   error
	locked   bool
	noAccess bool
}

func newMachineFake(t *testing.T) *machineFake {
	d := t.TempDir()
	m := &machineFake{pf: filepath.Join(d, "Program Files"), menu: filepath.Join(d, "Start Menu"), elevated: true,
		reg: map[string]map[string]string{}}
	for _, p := range []string{m.pf, m.menu} {
		if err := os.Mkdir(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	old, base := allUsersSys, uninstallBase
	t.Cleanup(func() { allUsersSys, uninstallBase = old, base })
	uninstallBase = `Uninstall\`
	allUsersSys = &allUsersHost{
		elevated: func() bool { return m.elevated },
		folders:  func() (string, string, error) { return m.pf, m.menu, nil },
		checkFolder: func(p string) error {
			if p == m.bad {
				return errors.New("a user can change it")
			}
			if fi, err := os.Lstat(p); err != nil || !fi.IsDir() {
				return errors.New("a link, or no folder")
			}
			return nil
		},
		checkMenu: func(p string) error {
			if p == m.bad {
				return errors.New("a user can change it")
			}
			return nil
		},
		lockName: func(p string) string { return filepath.Join(filepath.Dir(p), "."+filepath.Base(p)+".update-lock") },
		lock: func(p string) (func(), error) {
			if m.locked {
				return nil, errors.New("locked")
			}
			m.locked = true
			return func() { m.locked = false }, os.WriteFile(allUsersSys.lockName(p), nil, 0o600)
		},
		mkdirPrivate: func(p string) error { return os.Mkdir(p, 0o700) },
		accessList:   func(string) ([]byte, error) { return []byte("list"), nil },
		setAccessList: func(p string, list []byte) error {
			if m.noAccess || string(list) != "list" || !strings.Contains(p, allUsersPrefix+"new-") {
				return errors.New("no access list for " + p)
			}
			return nil
		},
		removeLater: func(p string) error {
			m.log = append(m.log, "later")
			return os.Remove(p)
		},
		shortcut: func(s shortcut) ([]byte, error) {
			if filepath.Dir(os.Getenv("TEMP")) != filepath.Dir(s.Target) {
				return nil, errors.New("TEMP is " + os.Getenv("TEMP"))
			}
			if _, err := os.Stat(s.Target); err != nil {
				return nil, err
			}
			return []byte("to " + s.Target + " in " + s.Dir), nil
		},
		register: func(_ context.Context, app assoc.App, t assoc.Types) error {
			m.log = append(m.log, "register "+app.Exec[0])
			m.types = &t
			return m.regErr
		},
		unregister: func(context.Context, assoc.App) error {
			m.log = append(m.log, "unregister")
			m.types = nil
			return nil
		},
		location: func(k string) (string, bool) { v, ok := m.reg[k]; return v["InstallLocation"], ok },
		setValues: func(k string, vals []regValue, empty []string) error {
			if m.reg[k] == nil {
				m.reg[k] = map[string]string{}
			}
			for _, v := range vals {
				m.reg[k][v.name] = v.str
			}
			for _, n := range empty {
				delete(m.reg[k], n)
			}
			return nil
		},
		deleteKey: func(k string) error { delete(m.reg, k); return nil },
		changed:   func() {},
	}
	return m
}

// tree lists every file below the two folders, with its content.
func (m *machineFake) tree(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	root := filepath.Dir(m.pf)
	err := filepath.WalkDir(root, func(p string, de fs.DirEntry, err error) error {
		if err != nil || p == m.pf || p == m.menu || p == root {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if de.IsDir() {
			out[rel] = "dir"
			return nil
		}
		b, err := os.ReadFile(p)
		if filepath.Base(p) == allUsersRecord {
			b = []byte("record")
		}
		out[rel] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func (m *machineFake) want(t *testing.T, want map[string]string) {
	t.Helper()
	if got := m.tree(t); !maps.Equal(got, want) {
		t.Errorf("there is\n%q\nwant\n%q", got, want)
	}
}

func machineOptions(version string, files map[string]string) *Options {
	fsys := fstest.MapFS{"app/main.exe": {Data: []byte("program " + version)}, "uninstall.exe": {Data: []byte("remove " + version)}}
	for p, s := range files {
		fsys[p] = &fstest.MapFile{Data: []byte(s)}
	}
	return &Options{App: App{ID: "org.example.Pad", Name: "Pad", Version: version, Types: assoc.Types{Schemes: []string{"pad"}}},
		Files: fsys, Program: "app/main.exe", Uninstaller: "uninstall.exe"}
}

// awayTag is in the names of what the tests' program moves away.
const awayTag = "0536ba6e"

func TestInstallAllUsers(t *testing.T) {
	m := newMachineFake(t)
	ctx := context.Background()
	inst, err := InstallAllUsers(ctx, machineOptions("1.0", map[string]string{"data/a.txt": "a1", "data/sub/b.txt": "b1"}))
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(m.pf, "Pad")
	if inst.Dir != dir || inst.Target != filepath.Join(dir, "Pad.exe") || inst.Version != "1.0" || inst.Partial {
		t.Errorf("%+v", inst)
	}
	lnk := "to " + inst.Target + ` in %USERPROFILE%`
	m.want(t, map[string]string{
		"Program Files/Pad": "dir", "Program Files/Pad/Pad.exe": "program 1.0", "Program Files/Pad/uninstall.exe": "remove 1.0",
		"Program Files/Pad/data": "dir", "Program Files/Pad/data/a.txt": "a1", "Program Files/Pad/data/sub": "dir", "Program Files/Pad/data/sub/b.txt": "b1",
		"Program Files/Pad/.radgo-setup.json": "record", "Program Files/Pad/.Pad.exe.update-lock": "", "Start Menu/Pad.lnk": lnk,
	})
	un := m.reg[`Uninstall\org.example.Pad`]
	if un["InstallLocation"] != dir || !strings.Contains(un["UninstallString"], "uninstall.exe") || !strings.HasSuffix(un["QuietUninstallString"], " --silent") || un["DisplayVersion"] != "1.0" {
		t.Errorf("%q", un)
	}

	// An update: a file less, one that differs in case, and what an elevated
	// update and a killed setup program left.
	for _, p := range []string{filepath.Join(dir, ".Pad.exe.admin-old-0123456789ab"), filepath.Join(m.pf, ".radgo-old-"+awayTag+"-0123456789ab")} {
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(dir, ".radgo-new-0123456789ab", "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	var saw *Installation
	o := machineOptions("1.1", map[string]string{"data/a.txt": "a2"})
	o.App.Types.Schemes = []string{"pad2"}
	o.Confirm = func(old *Installation) error { saw = old; return nil }
	m.log = nil
	if _, err := InstallAllUsers(ctx, o); err != nil {
		t.Fatal(err)
	}
	if saw == nil || saw.Version != "1.0" || saw.Partial {
		t.Errorf("Confirm got %+v", saw)
	}
	m.want(t, map[string]string{
		"Program Files/Pad": "dir", "Program Files/Pad/Pad.exe": "program 1.1", "Program Files/Pad/uninstall.exe": "remove 1.1",
		"Program Files/Pad/data": "dir", "Program Files/Pad/data/a.txt": "a2",
		"Program Files/Pad/.radgo-setup.json": "record", "Program Files/Pad/.Pad.exe.update-lock": "", "Start Menu/Pad.lnk": lnk,
	})
	if got := strings.Join(m.log, "|"); got != "later|later|later|unregister|register "+inst.Target {
		t.Errorf("log %q", got)
	}
	if inst, err := FindAllUsers("org.example.Pad", "Pad"); err != nil || inst == nil || inst.Version != "1.1" {
		t.Errorf("Find: %+v, %v", inst, err)
	}
	if inst, err := FindAllUsers("org.example.Pad", "Other"); err != nil || inst != nil {
		t.Errorf("Find of another name: %+v, %v", inst, err)
	}

	// Uninstall leaves what others put there, and says so.
	extra := filepath.Join(dir, "data", "mine.txt")
	if err := os.WriteFile(extra, []byte("m"), 0o600); err != nil {
		t.Fatal(err)
	}
	err = UninstallAllUsers(ctx, "org.example.Pad", "Pad", nil)
	var left *LeftoverError
	if !errors.As(err, &left) || !slices.Equal(left.Paths, []string{filepath.Join(dir, "data")}) {
		t.Errorf("Uninstall: %v", err)
	}
	m.want(t, map[string]string{"Program Files/Pad": "dir", "Program Files/Pad/data": "dir", "Program Files/Pad/data/mine.txt": "m"})
	if len(m.reg) != 0 || m.types != nil || m.locked {
		t.Errorf("left: %v %v %v", m.reg, m.types, m.locked)
	}
	if err := UninstallAllUsers(ctx, "org.example.Pad", "Pad", nil); !errors.Is(err, ErrNotInstalled) {
		// What is left is somebody else's now.
		if !errors.Is(err, ErrExists) {
			t.Errorf("again: %v", err)
		}
	}
}

func TestInstallAllUsersThenRemove(t *testing.T) {
	m := newMachineFake(t)
	if _, err := InstallAllUsers(context.Background(), machineOptions("1.0", map[string]string{"data/a.txt": "a"})); err != nil {
		t.Fatal(err)
	}
	if err := UninstallAllUsers(context.Background(), "org.example.Pad", "Pad", nil); err != nil {
		t.Fatal(err)
	}
	m.want(t, map[string]string{})
}

// What stops an install before it changes anything.
func TestInstallAllUsersRefuses(t *testing.T) {
	put := func(t *testing.T, p, s string) {
		t.Helper()
		if err := errors.Join(os.MkdirAll(filepath.Dir(p), 0o755), os.WriteFile(p, []byte(s), 0o644)); err != nil {
			t.Fatal(err)
		}
	}
	record := func(r machineRecord) string {
		r.Format = 1
		b, _ := json.Marshal(r)
		return string(b)
	}
	boom := errors.New("boom")
	for name, c := range map[string]struct {
		do     func(t *testing.T, m *machineFake, o *Options)
		is     error
		text   string
		leaves bool // the test's own things are left as they are
	}{
		"no rights":     {do: func(_ *testing.T, m *machineFake, _ *Options) { m.elevated = false }, is: ErrNotElevated},
		"Program Files": {do: func(_ *testing.T, m *machineFake, _ *Options) { m.bad = m.pf }, text: "a user can change it"},
		"Start menu":    {do: func(_ *testing.T, m *machineFake, _ *Options) { m.bad = m.menu }, text: "a user can change it"},
		"a type without a pattern": {do: func(_ *testing.T, _ *machineFake, o *Options) {
			o.App.Types.Files = []assoc.FileType{{MIME: "text/x-pad"}}
		}, text: "pattern"},
		"folder of a user": {do: func(_ *testing.T, m *machineFake, _ *Options) { m.bad = filepath.Join(m.pf, "Pad") }, text: "a user can change it"},
		"locked":           {do: func(_ *testing.T, m *machineFake, _ *Options) { m.locked = true }, text: "at work"},
		"confirm":          {do: func(_ *testing.T, _ *machineFake, o *Options) { o.Confirm = func(*Installation) error { return boom } }, is: boom},
		"desktop":          {do: func(_ *testing.T, _ *machineFake, o *Options) { o.DesktopShortcut = true }, text: "takes no"},
		"no uninstaller":   {do: func(_ *testing.T, _ *machineFake, o *Options) { o.Uninstaller = "" }, text: "needs"},
		"the record's name": {do: func(_ *testing.T, _ *machineFake, o *Options) {
			o.Files.(fstest.MapFS)[".Radgo-setup.json"] = &fstest.MapFile{}
		}, text: "are taken"},
		"another program's folder": {do: func(t *testing.T, m *machineFake, _ *Options) { put(t, filepath.Join(m.pf, "Pad", "other.exe"), "o") }, is: ErrExists, leaves: true},
		"another ID": {do: func(t *testing.T, m *machineFake, _ *Options) {
			put(t, filepath.Join(m.pf, "Pad", allUsersRecord), record(machineRecord{ID: "org.example.Other", Name: "Pad"}))
		}, is: ErrExists, leaves: true},
		"a file": {do: func(t *testing.T, m *machineFake, _ *Options) { put(t, filepath.Join(m.pf, "Pad"), "o") }, is: ErrExists, leaves: true},
		"a link": {do: func(t *testing.T, m *machineFake, _ *Options) {
			if err := os.Symlink(m.menu, filepath.Join(m.pf, "Pad")); err != nil {
				t.Skip(err)
			}
		}, is: ErrExists, leaves: true},
		"shortcut": {do: func(t *testing.T, m *machineFake, _ *Options) { put(t, filepath.Join(m.menu, "Pad.lnk"), "o") }, is: ErrExists, leaves: true},
		"another installer": {do: func(_ *testing.T, m *machineFake, _ *Options) {
			m.reg[`Uninstall\org.example.Pad`] = map[string]string{"InstallLocation": `/elsewhere`}
		}, is: ErrExists, leaves: true},
		"a path out of the record": {do: func(t *testing.T, m *machineFake, _ *Options) {
			put(t, filepath.Join(m.pf, "Pad", allUsersRecord), record(machineRecord{ID: "org.example.Pad", Name: "Pad", Files: []string{"../../x"}}))
		}, text: "not in the install folder", leaves: true},
	} {
		t.Run(name, func(t *testing.T) {
			m := newMachineFake(t)
			o := machineOptions("1.0", nil)
			c.do(t, m, o)
			var before map[string]string
			if c.leaves {
				before = m.treeLinks(t)
			}
			_, err := InstallAllUsers(context.Background(), o)
			if err == nil || c.is != nil && !errors.Is(err, c.is) || !strings.Contains(err.Error(), c.text) {
				t.Errorf("%v", err)
			}
			if after := m.treeLinks(t); !maps.Equal(before, after) {
				t.Errorf("before\n%q\nafter\n%q", before, after)
			}
			if len(m.log) != 0 {
				t.Errorf("did %q", m.log)
			}
		})
	}
}

// treeLinks is tree, but takes a link for what it is.
func (m *machineFake) treeLinks(t *testing.T) map[string]string {
	p := filepath.Join(m.pf, "Pad")
	if to, err := os.Readlink(p); err == nil {
		return map[string]string{"link": to}
	}
	return m.tree(t)
}

// badFS fails while one file is read, as a damaged zip does.
type badFS struct {
	fs.FS
	name string
}

type badFile struct{ fs.File }

func (badFile) Read([]byte) (int, error) { return 0, errors.New("checksum error") }

func (b badFS) Open(name string) (fs.File, error) {
	f, err := b.FS.Open(name)
	if err == nil && name == b.name {
		f = badFile{f}
	}
	return f, err
}

// A damaged payload changes nothing, whichever file it is in; and an
// install that fails later says so and can be finished or removed.
func TestInstallAllUsersFails(t *testing.T) {
	ctx := context.Background()
	for _, first := range []bool{true, false} {
		m := newMachineFake(t)
		if !first {
			if _, err := InstallAllUsers(ctx, machineOptions("1.0", map[string]string{"a": "1"})); err != nil {
				t.Fatal(err)
			}
		}
		before := m.tree(t)
		for _, p := range []string{"a", "app/main.exe", "uninstall.exe"} {
			o := machineOptions("1.1", map[string]string{"a": "2"})
			o.Files = badFS{o.Files, p}
			if _, err := InstallAllUsers(ctx, o); err == nil || !strings.Contains(err.Error(), "checksum") {
				t.Errorf("%s: %v", p, err)
			}
			m.want(t, before)
		}
		stopped, cancel := context.WithCancel(ctx)
		cancel()
		if _, err := InstallAllUsers(stopped, machineOptions("1.1", nil)); !errors.Is(err, context.Canceled) {
			t.Errorf("cancelled: %v", err)
		}
		m.want(t, before)
		if first {
			continue
		}
		// place goes back when the new file cannot go in.
		m.noAccess = true
		if _, err := InstallAllUsers(ctx, machineOptions("1.1", map[string]string{"a": "2"})); err == nil {
			t.Error("no error")
		}
		m.want(t, before)
		if inst, _ := FindAllUsers("org.example.Pad", "Pad"); inst == nil || !inst.Partial {
			t.Errorf("after a failure: %+v", inst)
		}
		m.noAccess = false
		m.regErr = errors.New("registry")
		if _, err := InstallAllUsers(ctx, machineOptions("1.1", map[string]string{"b": "2"})); !errors.Is(err, m.regErr) {
			t.Errorf("registry: %v", err)
		}
		m.regErr = nil
		if inst, err := InstallAllUsers(ctx, machineOptions("1.1", map[string]string{"b": "2"})); err != nil || inst.Partial {
			t.Errorf("finishing: %+v, %v", inst, err)
		}
		if err := UninstallAllUsers(ctx, "org.example.Pad", "Pad", nil); err != nil {
			t.Error(err)
		}
		m.want(t, map[string]string{})
	}
}

func TestUninstallAllUsersRefuses(t *testing.T) {
	ctx := context.Background()
	m := newMachineFake(t)
	if err := UninstallAllUsers(ctx, "org.example.Pad", "Pad", nil); !errors.Is(err, ErrNotInstalled) {
		t.Error(err)
	}
	if _, err := InstallAllUsers(ctx, machineOptions("1.0", nil)); err != nil {
		t.Fatal(err)
	}
	before := m.tree(t)
	boom := errors.New("boom")
	if err := UninstallAllUsers(ctx, "org.example.Pad", "Pad", &UninstallOptions{OnUninstall: func(context.Context) error { return boom }}); !errors.Is(err, boom) {
		t.Error(err)
	}
	if err := UninstallAllUsers(ctx, "org.example.Other", "Pad", nil); !errors.Is(err, ErrExists) {
		t.Error(err)
	}
	m.bad = filepath.Join(m.pf, "Pad")
	if err := UninstallAllUsers(ctx, "org.example.Pad", "Pad", nil); err == nil {
		t.Error("a folder that a user can change: no error")
	}
	m.elevated = false
	if err := UninstallAllUsers(ctx, "org.example.Pad", "Pad", nil); !errors.Is(err, ErrNotElevated) {
		t.Error(err)
	}
	m.want(t, before)
}

func TestAllUsersUnsupported(t *testing.T) {
	old := allUsersSys
	defer func() { allUsersSys = old }()
	allUsersSys = nil
	if _, err := InstallAllUsers(context.Background(), machineOptions("1", nil)); !errors.Is(err, ErrUnsupported) {
		t.Error(err)
	}
}

// stuck puts something at p that can be neither removed nor moved away, as
// a file that a user holds open on Windows. It returns the way back.
func stuck(t *testing.T, p string) (free func()) {
	t.Helper()
	if err := errors.Join(os.Remove(p), os.Mkdir(p, 0o755), os.WriteFile(filepath.Join(p, "x"), nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	return func() {
		if err := errors.Join(os.RemoveAll(p), os.WriteFile(p, nil, 0o600)); err != nil {
			t.Fatal(err)
		}
	}
}

// A file that somebody holds open leaves an installation that can be
// removed or repaired later, not one that blocks every other.
func TestAllUsersFileHeld(t *testing.T) {
	ctx := context.Background()
	files := map[string]string{"data/a.txt": "a", "z.txt": "z"}
	for _, then := range []string{"uninstall", "install"} {
		m := newMachineFake(t)
		if _, err := InstallAllUsers(ctx, machineOptions("1.0", files)); err != nil {
			t.Fatal(err)
		}
		held := filepath.Join(m.pf, "Pad", "data", "a.txt")
		free := stuck(t, held)
		var left *LeftoverError
		if err := UninstallAllUsers(ctx, "org.example.Pad", "Pad", nil); !errors.As(err, &left) || !slices.Equal(left.Paths, []string{held}) {
			t.Errorf("uninstall: %v", err)
		}
		if inst, err := FindAllUsers("org.example.Pad", "Pad"); err != nil || inst == nil || !inst.Partial {
			t.Errorf("after it: %+v, %v", inst, err)
		}
		if _, err := os.Stat(filepath.Join(m.pf, "Pad", "uninstall.exe")); err != nil || len(m.reg) != 1 {
			t.Errorf("no way to try again: %v, %v", err, m.reg)
		}
		free()
		if then == "install" {
			if inst, err := InstallAllUsers(ctx, machineOptions("1.1", files)); err != nil || inst.Partial {
				t.Errorf("install after it: %+v, %v", inst, err)
			}
		}
		if err := UninstallAllUsers(ctx, "org.example.Pad", "Pad", nil); err != nil {
			t.Errorf("uninstall again: %v", err)
		}
		m.want(t, map[string]string{})
		if len(m.reg) != 0 {
			t.Errorf("left: %v", m.reg)
		}
	}

	// The same for a file that only the old version has.
	m := newMachineFake(t)
	if _, err := InstallAllUsers(ctx, machineOptions("1.0", files)); err != nil {
		t.Fatal(err)
	}
	held := filepath.Join(m.pf, "Pad", "data", "a.txt")
	free := stuck(t, held)
	if inst, err := InstallAllUsers(ctx, machineOptions("1.1", nil)); err != nil || inst.Partial {
		t.Errorf("update: %+v, %v", inst, err)
	}
	if _, err := os.Stat(held); err != nil {
		t.Error(err)
	}
	free()
	if err := UninstallAllUsers(ctx, "org.example.Pad", "Pad", nil); err != nil {
		t.Error(err)
	}
	m.want(t, map[string]string{})
}

// A folder of the program that became a link, or that users can change,
// stops an install, and nothing is removed through the link.
func TestAllUsersSubfolders(t *testing.T) {
	ctx := context.Background()
	m := newMachineFake(t)
	if _, err := InstallAllUsers(ctx, machineOptions("1.0", map[string]string{"data/a.txt": "a"})); err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(m.pf, "Pad", "data")
	m.bad = data
	for _, files := range []map[string]string{nil, {"data/a.txt": "b"}} {
		before := m.tree(t)
		if _, err := InstallAllUsers(ctx, machineOptions("1.1", files)); err == nil || !strings.Contains(err.Error(), "a user can change it") {
			t.Errorf("a folder that a user can change: %v", err)
		}
		m.want(t, before)
	}
	m.bad = ""

	out := t.TempDir()
	victim := filepath.Join(out, ".x.old-0123456789ab")
	if err := errors.Join(os.WriteFile(victim, nil, 0o600), os.RemoveAll(data)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(out, data); err != nil {
		t.Skip(err)
	}
	if _, err := InstallAllUsers(ctx, machineOptions("1.1", nil)); err == nil {
		t.Error("a link in place of a folder: no error")
	}
	var left *LeftoverError // data/a.txt: what is behind the link is not it
	if err := UninstallAllUsers(ctx, "org.example.Pad", "Pad", nil); !errors.As(err, &left) || len(left.Paths) != 1 {
		t.Error(err)
	}
	if _, err := os.Stat(victim); err != nil {
		t.Error(err)
	}
}

// The uninstaller goes last whatever its name, and the record names the
// version whose program is there.
func TestAllUsersOrder(t *testing.T) {
	ctx := context.Background()
	m := newMachineFake(t)
	o := machineOptions("1.0", map[string]string{"zz.txt": "z"})
	if _, err := InstallAllUsers(ctx, o); err != nil {
		t.Fatal(err)
	}
	m.noAccess = true
	if _, err := InstallAllUsers(ctx, machineOptions("2.0", nil)); err == nil {
		t.Error("no error")
	}
	if inst, err := FindAllUsers("org.example.Pad", "Pad"); err != nil || inst.Version != "1.0" || !inst.Partial {
		t.Errorf("an update that stopped before the program: %+v, %v", inst, err)
	}
	m.noAccess = false
	allUsersSys.shortcut = func(shortcut) ([]byte, error) { return nil, errors.New("shortcut") }
	if _, err := InstallAllUsers(ctx, machineOptions("2.0", nil)); err == nil {
		t.Error("no error")
	}
	if inst, err := FindAllUsers("org.example.Pad", "Pad"); err != nil || inst.Version != "2.0" || !inst.Partial {
		t.Errorf("an update that stopped after the program: %+v, %v", inst, err)
	}
	un := filepath.Join(m.pf, "Pad", "uninstall.exe")
	allUsersSys.removeLater = func(p string) error {
		if ents, err := os.ReadDir(filepath.Join(m.pf, "Pad")); err != nil || len(ents) > 1 { // the lock's file
			t.Errorf("when the uninstaller goes there is %v, %v", ents, err)
		}
		return os.Remove(p)
	}
	if _, err := os.Stat(un); err != nil {
		t.Fatal(err)
	}
	if err := UninstallAllUsers(ctx, "org.example.Pad", "Pad", nil); err != nil {
		t.Error(err)
	}
	m.want(t, map[string]string{})
}
