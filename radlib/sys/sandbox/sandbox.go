// Package sandbox tells whether the running program itself is a Flatpak
// or Snap app, and whether that confines it.
//
// Both set environment variables (FLATPAK_ID; SNAP, SNAP_NAME) that every
// program started from the app inherits: a terminal installed as a Snap
// passes them on to programs that have nothing to do with it. So the
// variables alone say nothing about this process.
//
//	if sandbox.Any() {
//		// use the desktop's portals
//	}
//
// The functions are safe for concurrent use. On other systems than Linux
// they report false.
//
// # Status
//
// Experimental: new in 0.7. The tests use a stand-in for the system; a Snap
// is recognised from where its program lies, not yet tried on a real one.
package sandbox

import (
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
)

// sys is what the package reads, so tests can replace it.
type sys struct {
	getenv  func(string) string
	exe     func() (string, error)
	exists  func(string) bool
	resolve func(string) (string, error)
	read    func(string) ([]byte, error)
	goos    string
}

var real = sys{
	getenv:  os.Getenv,
	exe:     os.Executable,
	exists:  func(p string) bool { _, err := os.Stat(p); return err == nil },
	resolve: filepath.EvalSymlinks,
	read:    readHead,
	goos:    runtime.GOOS,
}

// Flatpak reports whether this process runs inside a Flatpak sandbox:
// flatpak puts /.flatpak-info at the root of every one. $FLATPAK_ID is
// not looked at.
func Flatpak() bool { return real.flatpak() }

// Snap reports whether this program belongs to a Snap: its executable
// lies inside $SNAP, the folder the snap is mounted on. A snap with
// classic confinement is one too, though nothing confines it (see Any).
// A program a snap runs from another folder, such as a helper copied to
// $SNAP_USER_DATA, is not recognised. It says how the program is packaged,
// not that it is confined: a snap with classic confinement counts too, and
// is not sandboxed.
func Snap() bool { return real.snap() }

// Any reports whether this process is sandboxed: it runs inside a
// Flatpak, or belongs to a Snap that is not of classic confinement. There
// the desktop's portals stand in for direct access. A classic snap has
// the access of any other program, and Any is false for it.
func Any() bool { return real.any() }

func (s sys) flatpak() bool { return s.goos == "linux" && s.exists("/.flatpak-info") }

func (s sys) snap() bool {
	dir := s.getenv("SNAP")
	if s.goos != "linux" || !path.IsAbs(dir) {
		return false
	}
	exe, err := s.exe()
	if err != nil {
		return false
	}
	return within(s.real(exe), s.real(dir))
}

func (s sys) any() bool { return s.flatpak() || s.snap() && !s.classic() }

// classic reports whether the snap at $SNAP declares classic confinement,
// in the meta/snap.yaml that every installed snap has.
func (s sys) classic() bool {
	b, err := s.read(path.Join(s.getenv("SNAP"), "meta", "snap.yaml"))
	if err != nil {
		return false
	}
	for line := range strings.Lines(string(b)) {
		// A key of the top level: no indent.
		if v, ok := strings.CutPrefix(line, "confinement:"); ok {
			v, _, _ = strings.Cut(v, "#")
			return strings.Trim(strings.TrimSpace(v), `"'`) == "classic"
		}
	}
	return false
}

// readHead reads a file's first MiB, far more than a snap.yaml holds.
func readHead(name string) ([]byte, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, 1<<20))
}

// real resolves links (/snap is one on Fedora), or cleans p when it
// cannot.
func (s sys) real(p string) string {
	if r, err := s.resolve(p); err == nil {
		return r
	}
	return path.Clean(p)
}

// within reports whether p is inside dir. The root folder is no snap.
func within(p, dir string) bool { return dir != "/" && strings.HasPrefix(p, dir+"/") }
