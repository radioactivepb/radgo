package logging

import (
	"bytes"
	"errors"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"
)

func termlogLine(t *testing.T, opt *TerminalOptions, f func(*slog.Logger)) string {
	t.Helper()
	var buf bytes.Buffer
	f(slog.New(NewTerminalHandler(&buf, opt)))
	return buf.String()
}

func TestTermlogFormat(t *testing.T) {
	opt := &TerminalOptions{OmitTime: true, Level: slog.LevelDebug}
	tests := []struct {
		f    func(*slog.Logger)
		want string
	}{
		{func(l *slog.Logger) { l.Info("hello", "n", 3, "ok", true) }, "INFO  hello n=3 ok=true\n"},
		{func(l *slog.Logger) { l.Debug("d", "s", "two words", "e", "") }, `DEBUG d s="two words" e=""` + "\n"},
		{func(l *slog.Logger) { l.Warn("w", "d", 1500*time.Millisecond, "f", 0.5) }, "WARN  w d=1.5s f=0.5\n"},
		{func(l *slog.Logger) { l.Error("bad", "err", errors.New("no such file")) }, `ERROR bad err="no such file"` + "\n"},
		{func(l *slog.Logger) { l.Info("g", slog.Group("req", "id", 7, slog.Group("u", "n", "x"))) }, "INFO  g req.id=7 req.u.n=x\n"},
		{func(l *slog.Logger) { l.With("a", 1).WithGroup("g").With("b", 2).Info("m", "c", 3) }, "INFO  m a=1 g.b=2 g.c=3\n"},
		{func(l *slog.Logger) { l.Info("m", slog.Group("empty"), "nil", nil) }, "INFO  m nil=<nil>\n"},
		{func(l *slog.Logger) { l.Info("m", "k=v", "a=b") }, `INFO  m "k=v"="a=b"` + "\n"},
	}
	for _, tt := range tests {
		if got := termlogLine(t, opt, tt.f); got != tt.want {
			t.Errorf("got  %q\nwant %q", got, tt.want)
		}
	}
	if got := termlogLine(t, opt, func(l *slog.Logger) { l.Debug("hidden") }); got == "" {
		t.Error("Debug hidden at LevelDebug")
	}
	if got := termlogLine(t, nil, func(l *slog.Logger) { l.Debug("hidden") }); got != "" {
		t.Errorf("Debug written at default level: %q", got)
	}
}

// Escape sequences in logged text must not reach the terminal.
func TestTermlogEscapes(t *testing.T) {
	opt := &TerminalOptions{OmitTime: true}
	got := termlogLine(t, opt, func(l *slog.Logger) {
		l.Info("title\x1b]0;pwned\x07 end\nnext", "k\x1b[2J", "v\x1b[31m\r", "bad", "\xff")
	})
	want := `INFO  title\x1b]0;pwned\a end\nnext "k\x1b[2J"="v\x1b[31m\r" bad="\xff"` + "\n"
	if got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	if strings.ContainsAny(strings.TrimSuffix(got, "\n"), "\x1b\x07\r\n") {
		t.Error("control characters written")
	}
}

func TestTermlogColor(t *testing.T) {
	got := termlogLine(t, &TerminalOptions{OmitTime: true, Color: ColorAlways}, func(l *slog.Logger) {
		l.Warn("m", "k", 1)
	})
	want := "\x1b[33mWARN\x1b[0m  m \x1b[2mk=\x1b[0m1\n"
	if got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	// A bytes.Buffer is no terminal: ColorAuto writes none.
	if got := termlogLine(t, nil, func(l *slog.Logger) { l.Error("m") }); strings.Contains(got, "\x1b") {
		t.Errorf("colour to a buffer: %q", got)
	}
}

func TestTermlogAutoFile(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	t.Setenv("FORCE_COLOR", "")
	t.Setenv("CLICOLOR_FORCE", "")
	if h := NewTerminalHandler(f, nil); h.color {
		t.Error("colour for a regular file")
	}
	t.Setenv("FORCE_COLOR", "1")
	t.Setenv("NO_COLOR", "1")
	if h := NewTerminalHandler(f, nil); h.color {
		t.Error("colour with NO_COLOR")
	}
	t.Setenv("NO_COLOR", "")
	if h := NewTerminalHandler(f, nil); !h.color {
		t.Error("no colour with FORCE_COLOR")
	}
}

func TestTermlogTimeAndSource(t *testing.T) {
	var buf bytes.Buffer
	h := NewTerminalHandler(&buf, &TerminalOptions{AddSource: true})
	slog.New(h).Info("m")
	got := buf.String()
	if len(got) < 13 || got[2] != ':' || got[8] != '.' || !strings.Contains(got, "terminal_test.go:") {
		t.Errorf("line %q lacks time or source", got)
	}
}

// Whatever is logged, the line holds no control characters but the final
// newline and the handler's own SGR sequences (none here).
func FuzzTermlogNoControls(f *testing.F) {
	f.Add("msg", "key", "value")
	f.Add("\x1b]0;x\x07", "\x9b2J", "\xff\xfe\r\n")
	f.Fuzz(func(t *testing.T, msg, key, val string) {
		got := termlogLine(t, &TerminalOptions{OmitTime: true}, func(l *slog.Logger) {
			l.Info(msg, key, val, slog.Group(key, key, val))
		})
		body := strings.TrimSuffix(got, "\n")
		for _, r := range body {
			if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) {
				t.Fatalf("control %U in %q", r, got)
			}
		}
	})
}

// Keys that would read as two keys or a value are quoted, and a literal
// backslash in the message is doubled, so it cannot pass for an escape.
func TestTermlogKeyQuoteBackslash(t *testing.T) {
	opt := &TerminalOptions{OmitTime: true}
	got := termlogLine(t, opt, func(l *slog.Logger) {
		l.Info(`lit \x1b real`+"\x1b", "a b", 1, "c=d", 2, `e\f`, 3)
	})
	want := `INFO  lit \\x1b real\x1b "a b"=1 "c=d"=2 "e\\f"=3` + "\n"
	if got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

type termlogStringer struct{ s string }

// The nil case panics itself, not by reading p.s: Go can't recover from
// such a fault on some Windows machines (golang/go#81238).
func (p *termlogStringer) Error() string {
	if p == nil {
		panic("nil termlogStringer")
	}
	return p.s
}
func (p *termlogStringer) MarshalText() ([]byte, error) { return []byte(p.s), nil }

type termlogValErr struct{ s string }

func (p termlogValErr) Error() string { return p.s }

// A nil pointer whose method dereferences it is written as <nil>, not a
// panic out of Handle.
func TestTermlogNilPointer(t *testing.T) {
	opt := &TerminalOptions{OmitTime: true}
	got := termlogLine(t, opt, func(l *slog.Logger) {
		l.Info("m", "t", (*time.Time)(nil), "e", (*termlogStringer)(nil), "v", (*termlogValErr)(nil))
	})
	want := `INFO  m t=<nil> e=<nil> v=<nil>` + "\n"
	if got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}
