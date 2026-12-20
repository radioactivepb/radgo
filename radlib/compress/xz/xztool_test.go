package xz

import (
	"bytes"
	"os/exec"
	"regexp"
	"strconv"
	"sync"
	"testing"
)

// The tests that run the xz command must work with whatever xz is on
// PATH, which can be old: Git for Windows puts its own xz there (Josh's
// Windows 11 run of the 0.2.0 smoke kit had one without the ARM64 filter
// or --block-size). A case that needs a newer xz is skipped, not failed.

var xzTool struct {
	once         sync.Once
	path         string
	major, minor int // 0, 0 if the version could not be read
}

var xzVersionRE = regexp.MustCompile(`xz \(XZ Utils\) (\d+)\.(\d+)`)

// findXZ returns the path of the xz command, or "" if there is none, and
// reads its version once.
func findXZ() string {
	xzTool.once.Do(func() {
		p, err := exec.LookPath("xz")
		if err != nil {
			return
		}
		xzTool.path = p
		out, _ := exec.Command(p, "--version").Output()
		xzTool.major, xzTool.minor = parseXZVersion(out)
	})
	return xzTool.path
}

func parseXZVersion(out []byte) (major, minor int) {
	m := xzVersionRE.FindSubmatch(out)
	if m == nil {
		return 0, 0
	}
	major, _ = strconv.Atoi(string(m[1]))
	minor, _ = strconv.Atoi(string(m[2]))
	return major, minor
}

// needXZ skips the test if xz is missing or known to be older than
// major.minor. An unknown version runs: xzTooOld then decides from the
// error.
func needXZ(t *testing.T, major, minor int) string {
	t.Helper()
	p := findXZ()
	if p == "" {
		t.Skip("xz not installed")
	}
	if v, w := xzTool.major, xzTool.minor; v != 0 && (v < major || v == major && w < minor) {
		t.Skipf("xz %d.%d is installed, this case needs %d.%d or later", v, w, major, minor)
	}
	return p
}

// xzTooOld reports whether xz's error output says it does not know an
// option or filter it was given, which means it is too old for the case.
func xzTooOld(stderr []byte) bool {
	for _, s := range []string{"nsupported", "nrecognized option", "nknown option", "nvalid option"} {
		if bytes.Contains(stderr, []byte(s)) {
			return true
		}
	}
	return false
}

func TestParseXZVersion(t *testing.T) {
	for in, want := range map[string][2]int{
		"xz (XZ Utils) 5.4.5\nliblzma 5.4.5\n":     {5, 4},
		"xz (XZ Utils) 5.0.3\r\nliblzma 5.0.3\r\n": {5, 0},
		"xz (XZ Utils) 5.10.1\n":                   {5, 10},
		"something else":                           {0, 0},
	} {
		if ma, mi := parseXZVersion([]byte(in)); ma != want[0] || mi != want[1] {
			t.Errorf("parseXZVersion(%q) = %d.%d, want %d.%d", in, ma, mi, want[0], want[1])
		}
	}
	if !xzTooOld([]byte("xz: Unsupported options")) || !xzTooOld([]byte("xz: unrecognized option '--block-size=65536'")) || xzTooOld([]byte("xz: (stdin): File format not recognized")) {
		t.Error("xzTooOld")
	}
}
