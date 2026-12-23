package dirs

import "os"

// App names an application's directories: the standard ones with the
// application's name added.
type App struct {
	d    *Dirs
	name string
}

// App returns the directories of the named application. On macOS a reverse
// domain name ("com.example.Tool") is the convention; elsewhere a short
// lower-case name. AppID picks between the two, so a cross-platform
// program need not check the OS itself.
//
// The directories are only named, not created: call Ensure (or
// EnsurePrivate, for RuntimeDir) on one before writing in it.
func (d *Dirs) App(name string) App { return App{d, name} }

// AppID returns the directories of an application known by both
// conventions App describes: reverseDNS ("com.example.Tool") on macOS,
// short ("tool") on every other system. If the chosen name is empty the
// other is used, so a program with only one name still gets a
// directory. If both are empty, every directory of the App is "", as
// for App("").
//
//	app := dirs.Default().AppID("com.example.Tool", "tool")
//	dir, err := dirs.Ensure(app.DataDir())
func (d *Dirs) AppID(reverseDNS, short string) App {
	name := short
	if d.goos == "darwin" {
		name = reverseDNS
	}
	if name == "" {
		name = reverseDNS + short
	}
	return d.App(name)
}

func (a App) sub(base string) string {
	if base == "" || a.name == "" {
		return ""
	}
	return a.d.join(base, a.name)
}

// ConfigDir is the application's own configuration directory.
func (a App) ConfigDir() string { return a.sub(a.d.ConfigHome()) }

// DataDir is the application's own data directory.
func (a App) DataDir() string { return a.sub(a.d.DataHome()) }

// StateDir is the application's own state directory.
func (a App) StateDir() string { return a.sub(a.d.StateHome()) }

// CacheDir is the application's own cache directory.
func (a App) CacheDir() string { return a.sub(a.d.CacheHome()) }

// LogDir is the application's own log directory.
func (a App) LogDir() string { return a.sub(a.d.LogHome()) }

// RuntimeDir is the application's runtime directory: inside XDG_RUNTIME_DIR
// when there is one, else the fallback in the temporary directory. Create
// it with EnsurePrivate, which on Unix refuses a fallback another user made
// first. On Windows nothing checks it: see TempRuntimeDir.
func (a App) RuntimeDir() string {
	if r, ok := a.d.RuntimeDir(); ok {
		return a.sub(r)
	}
	return a.d.TempRuntimeDir(a.name)
}

// ConfigFile is the path of a file in ConfigDir.
func (a App) ConfigFile(name string) string { return a.join(a.ConfigDir(), name) }

// DataFile is the path of a file in DataDir.
func (a App) DataFile(name string) string { return a.join(a.DataDir(), name) }

// StateFile is the path of a file in StateDir.
func (a App) StateFile(name string) string { return a.join(a.StateDir(), name) }

// CacheFile is the path of a file in CacheDir.
func (a App) CacheFile(name string) string { return a.join(a.CacheDir(), name) }

func (a App) join(dir, name string) string {
	if dir == "" {
		return ""
	}
	return a.d.join(dir, name)
}

// ConfigPaths lists where a configuration file may be, most important first:
// the user's directory, then the system-wide ones.
func (a App) ConfigPaths(name string) []string {
	return a.paths(a.d.ConfigHome(), a.d.ConfigDirs(), name)
}

// DataPaths lists where a data file may be, most important first.
func (a App) DataPaths(name string) []string {
	return a.paths(a.d.DataHome(), a.d.DataDirs(), name)
}

func (a App) paths(home string, more []string, name string) []string {
	var out []string
	for _, base := range append([]string{home}, more...) {
		if p := a.join(a.sub(base), name); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// FindConfig returns the first existing file among ConfigPaths.
func (a App) FindConfig(name string) (string, bool) { return first(a.ConfigPaths(name)) }

// FindData returns the first existing file among DataPaths.
func (a App) FindData(name string) (string, bool) { return first(a.DataPaths(name)) }

func first(paths []string) (string, bool) {
	for _, p := range paths {
		if _, err := os.Stat(p); err == nil {
			return p, true
		}
	}
	return "", false
}
