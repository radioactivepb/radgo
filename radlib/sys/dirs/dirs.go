// Package dirs finds the standard places for an application's files and the
// user's own folders.
//
// The standard library has os.UserHomeDir, os.UserConfigDir and
// os.UserCacheDir. This package adds the rest of the XDG Base Directory
// specification (data, state, runtime directories, the search paths in
// XDG_CONFIG_DIRS and XDG_DATA_DIRS), the user's Desktop, Documents,
// Downloads and other folders (xdg-user-dirs), the macOS and Windows
// equivalents, and helpers that put an application's name on the end and
// search the lists.
//
//	d := dirs.Default()
//	app := d.App("myapp")
//	cfg := app.ConfigFile("settings.toml") // ~/.config/myapp/settings.toml
//	path, ok := app.FindConfig("settings.toml") // user's first, then /etc/xdg/myapp
//	downloads := d.User(dirs.Downloads)
//
// # Rules
//
// On Linux and the other Unixes the specification's rules apply: an
// environment variable that is empty or not an absolute path is ignored, the
// defaults are ~/.config, ~/.local/share, ~/.local/state and ~/.cache, and
// the search lists default to /etc/xdg and /usr/local/share:/usr/share.
//
// On macOS the XDG variables are ignored, as os.UserConfigDir does, and the
// folders under ~/Library are used: Application Support for configuration,
// data and state, Caches for caches, Logs for logs. On Windows, %AppData%
// holds configuration and data, %LocalAppData% state and caches, and
// Default asks the shell for the user folders (SHGetKnownFolderPath); a
// Dirs made with New takes them to be under the home directory.
//
// Apart from Compare, nothing here touches the disk except reading
// user-dirs.dirs; directories are not created. Use Ensure (permissions 0700, as the specification asks)
// when an application needs one to exist.
//
// # Comparing paths
//
// Compare tells whether two paths name one folder, or one lies inside the
// other, as the file system sees them: links followed, letter case judged
// by the disk, and also for paths that do not exist yet.
//
//	r, err := dirs.Compare(chosen, app.DataDir())
//	if err == nil && r != dirs.Apart {
//		// The user picked the data folder, a folder in it or one holding it.
//	}
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"), except Compare and Relation, which are
// experimental.
package dirs

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Dirs answers questions about directories for one environment. The zero
// value is not usable; use Default or New.
type Dirs struct {
	goos   string
	getenv func(string) string
	home   string
	read   func(path string) ([]byte, error)
	uid    int
	known  func(Folder) string // Windows shell known folders, or nil
}

// Default describes the running process: its operating system, environment
// and home directory. On Windows it also asks the shell where the user's
// folders are (see User).
func Default() *Dirs {
	home, _ := os.UserHomeDir()
	d := New(runtime.GOOS, os.Getenv, home, os.ReadFile, os.Getuid())
	d.known = knownFolder
	return d
}

// New describes a chosen environment, for tests and for programs that act on
// behalf of another user. goos is a runtime.GOOS value; getenv looks up
// environment variables; read reads user-dirs.dirs (it may be nil, meaning
// no such file).
func New(goos string, getenv func(string) string, home string, read func(string) ([]byte, error), uid int) *Dirs {
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	if read == nil {
		read = func(string) ([]byte, error) { return nil, os.ErrNotExist }
	}
	d := &Dirs{goos: goos, getenv: getenv, home: home, read: read, uid: uid}
	if !d.isAbs(home) {
		// A relative $HOME (HOME=. in a service unit, say) would put every
		// default under the working directory; treat it as no home.
		d.home = ""
	}
	return d
}

// Home returns the home directory, or "" if it is unknown or not an
// absolute path.
func (d *Dirs) Home() string { return d.home }

// abs returns the variable's value if it is an absolute path, else "".
func (d *Dirs) abs(name string) string {
	v := d.getenv(name)
	if v == "" || !d.isAbs(v) {
		return ""
	}
	return filepath.Clean(v)
}

func (d *Dirs) isAbs(p string) bool {
	if d.goos == "windows" {
		return len(p) >= 3 && p[1] == ':' && (p[2] == '\\' || p[2] == '/') || strings.HasPrefix(p, `\\`)
	}
	return strings.HasPrefix(p, "/")
}

