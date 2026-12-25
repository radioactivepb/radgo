package vt

import (
	"runtime"
	"testing"
)

func TestReportedDir(t *testing.T) {
	for _, tt := range []struct{ path, unix, windows string }{
		{"/", "/", "/"},
		{"/home/me", "/home/me", "/home/me"},
		{"/a//b", "/a//b", "/a//b"},
		{"/C:/Users/me", "/C:/Users/me", "/C:/Users/me"},
		{"//", "/", ""},
		{"//tmp", "/tmp", ""},
		{"//server/share", "/server/share", ""},
		{"///server/share", "/server/share", ""},
		{`/\server\share`, `/\server\share`, ""},
		{`/\\server\share`, `/\\server\share`, ""},
		{`//?/UNC/server/share`, "/?/UNC/server/share", ""},
		{"/??/UNC/server/share", "/??/UNC/server/share", ""},
		{`/??\UNC\server\share`, `/??\UNC\server\share`, ""},
	} {
		if got := reportedDir(tt.path, false); got != tt.unix {
			t.Errorf("reportedDir(%q, unix) = %q, want %q", tt.path, got, tt.unix)
		}
		if got := reportedDir(tt.path, true); got != tt.windows {
			t.Errorf("reportedDir(%q, windows) = %q, want %q", tt.path, got, tt.windows)
		}
	}
}

// Each way to report a directory goes through reportedDir.
func TestWorkingDirShare(t *testing.T) {
	want, wantOK := "/server/share", true
	if runtime.GOOS == "windows" {
		want, wantOK = "", false
	}
	for _, in := range []string{
		"\x1b]7;file:////server/share\a",
		"\x1b]7;file://localhost//server/share\a",
		"\x1b]7;file:///%2Fserver/share\a",
		"\x1b]7;kitty-shell-cwd:////server/share\a",
		"\x1b]1337;CurrentDir=//server/share\a",
	} {
		s := NewScreen(20, 4, nil)
		feed(s, "\x1b]7;file:///before\a"+in)
		if _, dir, ok := s.WorkingDir(); dir != want || ok != wantOK {
			t.Errorf("%q: %q, %v, want %q, %v", in, dir, ok, want, wantOK)
		}
	}
}
