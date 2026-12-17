package dirs

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestLinux(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("computes another OS's slash-separated paths with filepath, which uses backslashes on Windows")
	}
	d := New("linux", env(nil), "/home/ada", nil, 1000)
	for name, got := range map[string]string{
		"config": d.ConfigHome(), "data": d.DataHome(), "state": d.StateHome(),
		"cache": d.CacheHome(), "log": d.LogHome(), "bin": d.BinHome(),
	} {
		want := map[string]string{
			"config": "/home/ada/.config", "data": "/home/ada/.local/share", "state": "/home/ada/.local/state",
			"cache": "/home/ada/.cache", "log": "/home/ada/.local/state", "bin": "/home/ada/.local/bin",
		}[name]
		if got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	if !reflect.DeepEqual(d.ConfigDirs(), []string{"/etc/xdg"}) ||
		!reflect.DeepEqual(d.DataDirs(), []string{"/usr/local/share", "/usr/share"}) {
		t.Errorf("default lists: %v %v", d.ConfigDirs(), d.DataDirs())
	}
	if _, ok := d.RuntimeDir(); ok {
		t.Error("runtime dir without XDG_RUNTIME_DIR")
	}
	if got := d.App("tool").RuntimeDir(); got != "/tmp/runtime-1000/tool" {
		t.Errorf("fallback runtime dir %q", got)
	}

	d = New("linux", env(map[string]string{
		"XDG_CONFIG_HOME": "/cfg/", "XDG_DATA_HOME": "relative/path", "XDG_STATE_HOME": "",
		"XDG_CACHE_HOME": "/c/../cache", "XDG_RUNTIME_DIR": "/run/user/1000",
		"XDG_CONFIG_DIRS": "/etc/a:rel:/etc/b::", "XDG_DATA_DIRS": "rel:also/rel",
		"TMPDIR": "/var/tmp",
	}), "/home/ada", nil, 7)
	if d.ConfigHome() != "/cfg" || d.DataHome() != "/home/ada/.local/share" ||
		d.StateHome() != "/home/ada/.local/state" || d.CacheHome() != "/cache" {
		t.Errorf("env: %q %q %q %q", d.ConfigHome(), d.DataHome(), d.StateHome(), d.CacheHome())
	}
	if r, ok := d.RuntimeDir(); !ok || r != "/run/user/1000" {
		t.Errorf("runtime: %q %v", r, ok)
	}
	if !reflect.DeepEqual(d.ConfigDirs(), []string{"/etc/a", "/etc/b"}) {
		t.Errorf("config dirs: %v", d.ConfigDirs())
	}
	if !reflect.DeepEqual(d.DataDirs(), []string{"/usr/local/share", "/usr/share"}) {
		t.Errorf("all-relative data dirs must fall back: %v", d.DataDirs())
	}
	if got := d.App("x").RuntimeDir(); got != "/run/user/1000/x" {
		t.Errorf("app runtime: %q", got)
	}
}

func TestDarwinIgnoresXDG(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("computes another OS's slash-separated paths with filepath, which uses backslashes on Windows")
	}
	d := New("darwin", env(map[string]string{"XDG_CONFIG_HOME": "/should/not/be/used"}), "/Users/ada", nil, 501)
	if d.ConfigHome() != "/Users/ada/Library/Application Support" || d.CacheHome() != "/Users/ada/Library/Caches" ||
		d.LogHome() != "/Users/ada/Library/Logs" || d.StateHome() != "/Users/ada/Library/Application Support" {
		t.Errorf("%q %q %q", d.ConfigHome(), d.CacheHome(), d.LogHome())
	}
	if got := d.App("com.example.Tool").ConfigFile("a.plist"); got != "/Users/ada/Library/Application Support/com.example.Tool/a.plist" {
		t.Errorf("app config file: %q", got)
	}
	if got, want := d.User(Videos), "/Users/ada/Movies"; got != want {
		t.Errorf("videos %q", got)
	}
	if d.User(Templates) != "" {
		t.Error("macOS has no Templates folder")
	}
	if _, ok := d.RuntimeDir(); ok {
		t.Error("macOS has no runtime dir")
	}
	if !reflect.DeepEqual(d.DataDirs(), []string{"/Library/Application Support"}) {
		t.Errorf("%v", d.DataDirs())
	}
}