func (d *Dirs) join(parts ...string) string {
	if d.goos == "windows" {
		return strings.ReplaceAll(filepath.Join(parts...), "/", `\`)
	}
	return filepath.Join(parts...)
}

func (d *Dirs) unix() bool { return d.goos != "darwin" && d.goos != "windows" && d.goos != "plan9" }

func (d *Dirs) xdg(env string, def ...string) string {
	if d.unix() {
		if v := d.abs(env); v != "" {
			return v
		}
	}
	if d.home == "" {
		return ""
	}
	return d.join(append([]string{d.home}, def...)...)
}

// ConfigHome is where the user's configuration files go.
func (d *Dirs) ConfigHome() string {
	switch d.goos {
	case "darwin":
		return d.xdg("", "Library", "Application Support")
	case "windows":
		return d.winDir("AppData", "AppData", "Roaming")
	}
	return d.xdg("XDG_CONFIG_HOME", ".config")
}

// DataHome is where the user's application data goes.
func (d *Dirs) DataHome() string {
	switch d.goos {
	case "darwin":
		return d.xdg("", "Library", "Application Support")
	case "windows":
		return d.winDir("AppData", "AppData", "Roaming")
	}
	return d.xdg("XDG_DATA_HOME", ".local", "share")
}

// StateHome is where state that should persist but is not worth backing up
// goes (logs, history, undo files).
func (d *Dirs) StateHome() string {
	switch d.goos {
	case "darwin":
		return d.xdg("", "Library", "Application Support")
	case "windows":
		return d.winDir("LocalAppData", "AppData", "Local")
	}
	return d.xdg("XDG_STATE_HOME", ".local", "state")
}

// CacheHome is where non-essential cached data goes.
func (d *Dirs) CacheHome() string {
	switch d.goos {
	case "darwin":
		return d.xdg("", "Library", "Caches")
	case "windows":
		return d.winDir("LocalAppData", "AppData", "Local")
	}
	return d.xdg("XDG_CACHE_HOME", ".cache")
}

// LogHome is where log files go: ~/Library/Logs on macOS, the state
// directory elsewhere.
func (d *Dirs) LogHome() string {
	if d.goos == "darwin" {
		return d.xdg("", "Library", "Logs")
	}
	return d.StateHome()
}

// BinHome is where the user's own executables go (~/.local/bin).
func (d *Dirs) BinHome() string {
	if d.home == "" {
		return ""
	}
	if d.goos == "windows" {
		return d.winDir("LocalAppData", "AppData", "Local")
	}
	return d.join(d.home, ".local", "bin")
}

func (d *Dirs) winDir(env string, def ...string) string {
	if v := d.abs(env); v != "" {
		return v
	}
	if d.home == "" {
		return ""
	}
	return d.join(append([]string{d.home}, def...)...)
}

// RuntimeDir is where sockets and other short-lived files go: XDG_RUNTIME_DIR
// on Unix. ok is false when there is none; the specification suggests then
// falling back to a private directory in the temporary directory, which is
// what TempRuntimeDir names.
func (d *Dirs) RuntimeDir() (dir string, ok bool) {
	if d.unix() {
		if v := d.abs("XDG_RUNTIME_DIR"); v != "" {
			return v, true
		}
	}
	return "", false
}

// ConfigDirs is the list of directories searched for configuration after
// ConfigHome, most important first.
func (d *Dirs) ConfigDirs() []string {
	switch d.goos {
	case "darwin":
		return []string{"/Library/Application Support"}
	case "windows":
		if v := d.abs("ProgramData"); v != "" {
			return []string{v}
		}
		return nil
	}
	return d.list("XDG_CONFIG_DIRS", "/etc/xdg")
}

// DataDirs is the list of directories searched for data after DataHome, most
// important first.
func (d *Dirs) DataDirs() []string {
	switch d.goos {
	case "darwin":
		return []string{"/Library/Application Support"}
	case "windows":
		if v := d.abs("ProgramData"); v != "" {
			return []string{v}
		}
		return nil
	}
	return d.list("XDG_DATA_DIRS", "/usr/local/share", "/usr/share")
}

func (d *Dirs) list(env string, def ...string) []string {
	if v := d.getenv(env); v != "" {
		var out []string
		for _, p := range strings.Split(v, ":") {
			if d.isAbs(p) {
				out = append(out, filepath.Clean(p))
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	return def
}

// TempRuntimeDir returns the fallback for a missing runtime directory: a
// directory named for the user in the system's temporary directory. The
// caller must create it with mode 0700 and check that it is owned by the
// user: EnsurePrivate does both. On Windows it is in the user's own
// temporary directory (%TMP%, %TEMP%, or AppData\Local\Temp), or "" if
// that is unknown. Old releases of radlib-go (0.4 and earlier)
// used \tmp\runtime-<uid> there, so a program built with an older version
// and one built with a newer one use different directories: during an
// upgrade the two don't see each other's sockets or locks. On Windows
// EnsurePrivate checks nothing, so the directory is as private as the one
// TMP names; one in StateHome is private to the user.
func (d *Dirs) TempRuntimeDir(app string) string {
	var tmp string
	if d.goos == "windows" {
		// Not \tmp: that is a folder at the root of the current drive,
		// which other users can create first and EnsurePrivate does not
		// check on Windows.
		if tmp = d.abs("TMP"); tmp == "" {
			tmp = d.abs("TEMP")
		}
		if tmp == "" {
			if local := d.winDir("LocalAppData", "AppData", "Local"); local != "" {
				tmp = d.join(local, "Temp")
			}
		}
		if tmp == "" {
			return ""
		}
	} else if tmp = d.getenv("TMPDIR"); tmp == "" || !d.isAbs(tmp) {
		tmp = "/tmp"
	}
	return d.join(tmp, "runtime-"+itoa(d.uid), app)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	neg := n < 0
	if neg {
		n = -n
	}
	for ; n > 0; n /= 10 {
		i--
		b[i] = byte('0' + n%10)
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

// EnsurePrivate creates dir and its parents with mode 0700, like Ensure,
// and then checks that it really is private: on Unix dir must be a
// directory (not a symbolic link) owned by this user with no access for
// anyone else, and every directory above it must belong to this user or
// root and not be writable by others unless it is sticky.
//
// Use it for anything under a shared temporary directory, such as
// TempRuntimeDir. There the name is predictable, so another local user can
// create it first; Ensure would then hand back a directory that user
// controls, and a socket or lock file made in it could be read, replaced
// or pointed at one of your own files.
func EnsurePrivate(dir string) (string, error) {
	if _, err := Ensure(dir); err != nil {
		return "", err
	}
	if err := checkPrivate(dir); err != nil {
		return "", err
	}
	return dir, nil
}

// Ensure creates dir and its parents with mode 0700 and returns it. It
// does not check a directory that already exists; see EnsurePrivate.
func Ensure(dir string) (string, error) {
	if dir == "" {
		return "", os.ErrInvalid
	}
	return dir, os.MkdirAll(dir, 0o700)
}
