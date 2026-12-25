package vt

import (
	"fmt"
	"strings"
	"testing"
)

func TestProgress(t *testing.T) {
	s := NewScreen(20, 4, nil)
	s.Write([]byte("\x1b]9;4;1;42\x07"))
	if p := s.Progress(); p.State != ProgressNormal || p.Percent != 42 || !s.TakeProgressChanged() {
		t.Errorf("got %+v", p)
	}
	if s.TakeProgressChanged() {
		t.Error("changed twice")
	}
	s.Write([]byte("\x1b]9;4;2\x1b\\"))
	if p := s.Progress(); p.State != ProgressError || p.Percent != 42 {
		t.Errorf("error keeps the percentage: %+v", p)
	}
	s.Write([]byte("\x1b]9;4;3;\x07"))
	if p := s.Progress(); p.State != ProgressIndeterminate {
		t.Errorf("indeterminate: %+v", p)
	}
	s.Write([]byte("\x1b]9;4;0\x07"))
	if p := s.Progress(); p != (Progress{}) {
		t.Errorf("cleared: %+v", p)
	}
	s.Write([]byte("\x1b]9;4;1;250\x07"))
	if p := s.Progress(); p.Percent != 100 {
		t.Errorf("clamped: %+v", p)
	}
	var notes int
	s.Write([]byte("\x1b]9;4;1;5\x07"))
	notes = len(s.TakeNotifications())
	if notes != 0 {
		t.Error("progress became a notification")
	}
}

func TestPointerShape(t *testing.T) {
	s := NewScreen(20, 4, nil)
	s.Write([]byte("\x1b]22;pointer\x07"))
	if got := s.PointerShape(); got != "pointer" {
		t.Errorf("got %q", got)
	}
	s.Write([]byte("\x1b]22;>crosshair\x07"))
	if got := s.PointerShape(); got != "crosshair" {
		t.Errorf("pushed %q", got)
	}
	s.Write([]byte("\x1b]22;<\x07"))
	if got := s.PointerShape(); got != "pointer" {
		t.Errorf("popped %q", got)
	}
	s.Write([]byte("\x1b]22;\x07"))
	if got := s.PointerShape(); got != "" {
		t.Errorf("reset %q", got)
	}
}

// The main and the alternate screen each have a shape and a stack of their
// own, a push takes every name, and a full stack loses its oldest entry.
func TestPointerShapeScreens(t *testing.T) {
	const alt, main = "\x1b[?1049h", "\x1b[?1049l"
	full := ""
	for i := range 17 { // the shape under the first push is lost
		full += fmt.Sprintf("\x1b]22;>s%d\x07", i)
	}
	for _, c := range []struct{ in, want string }{
		{alt + "\x1b]22;wait\x07" + main, ""},
		{alt + "\x1b]22;>none\x07" + main, ""},
		{"\x1b]22;help\x07" + alt, ""},
		{"\x1b]22;help\x07" + alt + "\x1b]22;wait\x07" + main, "help"},
		{"\x1b]22;>help\x07" + alt + "\x1b]22;<\x07" + main, "help"},
		{alt + "\x1b]22;wait\x07" + main + alt, "wait"},
		{alt + "\x1b]22;wait\x07\x1bc" + alt, ""},
		{"\x1b]22;wait\x07" + alt + "\x1bc", ""},
		{"\x1b]22;>wait,crosshair\x07", "crosshair"},
		{"\x1b]22;>wait,crosshair\x07\x1b]22;<\x07", "wait"},
		{"\x1b]22;help\x07" + full, "s16"},
		{"\x1b]22;help\x07" + full + strings.Repeat("\x1b]22;<\x07", 16), "s0"},
	} {
		s := NewScreen(10, 4, nil)
		s.Write([]byte(c.in))
		if got := s.PointerShape(); got != c.want {
			t.Errorf("%q: %q, want %q", c.in, got, c.want)
		}
	}
}

func TestUserVarsAndCurrentDir(t *testing.T) {
	s := NewScreen(20, 4, nil)
	s.Write([]byte("\x1b]1337;SetUserVar=prog=dmlt\x07\x1b]1337;CurrentDir=/tmp/x\x07"))
	if v := s.UserVars()["prog"]; v != "vim" {
		t.Errorf("user var %q", v)
	}
	if _, dir, ok := s.WorkingDir(); !ok || dir != "/tmp/x" {
		t.Errorf("dir %q %v", dir, ok)
	}
	s.Write([]byte("\x1b]1337;SetUserVar=prog=\x07"))
	if _, ok := s.UserVars()["prog"]; ok {
		t.Error("empty value should unset")
	}
}

func TestInBandResize(t *testing.T) {
	var got []string
	s := NewScreen(80, 24, &Options{OnReply: func(b []byte) { got = append(got, string(b)) }})
	s.SetCellPixels(10, 20)
	s.ReportSize()
	if len(got) != 0 {
		t.Fatal("reported without the mode")
	}
	s.Write([]byte("\x1b[?2048h"))
	s.Resize(100, 30)
	s.ReportSize()
	want := []string{"\x1b[48;24;80;480;800t", "\x1b[48;30;100;600;1000t"}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("got %q, want %q", got, want)
	}
	got = nil
	s.Write([]byte("\x1b[?2048$p"))
	if len(got) != 1 || got[0] != "\x1b[?2048;1$y" {
		t.Errorf("DECRQM %q", got)
	}
}
