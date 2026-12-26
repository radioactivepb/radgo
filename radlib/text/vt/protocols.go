package vt

import (
	"encoding/base64"
	"strconv"
	"strings"
)

// Smaller protocols: OSC 9;4 progress, OSC 22 pointer shape, OSC 1337
// SetUserVar / CurrentDir, and in-band resize reports (mode 2048).

// Progress is what a program reports with OSC 9 ; 4 (ConEmu, also used by
// systemd, winget, Ghostty): a state and a percentage.
type Progress struct {
	State   ProgressState
	Percent int // 0-100; meaningful for ProgressNormal, Error and Paused
}

// ProgressState is OSC 9;4's state.
type ProgressState uint8

const (
	ProgressNone          ProgressState = iota // 0: remove it
	ProgressNormal                             // 1
	ProgressError                              // 2
	ProgressIndeterminate                      // 3: busy, no percentage
	ProgressPaused                             // 4 (a warning)
)

// Progress returns the progress the program last reported.
func (s *Screen) Progress() Progress { return s.progress }

// osc94 handles OSC 9 ; 4 ; state [; percent].
func (s *Screen) osc94(p []byte) {
	parts := strings.Split(string(p), ";")
	st, err := strconv.Atoi(parts[0])
	if err != nil || st < 0 || st > 4 {
		s.unknown()
		return
	}
	pr := Progress{State: ProgressState(st)}
	if len(parts) > 1 {
		if n, err := strconv.Atoi(parts[1]); err == nil {
			pr.Percent = max(0, min(n, 100))
		}
	} else if st == 2 || st == 4 {
		pr.Percent = s.progress.Percent // keep the bar where it was
	}
	if st == 0 {
		pr = Progress{}
	}
	s.progress = pr
	s.progressSeen = true
}

// TakeProgressChanged reports whether a program set its progress since
// the last call.
func (s *Screen) TakeProgressChanged() bool {
	c := s.progressSeen
	s.progressSeen = false
	return c
}

// PointerShape is the pointer shape the program asked for with OSC 22, as
// a CSS or X11 cursor name, or "" for the terminal's own. The main and the
// alternate screen each have their own.
func (s *Screen) PointerShape() string { return s.pointerShape }

// osc22 handles OSC 22 ; name. kitty also takes a stack: "=name" sets,
// ">a,b" pushes each name, "<" pops; a full stack loses its oldest entry.
// The main and the alternate screen each have a shape and a stack of
// their own (switchScreen).
func (s *Screen) osc22(p []byte) {
	v := string(p)
	if len(v) > 64 {
		s.unknown()
		return
	}
	switch {
	case strings.HasPrefix(v, "?"):
		s.osc22Query(v[1:])
		return
	case strings.HasPrefix(v, ">"):
		for name := range strings.SplitSeq(v[1:], ",") {
			if len(s.pointerStack) == 16 {
				s.pointerStack = append(s.pointerStack[:0], s.pointerStack[1:]...)
			}
			s.pointerStack = append(s.pointerStack, s.pointerShape)
			s.pointerShape = strings.TrimSpace(name)
		}
		return
	case strings.HasPrefix(v, "<"):
		if n := len(s.pointerStack); n > 0 {
			s.pointerShape = s.pointerStack[n-1]
			s.pointerStack = s.pointerStack[:n-1]
		} else {
			s.pointerShape = ""
		}
		return
	case strings.HasPrefix(v, "="):
		v = v[1:]
	}
	v, _, _ = strings.Cut(v, ",")
	s.pointerShape = strings.TrimSpace(v)
}

// UserVars are the variables programs set with OSC 1337 ; SetUserVar
// (iTerm2, WezTerm): shell integration uses them to say what runs. The map
// must not be modified and is valid until the next Write.
func (s *Screen) UserVars() map[string]string { return s.userVars }

// osc1337 handles the parts of iTerm2's OSC 1337 that mean something
// here: SetUserVar=NAME=BASE64, CurrentDir=PATH and inline images (see
// iterm.go).
func (s *Screen) osc1337(p []byte) {
	if s.osc1337File(p) {
		return
	}
	key, val, ok := strings.Cut(string(p), "=")
	if !ok {
		s.unknown()
		return
	}
	switch key {
	case "SetUserVar":
		name, enc, ok := strings.Cut(val, "=")
		if !ok || name == "" || len(name) > 64 || len(enc) > 4096 {
			s.unknown()
			return
		}
		b, err := base64.StdEncoding.DecodeString(enc)
		if err != nil {
			s.unknown()
			return
		}
		if s.userVars == nil {
			s.userVars = map[string]string{}
		}
		if len(b) == 0 {
			delete(s.userVars, name)
		} else if len(s.userVars) < 64 || s.userVars[name] != "" {
			s.userVars[name] = string(b)
		}
	case "CurrentDir":
		if strings.HasPrefix(val, "/") {
			s.setWorkingDir("", val)
		} else {
			s.unknown()
		}
	default:
		s.unknown()
	}
}

// ReportSize sends the size in-band (mode 2048: CSI 48 ; rows ; cols ;
// height px ; width px t) if the program asked for it. The front end calls
// it when it gives the pty a new size.
func (s *Screen) ReportSize() {
	if s.modes.InBandResize {
		s.sendSize()
	}
}

func (s *Screen) sendSize() {
	s.send("\x1b[48;" + strconv.Itoa(s.rows) + ";" + strconv.Itoa(s.cols) + ";" +
		strconv.Itoa(s.rows*s.cellH) + ";" + strconv.Itoa(s.cols*s.cellW) + "t")
}
