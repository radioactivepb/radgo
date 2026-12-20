// Package appimage tells whether the running program was started from an
// AppImage, and which file that is.
//
// Every process started by an AppImage inherits APPIMAGE, APPDIR and
// ARGV0: a terminal, file manager or launcher run as an AppImage passes
// them on to every program it starts. So $APPIMAGE alone does not say
// that this process is an AppImage. Path trusts it only when the running
// executable lies inside $APPDIR, $APPDIR is a mount point (the AppImage
// runtime mounts the image there), and $APPIMAGE is a regular file
// (radgo #74, SR0 I10).
package appimage

import (
	"bufio"
	"bytes"
	"os"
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
	goos      string
}

var real = sys{
	getenv:    os.Getenv,
	exe:       func() (string, error) { return os.Readlink("/proc/self/exe") },
	mountinfo: func() ([]byte, error) { return os.ReadFile("/proc/self/mountinfo") },
	lstat:     os.Lstat,
	goos:      runtime.GOOS,
}

// Path returns the AppImage file this process runs from, and true, or
// "" and false when it does not run from one (or cannot show it).
// Only Linux is checked; elsewhere it always returns false.
func Path() (string, bool) { return real.path() }

func (s sys) path() (string, bool) {
	if s.goos != "linux" {
		return "", false
	}
	img, dir := s.getenv("APPIMAGE"), s.getenv("APPDIR")
	if img == "" || dir == "" || !filepath.IsAbs(img) || !filepath.IsAbs(dir) {
		return "", false
	}
	img, dir = filepath.Clean(img), filepath.Clean(dir)
	if dir == "/" {
		return "", false
	}
	exe, err := s.exe()
	if err != nil || !within(filepath.Clean(exe), dir) {
		return "", false
	}
	mi, err := s.mountinfo()
	if err != nil || !isMountPoint(mi, dir) {
		return "", false
	}
	fi, err := s.lstat(img)
	if err != nil || !fi.Mode().IsRegular() {
		return "", false
	}
	return img, true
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
