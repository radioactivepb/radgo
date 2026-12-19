package fileop

import (
	"path/filepath"
	"runtime"
	"testing"
)

// On Windows a link target like \foo (rooted, no drive letter) is resolved
// against the drive root, not the link's folder (#455). rootTarget is pure
// string logic, so the Windows rules are checked on every system.
func TestIssue455RootTarget(t *testing.T) {
	for _, tc := range []struct {
		t, vol string
		want   string
		abs    bool
	}{
		{`\foo`, `C:`, `C:\foo`, true},
		{`/foo`, `D:`, `D:/foo`, true},
		{`\foo\..\bar`, `C:`, `C:\foo\..\bar`, true},
		{`\foo`, `\\srv\share`, `\\srv\share\foo`, true},
		{`\foo`, ``, `\foo`, true}, // link path without a volume: the current drive
		{`C:\foo`, `D:`, `C:\foo`, true},
		{`c:/foo`, `D:`, `c:/foo`, true},
		{`C:foo`, `D:`, `C:foo`, true}, // drive-relative: never the link's folder
		{`\\srv\share\x`, `C:`, `\\srv\share\x`, true},
		{`\\?\C:\x`, `C:`, `\\?\C:\x`, true},
		{`foo`, `C:`, `foo`, false},
		{`..\foo`, `C:`, `..\foo`, false},
		{`.\foo`, `C:`, `.\foo`, false},
		{``, `C:`, ``, false},
		// Not a drive letter. filepath.VolumeName on Windows took any
		// character before ':' as a volume, so this case failed only
		// there (#562).
		{`1:foo`, `C:`, `1:foo`, false},
		{`::foo`, `C:`, `::foo`, false},
		{`//srv/share/x`, `C:`, `//srv/share/x`, true},
		{`\\.\COM1`, `C:`, `\\.\COM1`, true},
	} {
		got, abs := rootTarget(tc.t, tc.vol, true)
		if got != tc.want || abs != tc.abs {
			t.Errorf("rootTarget(%q, %q, windows) = %q, %v; want %q, %v", tc.t, tc.vol, got, abs, tc.want, tc.abs)
		}
	}
	// Other systems: filepath.IsAbs decides and the target is unchanged.
	for _, s := range []string{"/foo", "foo", "../foo", `\foo`} {
		got, abs := rootTarget(s, "", false)
		if got != s || abs != filepath.IsAbs(s) {
			t.Errorf("rootTarget(%q, \"\", false) = %q, %v", s, got, abs)
		}
	}
	if windowsPaths != (runtime.GOOS == "windows") {
		t.Errorf("windowsPaths = %v on %s", windowsPaths, runtime.GOOS)
	}
}
