package settings

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/encoding/toml"
	"git.radon.win/radon/radgo/radlib/sys/dirs"
)

type win struct {
	Width  int `toml:"width"`
	Height int `toml:"height"`
}

type prefs struct {
	Theme    string         `toml:"theme"`
	FontSize int            `toml:"font-size"`
	Recent   []string       `toml:"recent"`
	Window   win            `toml:"window"`
	Extra    map[string]int `toml:"extra"`
}

func defPrefs() prefs {
	return prefs{Theme: "light", FontSize: 12, Window: win{800, 600}, Extra: map[string]int{"a": 1}}
}

func noEnv(string) string { return "" }

func open(t *testing.T, path string, o *Options) *Store[prefs] {
	t.Helper()
	if o == nil {
		o = &Options{}
	}
	o.Path = path
	if o.System == nil {
		o.System = []string{}
	}
	if o.Getenv == nil {
		o.Getenv = noEnv
	}
	s, err := Open(dirs.App{}, defPrefs(), o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func readDoc(t *testing.T, path string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	m, err := toml.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func write(t *testing.T, path, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestDefaultsAndSave(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app", "settings.toml")
	s := open(t, path, &Options{SaveDelay: -1})
	if got := s.Get(); got.Theme != "light" || got.Window.Width != 800 {
		t.Fatalf("defaults: %+v", got)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("file written before any change")
	}
	if err := s.Update(func(p *prefs) { p.FontSize = 14; p.Window.Height = 700 }); err != nil {
		t.Fatal(err)
	}
	doc := readDoc(t, path)
	if len(doc) != 2 || doc["font-size"] != int64(14) && doc["font-size"] != 14 {
		t.Fatalf("saved %v", doc)
	}
	if w := doc["window"].(map[string]any); len(w) != 1 {
		t.Fatalf("window table %v", w)
	}
	if runtime.GOOS != "windows" {
		fi, _ := os.Stat(path)
		if fi.Mode().Perm() != 0o600 {
			t.Fatalf("mode %v", fi.Mode())
		}
	}
	// Back to the default: the key leaves the file.
	if err := s.Update(func(p *prefs) { p.FontSize = 12; p.Window.Height = 600 }); err != nil {
		t.Fatal(err)
	}
	if doc := readDoc(t, path); len(doc) != 0 {
		t.Fatalf("after reset %v", doc)
	}
	s.Close()
	s2 := open(t, path, nil)
	if got := s2.Get(); got.FontSize != 12 {
		t.Fatalf("reopen %+v", got)
	}
}

func TestLayers(t *testing.T) {
	dir := t.TempDir()
	sys1 := filepath.Join(dir, "sys1.toml")
	sys2 := filepath.Join(dir, "sys2.toml")
	user := filepath.Join(dir, "user", "settings.toml")
	write(t, sys1, "theme = \"blue\"\nfont-size = 10\n")
	write(t, sys2, "font-size = 11\n[window]\nwidth = 1024\n")
	write(t, user, "theme = \"dark\"\nunknown = \"kept\"\n[extra]\nb = 2\n")
	env := map[string]string{"APP_WINDOW_HEIGHT": "900", "APP_THEME": "env"}
	s := open(t, user, &Options{System: []string{sys1, sys2}, EnvPrefix: "APP",
		Getenv: func(k string) string { return env[k] }, SaveDelay: -1})
	got := s.Get()
	want := prefs{Theme: "env", FontSize: 11, Window: win{1024, 900}, Extra: map[string]int{"a": 1, "b": 2}}
	if got.Theme != want.Theme || got.FontSize != want.FontSize || got.Window != want.Window || len(got.Extra) != 2 {
		t.Fatalf("got %+v want %+v", got, want)
	}
	// A change writes only that key; the environment's values and the
	// unknown key stay as they were in the file.
	if err := s.Update(func(p *prefs) { p.Recent = []string{"x"} }); err != nil {
		t.Fatal(err)
	}
	doc := readDoc(t, user)
	if doc["theme"] != "dark" || doc["unknown"] != "kept" || doc["window"] != nil {
		t.Fatalf("file %v", doc)
	}
	// Setting a key to the system value removes it from the user file.
	if err := s.Update(func(p *prefs) { p.FontSize = 1 }); err != nil {
		t.Fatal(err)
	}
	if err := s.Update(func(p *prefs) { p.FontSize = 11 }); err != nil {
		t.Fatal(err)
	}
	if _, ok := readDoc(t, user)["font-size"]; ok {
		t.Fatal("font-size equal to the system value still in the file")
	}
}

func TestEnvBad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.toml")
	s, err := Open(dirs.App{}, defPrefs(), &Options{Path: path, System: []string{}, EnvPrefix: "APP",
		Getenv: func(k string) string {
			if k == "APP_FONT_SIZE" {
				return "big"
			}
			return ""
		}})
	if !errors.Is(err, ErrCorrupt) || s == nil {
		t.Fatalf("err %v", err)
	}
	defer s.Close()
	if !strings.Contains(err.Error(), "$APP_FONT_SIZE") {
		t.Fatalf("err %v", err)
	}
	if s.Get().FontSize != 12 {
		t.Fatal("bad env value applied")
	}
}

func TestCorrupt(t *testing.T) {
	for _, body := range []string{"theme = \n", "font-size = \"big\"\n", strings.Repeat("#", MaxFileSize+1)} {
		path := filepath.Join(t.TempDir(), "settings.toml")
		write(t, path, body)
		s, err := Open(dirs.App{}, defPrefs(), &Options{Path: path, System: []string{}, Getenv: noEnv})
		var ce *CorruptError
		if !errors.As(err, &ce) || !errors.Is(err, ErrCorrupt) || s == nil {
			t.Fatalf("err %v", err)
		}
		if ce.Backup != path+".corrupt" {
			t.Fatalf("backup %q", ce.Backup)
		}
		if b, _ := os.ReadFile(ce.Backup); string(b) != body {
			t.Fatal("backup differs")
		}
		if s.Get().Theme != "light" {
			t.Fatal("not defaults")
		}
		s.Close()
	}
}

func TestMigrate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.toml")
	write(t, path, "colour = \"dark\"\n")
	var steps []int
	s := open(t, path, &Options{Version: 2, SaveDelay: -1, Migrate: func(doc map[string]any, from int) error {
		steps = append(steps, from)
		if from == 0 {
			doc["theme"] = doc["colour"]
			delete(doc, "colour")
		}
		return nil
	}})
	if len(steps) != 2 || steps[0] != 0 || steps[1] != 1 {
		t.Fatalf("steps %v", steps)
	}
	if s.Get().Theme != "dark" {
		t.Fatalf("%+v", s.Get())
	}
	if err := s.Update(func(p *prefs) { p.FontSize = 20 }); err != nil {
		t.Fatal(err)
	}
	doc := readDoc(t, path)
	if v, _ := toInt(doc[versionKey]); v != 2 || doc["theme"] != "dark" || doc["colour"] != nil {
		t.Fatalf("saved %v", doc)
	}

	// A failing migration counts as damage.
	path2 := filepath.Join(t.TempDir(), "settings.toml")
	write(t, path2, "x = 1\n")
	_, err := Open(dirs.App{}, defPrefs(), &Options{Path: path2, System: []string{}, Getenv: noEnv, Version: 1,
		Migrate: func(map[string]any, int) error { return errors.New("no") }})
	if !errors.Is(err, ErrCorrupt) {
		t.Fatalf("err %v", err)
	}
}

func TestNewerVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.toml")
	body := "settings-version = 5\ntheme = \"dark\"\nfuture = true\n"
	write(t, path, body)
	s, err := Open(dirs.App{}, defPrefs(), &Options{Path: path, System: []string{}, Getenv: noEnv, Version: 1, SaveDelay: -1})
	if !errors.Is(err, ErrNewerVersion) || s == nil {
		t.Fatalf("err %v", err)
	}
	defer s.Close()
	if s.Get().Theme != "dark" {
		t.Fatal("not read")
	}
	if err := s.Update(func(p *prefs) { p.FontSize = 3 }); !errors.Is(err, ErrNewerVersion) {
		t.Fatalf("update err %v", err)
	}
	if b, _ := os.ReadFile(path); string(b) != body {
		t.Fatal("newer file written")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestDebounceAndOnChange(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.toml")
	s := open(t, path, &Options{SaveDelay: time.Hour})
	var mu sync.Mutex
	var seen []int
	done := make(chan struct{}, 10)
	remove := s.OnChange(func(old, new prefs) {
		mu.Lock()
		seen = append(seen, new.FontSize)
		mu.Unlock()
		// Calling the store from a callback must not deadlock.
		_ = s.Get()
		done <- struct{}{}
	})
	for i := 13; i <= 15; i++ {
		if err := s.Update(func(p *prefs) { p.FontSize = i }); err != nil {
			t.Fatal(err)
		}
	}
	s.Update(func(p *prefs) {}) // no change, no call
	for range 3 {
		<-done
	}
	mu.Lock()
	if len(seen) != 3 || seen[0] != 13 || seen[2] != 15 {
		t.Fatalf("seen %v", seen)
	}
	mu.Unlock()
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("saved before the delay")
	}
	remove()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if v, _ := toInt(readDoc(t, path)["font-size"]); v != 15 {
		t.Fatal("Close did not save")
	}
	if err := s.Update(func(p *prefs) {}); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
}

func TestGetIsCopy(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "s.toml"), nil)
	g := s.Get()
	g.Extra["a"] = 99
	if s.Get().Extra["a"] != 1 {
		t.Fatal("Get shares a map")
	}
	s.Update(func(p *prefs) { p.Extra["z"] = 5 })
	if g.Extra["z"] != 0 {
		t.Fatal("Update changed an earlier copy")
	}
}