func TestWindows(t *testing.T) {
	d := New("windows", env(map[string]string{
		"AppData": `C:\Users\Ada\AppData\Roaming`, "LocalAppData": `C:\Users\Ada\AppData\Local`,
		"ProgramData": `C:\ProgramData`,
	}), `C:\Users\Ada`, nil, 0)
	if d.ConfigHome() != `C:\Users\Ada\AppData\Roaming` || d.CacheHome() != `C:\Users\Ada\AppData\Local` {
		t.Errorf("%q %q", d.ConfigHome(), d.CacheHome())
	}
	if got := d.App("Tool").DataFile("x.db"); got != `C:\Users\Ada\AppData\Roaming\Tool\x.db` {
		t.Errorf("%q", got)
	}
	if got := d.User(Documents); got != `C:\Users\Ada\Documents` {
		t.Errorf("%q", got)
	}
	if !reflect.DeepEqual(d.ConfigDirs(), []string{`C:\ProgramData`}) {
		t.Errorf("%v", d.ConfigDirs())
	}
	// Without the variables the defaults under the home directory are used.
	d = New("windows", env(nil), `C:\Users\Ada`, nil, 0)
	if d.ConfigHome() != `C:\Users\Ada\AppData\Roaming` {
		t.Errorf("%q", d.ConfigHome())
	}
	// The runtime fallback is in the user's own temporary directory, not
	// in \tmp at the root of whatever drive is current.
	if got := d.App("Tool").RuntimeDir(); got != `C:\Users\Ada\AppData\Local\Temp\runtime-0\Tool` {
		t.Errorf("runtime dir %q", got)
	}
	d = New("windows", env(map[string]string{"TEMP": `D:\Temp`, "TMPDIR": `C:\tmp`}), `C:\Users\Ada`, nil, 0)
	if got := d.TempRuntimeDir("Tool"); got != `D:\Temp\runtime-0\Tool` {
		t.Errorf("TempRuntimeDir %q", got)
	}
	if got := New("windows", env(nil), "", nil, 0).TempRuntimeDir("Tool"); got != "" {
		t.Errorf("TempRuntimeDir without home or variables %q", got)
	}
}

func TestNoHome(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("computes another OS's slash-separated paths with filepath, which uses backslashes on Windows")
	}
	d := New("linux", env(nil), "", nil, 0)
	if d.ConfigHome() != "" || d.App("x").ConfigFile("y") != "" || d.User(Documents) != "" {
		t.Error("paths invented without a home directory")
	}
	if len(d.App("x").ConfigPaths("y")) != 1 { // only /etc/xdg/x/y
		t.Errorf("%v", d.App("x").ConfigPaths("y"))
	}
	d = New("linux", env(map[string]string{"XDG_CONFIG_HOME": "/c"}), "", nil, 0)
	if d.ConfigHome() != "/c" {
		t.Error("XDG variable ignored without a home")
	}
	// A relative home is no home: the defaults would land under the
	// working directory.
	for _, c := range []struct{ goos, home string }{{"linux", "."}, {"linux", "home/ada"}, {"darwin", "Users/ada"}, {"windows", `Users\Ada`}, {"windows", `C:Ada`}} {
		d = New(c.goos, env(nil), c.home, nil, 0)
		if d.Home() != "" || d.ConfigHome() != "" || d.CacheHome() != "" || d.BinHome() != "" || d.User(Documents) != "" || d.App("x").DataFile("y") != "" {
			t.Errorf("%s home %q: config %q cache %q bin %q documents %q", c.goos, c.home, d.ConfigHome(), d.CacheHome(), d.BinHome(), d.User(Documents))
		}
	}
}

