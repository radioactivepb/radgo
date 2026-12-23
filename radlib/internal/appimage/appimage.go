// Package appimage tells whether the running program was started from an
// AppImage, and which file that is.
//
// Every process started by an AppImage inherits APPIMAGE, APPDIR and
// ARGV0: a terminal, file manager or launcher run as an AppImage passes
// them on to every program it starts. So $APPIMAGE alone does not say
// that this process is an AppImage. Path trusts it only when the running
// executable lies inside $APPDIR, $APPDIR is where the AppImage runtime
// put the image (its mount point, or with --appimage-extract-and-run the
// $TMPDIR/appimage_extracted_<hex> folder it unpacked into) or a folder
// in there, which some AppRun scripts set, and
// $APPIMAGE is a regular file (radgo #74, SR0 I10).
package appimage

import (
	"bufio"
	"bytes"
	"errors"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// sys is what Path reads, so tests can replace it.
type sys struct {
	getenv    func(string) string
	exe       func() (string, error)
	mountinfo func() ([]byte, error)
	lstat     func(string) (os.FileInfo, error)
	resolve   func(string) (string, error)
	goos      string
}

var real = sys{
	getenv:    os.Getenv,
	exe:       func() (string, error) { return os.Readlink("/proc/self/exe") },
	mountinfo: func() ([]byte, error) { return os.ReadFile("/proc/self/mountinfo") },
	lstat:     os.Lstat,
	resolve:   filepath.EvalSymlinks,
	goos:      runtime.GOOS,
}

// Path returns the AppImage file this process runs from, and true, or
// "" and false when it does not run from one (or cannot show it).
// Only Linux is checked; elsewhere it always returns false.
func Path() (string, bool) {
	p, _, ok := real.path()
	return p, ok
}

// Executable returns the file that starts this program again: the
// AppImage it runs from, else os.Executable. Use it for a command that
// is kept (a service, a login item, a file type): the executable inside
// an AppImage is gone when the program ends. For that reason it fails
// when the executable lies inside $APPDIR but Path does not accept
// $APPIMAGE, for example because the image was moved since.
func Executable() (string, error) {
	p, inside, ok := real.path()
	if ok {
		return p, nil
	}
	if inside {
		return "", ErrNotKnown
	}
	return os.Executable()
}

// ErrNotKnown is returned by Executable.
var ErrNotKnown = errors.New("this program runs from an AppImage whose file is not known (moved or deleted?); name the program to run")

// path is Path; inside reports, where ok is false, that the executable
// lies inside $APPDIR all the same.
func (s sys) path() (img string, inside, ok bool) {
	if s.goos != "linux" {
		return "", false, false
	}
	img, dir := s.getenv("APPIMAGE"), s.getenv("APPDIR")
	if img == "" || dir == "" || !path.IsAbs(img) || !path.IsAbs(dir) {
		return "", false, false
	}
	img, dir = path.Clean(img), path.Clean(dir)
	if dir == "/" {
		return "", false, false
	}
	unpacked := s.unpacked(dir) // before links are resolved
	// /proc/self/exe and mountinfo show resolved paths; $APPDIR may go
	// through a link (/home -> /var/home on Fedora Atomic).
	if r, err := s.resolve(dir); err == nil && r != "/" {
		dir = r
	}
	exe, err := s.exe()
	if err != nil || !within(path.Clean(exe), dir) {
		return "", false, false
	}
	if !unpacked {
		mi, err := s.mountinfo()
		if err != nil || !mounted(mi, dir) {
			return "", true, false
		}
	}
	fi, err := s.lstat(img)
	if err != nil || !fi.Mode().IsRegular() {
		return "", true, false
	}
	return img, true, true
}

// unpacked reports whether dir is, or lies inside, a folder extracted
// accepts.
func (s sys) unpacked(dir string) bool {
	for ; dir != "/"; dir = path.Dir(dir) {
		if s.extracted(dir) {
			return true
		}
	}
	return false
}

// mounted reports whether dir is a mount point, or lies inside one named
// as the AppImage runtime names them.
func mounted(mountinfo []byte, dir string) bool {
	if isMountPoint(mountinfo, dir) {
		return true
	}
	for ; dir != "/"; dir = path.Dir(dir) {
		if strings.HasPrefix(path.Base(dir), ".mount_") && isMountPoint(mountinfo, dir) {
			return true
		}
	}
	return false
}

// extracted reports whether dir is the folder the type 2 AppImage
// runtime unpacks into for --appimage-extract-and-run (used on systems
// without FUSE): $TMPDIR/appimage_extracted_<hex>, or /tmp when TMPDIR
// is not set, and a real folder.
func (s sys) extracted(dir string) bool {
	tmp := s.getenv("TMPDIR")
	if tmp == "" {
		tmp = "/tmp"
	}
	if !path.IsAbs(tmp) || path.Dir(dir) != path.Clean(tmp) {
		return false
	}
	hex, ok := strings.CutPrefix(path.Base(dir), "appimage_extracted_")
	if !ok || hex == "" || len(hex) > 64 || strings.Trim(hex, "0123456789abcdef") != "" {
		return false
	}
	fi, err := s.lstat(dir)
	return err == nil && fi.IsDir()
}

// within reports whether p is inside dir (not dir itself).
func within(p, dir string) bool {
	return strings.HasPrefix(p, dir+"/")
}

// isMountPoint reports whether dir is the mount point (field 5) of a
// line of /proc/self/mountinfo. The kernel writes space, tab, newline
// and backslash in that field as octal escapes.
func isMountPoint(mountinfo []byte, dir string) bool {
	sc := bufio.NewScanner(bytes.NewReader(mountinfo))
	sc.Buffer(make([]byte, 0, 4096), 1<<20)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 5 {
			continue
		}
		if unescape(f[4]) == dir {
			return true
		}
	}
	return false
}

func unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+4 <= len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