// Two stores on one file (two processes of a program) keep each other's
// changes.
func TestTwoStoresMerge(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.toml")
	a := open(t, path, &Options{SaveDelay: -1})
	b := open(t, path, &Options{SaveDelay: -1})
	changed := make(chan prefs, 4)
	b.OnChange(func(_, n prefs) { changed <- n })
	if err := a.Update(func(p *prefs) { p.Theme = "dark" }); err != nil {
		t.Fatal(err)
	}
	if err := b.Update(func(p *prefs) { p.FontSize = 20 }); err != nil {
		t.Fatal(err)
	}
	if got := b.Get(); got.Theme != "dark" || got.FontSize != 20 {
		t.Fatalf("b %+v", got)
	}
	doc := readDoc(t, path)
	if doc["theme"] != "dark" {
		t.Fatalf("lost a's change: %v", doc)
	}
	if err := a.Reload(); err != nil {
		t.Fatal(err)
	}
	if a.Get().FontSize != 20 {
		t.Fatal("reload")
	}
}

func TestWatch(t *testing.T) {
	if testing.Short() && runtime.GOOS != "linux" {
		t.Skip("fswatch timing")
	}
	path := filepath.Join(t.TempDir(), "settings.toml")
	errs := make(chan error, 4)
	s := open(t, path, &Options{Watch: true, OnError: func(err error) { errs <- err }})
	changed := make(chan prefs, 4)
	s.OnChange(func(_, n prefs) { changed <- n })

	write(t, path, "theme = \"dark\"\n")
	select {
	case n := <-changed:
		if n.Theme != "dark" {
			t.Fatalf("%+v", n)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no reload")
	}
	// A broken edit is reported and the values kept; the file stays.
	write(t, path, "theme = \n")
	select {
	case err := <-errs:
		if !errors.Is(err, ErrCorrupt) {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no error")
	}
	if s.Get().Theme != "dark" {
		t.Fatal("values lost")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal("file moved during an edit")
	}
}

func TestDefaultPath(t *testing.T) {
	home := t.TempDir()
	// dirs takes Unix-style paths only for a Unix goos: on Windows the
	// temporary folder is C:\..., so use the Windows variables there.
	goos, env := "linux", map[string]string{"XDG_CONFIG_HOME": filepath.Join(home, "cfg"), "XDG_CONFIG_DIRS": filepath.Join(home, "etc")}
	if runtime.GOOS == "windows" {
		goos, env = "windows", map[string]string{"AppData": filepath.Join(home, "cfg"), "ProgramData": filepath.Join(home, "etc")}
	}
	d := dirs.New(goos, func(k string) string { return env[k] }, home, nil, 1000)
	app := d.App("notes")
	write(t, filepath.Join(home, "etc", "notes", DefaultFile), "theme = \"sys\"\n")
	s, err := Open(app, defPrefs(), &Options{Getenv: noEnv, SaveDelay: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if s.Path() != filepath.Join(home, "cfg", "notes", DefaultFile) {
		t.Fatalf("path %s", s.Path())
	}
	if s.Get().Theme != "sys" {
		t.Fatal("system file not read")
	}
	if _, err := Open(dirs.App{}, defPrefs(), nil); err == nil {
		t.Fatal("no path accepted")
	}
}

func TestBadDefaults(t *testing.T) {
	if _, err := Open(dirs.App{}, 5, &Options{Path: filepath.Join(t.TempDir(), "s")}); err == nil {
		t.Fatal("int defaults accepted")
	}
}

func FuzzOpen(f *testing.F) {
	f.Add([]byte("theme = \"dark\"\n[window]\nwidth = 3\n"))
	f.Add([]byte("settings-version = 1\nrecent = [\"a\"]\n"))
	f.Add([]byte("window = 3\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		path := filepath.Join(t.TempDir(), "settings.toml")
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		s, err := Open(dirs.App{}, defPrefs(), &Options{Path: path, System: []string{}, Getenv: noEnv, Version: 1, SaveDelay: -1})
		if s == nil {
			t.Fatalf("no store: %v", err)
		}
		defer s.Close()
		uerr := s.Update(func(p *prefs) { p.FontSize++; p.Window.Width = 7 })
		if uerr != nil && !errors.Is(uerr, ErrNewerVersion) {
			t.Fatal(uerr)
		}
	})
}

// A save that finds the user's file damaged leaves it alone and keeps the
// change pending until the file can be used again.
func TestSaveLeavesDamagedFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.toml")
	s := open(t, path, &Options{SaveDelay: -1})
	const broken = "theme = \"dark\"\nfont-size = \n"
	write(t, path, broken)
	if err := s.Update(func(p *prefs) { p.FontSize = 20 }); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("update err %v", err)
	}
	if b, _ := os.ReadFile(path); string(b) != broken {
		t.Fatalf("damaged file changed: %q", b)
	}
	if _, err := os.Stat(path + ".corrupt"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("damaged file moved aside after Open")
	}
	if s.Get().FontSize != 20 {
		t.Fatal("value lost")
	}
	if err := s.Reload(); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("reload err %v", err)
	}
	write(t, path, "theme = \"dark\"\n")
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	m := readDoc(t, path)
	if m["font-size"] != int64(20) || m["theme"] != "dark" {
		t.Fatalf("%v", m)
	}
}

func TestWatchSaveLeavesDamagedFile(t *testing.T) {
	if testing.Short() && runtime.GOOS != "linux" {
		t.Skip("fswatch timing")
	}
	path := filepath.Join(t.TempDir(), "settings.toml")
	errs := make(chan error, 8)
	s := open(t, path, &Options{Watch: true, SaveDelay: -1, OnError: func(err error) { errs <- err }})
	const broken = "theme = \"dark\"\nfont-size = \n"
	write(t, path, broken)
	select {
	case err := <-errs:
		if !errors.Is(err, ErrCorrupt) {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no error for the damaged file")
	}
	if err := s.Update(func(p *prefs) { p.FontSize = 20 }); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("update err %v", err)
	}
	if b, _ := os.ReadFile(path); string(b) != broken {
		t.Fatalf("damaged file changed: %q", b)
	}
	if _, err := os.Stat(path + ".corrupt"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("damaged file moved aside")
	}
	if g := s.Get(); g.FontSize != 20 || g.Theme != "light" {
		t.Fatalf("values %+v", g)
	}
	// Once the edit is finished, the reload saves the pending change.
	write(t, path, "theme = \"dark\"\n")
	deadline := time.Now().Add(10 * time.Second)
	for {
		b, _ := os.ReadFile(path)
		if m, err := toml.Parse(b); err == nil && m["font-size"] == int64(20) && m["theme"] == "dark" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("pending change not saved: %q", b)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if g := s.Get(); g.FontSize != 20 || g.Theme != "dark" {
		t.Fatalf("values %+v", g)
	}
}

// The version key is not a setting: it does not reach a map-typed T, and
// defaults may not use it.
func TestVersionKeyReserved(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.toml")
	write(t, path, "settings-version = 1\nx = 1\n")
	o := &Options{Path: path, System: []string{}, Getenv: noEnv, Version: 1, SaveDelay: -1}
	s, err := Open(dirs.App{}, map[string]any{"x": int64(0)}, o)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if g := s.Get(); len(g) != 1 || g["x"] != int64(1) {
		t.Fatalf("%v", g)
	}
	if err := s.Update(func(m *map[string]any) { (*m)["x"] = int64(2) }); err != nil {
		t.Fatal(err)
	}
	if m := readDoc(t, path); m["settings-version"] != int64(1) || m["x"] != int64(2) {
		t.Fatalf("%v", m)
	}

	type withKey struct {
		V int `toml:"settings-version"`
	}
	if s, err := Open(dirs.App{}, withKey{}, o); err == nil || s != nil {
		t.Fatalf("defaults with the reserved key accepted: %v", err)
	}
	o.Version = 0
	s2, err := Open(dirs.App{}, withKey{}, o)
	if err != nil {
		t.Fatal("key refused without a version:", err)
	}
	s2.Close()
}

// A store in a folder it cannot write reads its file without the lock;
// saves fail.
func TestReadOnlyFolder(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("permission bits")
	}
	if os.Geteuid() == 0 {
		t.Skip("root ignores permissions")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.toml")
	write(t, path, "theme = \"dark\"\n")
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	s := open(t, path, &Options{SaveDelay: -1})
	if s.Get().Theme != "dark" {
		t.Fatal("not read")
	}
	if err := s.Reload(); err != nil {
		t.Fatal(err)
	}
	if err := s.Update(func(p *prefs) { p.FontSize = 3 }); err == nil {
		t.Fatal("save in a read-only folder succeeded")
	}
}

// A save that merges another process's change does not put the
// environment back over a key the program just set.
func TestOutsideMergeKeepsProgramOverEnv(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.toml")
	env := func(k string) string {
		if k == "T_THEME" {
			return "env"
		}
		return ""
	}
	s := open(t, path, &Options{EnvPrefix: "T", Getenv: env, SaveDelay: time.Hour})
	if s.Get().Theme != "env" {
		t.Fatal("env not applied")
	}
	if err := s.Update(func(p *prefs) { p.Theme = "mine" }); err != nil {
		t.Fatal(err)
	}
	write(t, path, "font-size = 3\n")
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	if g := s.Get(); g.Theme != "mine" || g.FontSize != 3 {
		t.Fatalf("%+v", g)
	}
}

// Pending changes dropped because the file became newer are reported.
func TestNewerDropsPendingReported(t *testing.T) {
	if testing.Short() && runtime.GOOS != "linux" {
		t.Skip("fswatch timing")
	}
	path := filepath.Join(t.TempDir(), "settings.toml")
	errs := make(chan error, 8)
	s := open(t, path, &Options{Version: 1, Watch: true, SaveDelay: time.Hour, OnError: func(err error) { errs <- err }})
	if err := s.Update(func(p *prefs) { p.FontSize = 3 }); err != nil {
		t.Fatal(err)
	}
	write(t, path, "settings-version = 2\ntheme = \"new\"\n")
	select {
	case err := <-errs:
		if !errors.Is(err, ErrNewerVersion) {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("dropped changes not reported")
	}
	if g := s.Get(); g.Theme != "new" || g.FontSize != 12 {
		t.Fatalf("%+v", g)
	}
}

// A map entry with nothing to write for it, as an empty struct or one
// whose fields are all left out, is kept by its key alone.
func TestEmptyMapEntry(t *testing.T) {
	type server struct {
		Host string `toml:"host,omitempty"`
	}
	type prefs struct {
		Seen    map[string]struct{} `toml:"seen"`
		Servers map[string]server   `toml:"servers"`
	}
	for name, c := range map[string]struct {
		file string
		edit func(*prefs)
		want prefs
	}{
		"set": {"", func(p *prefs) { p.Seen = map[string]struct{}{"tip": {}} },
			prefs{Seen: map[string]struct{}{"tip": {}}}},
		"new entry": {"[servers.a]\nhost = \"h\"\n", func(p *prefs) { p.Servers["b"] = server{} },
			prefs{Servers: map[string]server{"a": {Host: "h"}, "b": {}}}},
		"emptied entry": {"[servers.a]\nhost = \"h\"\n", func(p *prefs) { p.Servers["a"] = server{} },
			prefs{Servers: map[string]server{"a": {}}}},
		"unknown key kept": {"[servers.a]\nhost = \"h\"\nport = 1\n", func(p *prefs) { p.Servers["a"] = server{} },
			prefs{Servers: map[string]server{"a": {}}}},
		"removed entry": {"[servers.a]\n[servers.b]\n", func(p *prefs) { delete(p.Servers, "a") },
			prefs{Servers: map[string]server{"b": {}}}},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "settings.toml")
			write(t, path, c.file)
			o := &Options{Path: path, System: []string{}, SaveDelay: -1}
			s, err := Open(dirs.App{}, prefs{}, o)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.Update(c.edit); err != nil {
				t.Fatal(err)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			s, err = Open(dirs.App{}, prefs{}, o)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			b, _ := os.ReadFile(path)
			if got := s.Get(); !reflect.DeepEqual(got, c.want) {
				t.Errorf("got %+v, want %+v, file:\n%s", got, c.want, b)
			}
			if strings.Contains(c.file, "port") && !strings.Contains(string(b), "port = 1") {
				t.Errorf("an unknown key was lost:\n%s", b)
			}
		})
	}
}