func TestUserDirs(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("computes another OS's slash-separated paths with filepath, which uses backslashes on Windows")
	}
	file := `# This file is written by xdg-user-dirs-update
XDG_DESKTOP_DIR="$HOME/Skrivbord"
XDG_DOWNLOAD_DIR="${HOME}/Hämtningar"   # comment
XDG_TEMPLATES_DIR="$HOME"
XDG_PUBLICSHARE_DIR="/srv/public"
XDG_DOCUMENTS_DIR="$HOME/Dok \"quoted\""
XDG_MUSIC_DIR="$HOMEX/Music"
XDG_PICTURES_DIR="relative/Pictures"
XDG_VIDEOS_DIR='$HOME/Videos'
XDG_VIDEOS_DIR="$HOME/Filmer
  XDG_FOO_DIR="/ignored"
BOGUS_DIR="/x"
XDG_DESKTOP_DIR="$HOME/Later/../Skrivbord2"
`
	files := map[string][]byte{"/home/ada/.config/user-dirs.dirs": []byte(file)}
	d := New("linux", env(nil), "/home/ada", func(p string) ([]byte, error) {
		if b, ok := files[p]; ok {
			return b, nil
		}
		return nil, os.ErrNotExist
	}, 1)
	for f, want := range map[Folder]string{
		Desktop:   "/home/ada/Skrivbord2", // later lines override
		Downloads: "/home/ada/Hämtningar",
		Templates: "/home/ada", // disabled: the home directory
		Public:    "/srv/public",
		Documents: `/home/ada/Dok "quoted"`,
		Music:     "/home/ada", // $HOMEX is another variable
		Pictures:  "/home/ada", // relative: ignored
		Videos:    "/home/ada", // single quotes and the unterminated string: ignored
	} {
		if got := d.User(f); got != want {
			t.Errorf("%s = %q, want %q", f, got, want)
		}
	}
	// No file: every folder is the home directory except the desktop.
	d = New("linux", env(nil), "/home/ada", nil, 1)
	if d.User(Desktop) != "/home/ada/Desktop" || d.User(Music) != "/home/ada" {
		t.Errorf("defaults: %q %q", d.User(Desktop), d.User(Music))
	}
}

func TestFindAndEnsure(t *testing.T) {
	root := t.TempDir()
	home, etc := filepath.Join(root, "home"), filepath.Join(root, "etc")
	// This test touches the real file system, so it uses the host's own
	// rules: a Windows temporary path is not absolute to the Linux rules
	// and its drive colon would split XDG_CONFIG_DIRS.
	userConfig := filepath.Join(home, ".config", "tool", "c.toml")
	d := New("linux", env(map[string]string{"XDG_CONFIG_DIRS": etc}), home, nil, 1)
	if runtime.GOOS == "windows" {
		userConfig = filepath.Join(home, "AppData", "Roaming", "tool", "c.toml")
		d = New("windows", env(map[string]string{"ProgramData": etc}), home, nil, 1)
	}
	app := d.App("tool")
	if _, ok := app.FindConfig("c.toml"); ok {
		t.Error("found a file that does not exist")
	}
	os.MkdirAll(filepath.Join(etc, "tool"), 0o755)
	os.WriteFile(filepath.Join(etc, "tool", "c.toml"), nil, 0o644)
	if p, ok := app.FindConfig("c.toml"); !ok || p != filepath.Join(etc, "tool", "c.toml") {
		t.Errorf("system file: %q %v", p, ok)
	}
	if dir, err := Ensure(app.ConfigDir()); err != nil {
		t.Fatal(err)
	} else {
		os.WriteFile(filepath.Join(dir, "c.toml"), nil, 0o644)
		if st, _ := os.Stat(dir); runtime.GOOS != "windows" && st.Mode().Perm() != 0o700 {
			t.Errorf("mode %v", st.Mode().Perm())
		}
	}
	if p, ok := app.FindConfig("c.toml"); !ok || p != userConfig {
		t.Errorf("user file takes precedence: %q %v", p, ok)
	}
	if got := app.ConfigPaths("c.toml"); len(got) != 2 || got[0] != userConfig {
		t.Errorf("%v", got)
	}
	if _, err := Ensure(""); err == nil {
		t.Error("Ensure of an empty path succeeded")
	}
}

func TestDefault(t *testing.T) {
	d := Default()
	if home, err := os.UserHomeDir(); err == nil && d.Home() != home {
		t.Errorf("home %q, want %q", d.Home(), home)
	}
	// The standard library agrees on the directories it knows.
	if c, err := os.UserConfigDir(); err == nil && d.ConfigHome() != c {
		t.Errorf("config %q, os says %q", d.ConfigHome(), c)
	}
	if c, err := os.UserCacheDir(); err == nil && d.CacheHome() != c {
		t.Errorf("cache %q, os says %q", d.CacheHome(), c)
	}
}

func FuzzUserDirs(f *testing.F) {
	f.Add("XDG_DESKTOP_DIR=\"$HOME/Desktop\"\nXDG_MUSIC_DIR=\"/m\"")
	f.Add("XDG_A_DIR=\"\\\"\\\\$\"")
	f.Fuzz(func(t *testing.T, s string) {
		for f, p := range parseUserDirs(s, "/home/u") {
			if p == "" || p[0] != '/' || strings.Contains(p, "//") || strings.Contains(p, "/../") || f == "" {
				t.Fatalf("%q = %q", f, p)
			}
		}
	})
}

func TestItoa(t *testing.T) {
	for _, n := range []int{0, 7, 1000, -5, 1 << 30} {
		if itoa(n) != fmt.Sprint(n) {
			t.Errorf("itoa(%d) = %q", n, itoa(n))
		}
	}
}

func TestEnsurePrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("ownership checks are Unix only")
	}
	base := t.TempDir()
	// t.TempDir may sit under a group-writable build directory; make our
	// own tree whose ancestors we control.
	good := filepath.Join(base, "a", "b")
	if _, err := EnsurePrivate(good); err != nil {
		if strings.Contains(err.Error(), "writable by other users") || strings.Contains(err.Error(), "another user") {
			t.Skipf("temporary directory has unusual ancestors: %v", err)
		}
		t.Fatal(err)
	}
	open := filepath.Join(base, "open")
	if err := os.Mkdir(open, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := EnsurePrivate(open); err == nil {
		t.Fatal("a directory other users can enter passed")
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(good, link); err != nil {
		t.Fatal(err)
	}
	if _, err := EnsurePrivate(link); err == nil {
		t.Fatal("a symbolic link passed")
	}
	shared := filepath.Join(base, "shared")
	os.Mkdir(shared, 0o777)
	os.Chmod(shared, 0o777)
	if _, err := EnsurePrivate(filepath.Join(shared, "x")); err == nil {
		t.Fatal("a directory under a world-writable, non-sticky parent passed")
	}
	os.Chmod(shared, 0o777|os.ModeSticky)
	if _, err := EnsurePrivate(filepath.Join(shared, "x")); err != nil {
		t.Fatalf("under a sticky parent: %v", err)
	}
}

func TestWindowsKnownFolders(t *testing.T) {
	// Documents moved by OneDrive's folder backup: the shell's answer wins
	// over the name under the home directory.
	d := New("windows", env(nil), `C:\Users\Ada`, nil, 0)
	d.known = func(f Folder) string {
		switch f {
		case Documents:
			return `C:\Users\Ada\OneDrive\Documents`
		case Templates:
			return `C:\Users\Ada\AppData\Roaming\Microsoft\Windows\Templates`
		}
		return ""
	}
	for f, want := range map[Folder]string{
		Documents: `C:\Users\Ada\OneDrive\Documents`,
		Music:     `C:\Users\Ada\Music`, // no answer: the default
		Templates: "",                   // still not one of Windows' folders here
	} {
		if got := d.User(f); got != want {
			t.Errorf("User(%s) = %q, want %q", f, got, want)
		}
	}
}

// TestAppID checks that AppID takes the reverse domain name on macOS and
// the short name elsewhere, falling back to whichever is given.
func TestAppID(t *testing.T) {
	for _, c := range []struct {
		goos, rdns, short, want string
	}{
		{"darwin", "com.example.Tool", "tool", "com.example.Tool"},
		{"linux", "com.example.Tool", "tool", "tool"},
		{"windows", "com.example.Tool", "tool", "tool"},
		{"freebsd", "com.example.Tool", "tool", "tool"},
		{"darwin", "", "tool", "tool"},
		{"linux", "com.example.Tool", "", "com.example.Tool"},
		{"linux", "", "", ""},
	} {
		d := New(c.goos, env(nil), "/home/ada", nil, 1000)
		got, want := d.AppID(c.rdns, c.short).DataDir(), d.App(c.want).DataDir()
		if got != want {
			t.Errorf("%s AppID(%q, %q).DataDir() = %q, want %q", c.goos, c.rdns, c.short, got, want)
		}
		if c.want == "" && got != "" {
			t.Errorf("%s: no name gave %q", c.goos, got)
		}
	}
}
