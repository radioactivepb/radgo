package vt

import (
	"strconv"
	"testing"
	"time"
)

func testColors() *Colors {
	c := &Colors{Foreground: 0xc5c8c6, Background: 0x1d1f21, Cursor: 0xff8000}
	c.Palette[1] = 0xcc6666
	c.Palette[255] = 0xeeeeee
	return c
}

func TestQueries(t *testing.T) {
	tests := []struct{ in, want string }{
		// Colours, answered with the terminator the query used.
		{"\x1b]11;?\x1b\\", "\x1b]11;rgb:1d1d/1f1f/2121\x1b\\"},
		{"\x1b]11;?\a", "\x1b]11;rgb:1d1d/1f1f/2121\a"},
		{"\x1b]10;?\a", "\x1b]10;rgb:c5c5/c8c8/c6c6\a"},
		{"\x1b]12;?\x1b\\", "\x1b]12;rgb:ffff/8080/0000\x1b\\"},
		{"\x1b]10;?;?\a", "\x1b]10;rgb:c5c5/c8c8/c6c6\a\x1b]11;rgb:1d1d/1f1f/2121\a"},
		{"\x1b]4;1;?\a", "\x1b]4;1;rgb:cccc/6666/6666\a"},
		{"\x1b]4;1;?;255;?\x1b\\", "\x1b]4;1;rgb:cccc/6666/6666\x1b\\\x1b]4;255;rgb:eeee/eeee/eeee\x1b\\"},
		// Setting colours and malformed queries get no answer.
		{"\x1b]11;#000000\a", ""},
		{"\x1b]4;256;?\a\x1b]4;x;?\a\x1b]4;1\a\x1b]15;?\a", ""},
		// DECRQM.
		{"\x1b[?25$p", "\x1b[?25;1$y"},
		{"\x1b[?25l\x1b[?25$p", "\x1b[?25;2$y"},
		{"\x1b[?2026$p", "\x1b[?2026;2$y"},
		{"\x1b[?2026h\x1b[?2026$p", "\x1b[?2026;1$y"},
		{"\x1b[?1004h\x1b[?1004$p", "\x1b[?1004;1$y"},
		{"\x1b[?1002h\x1b[?1000$p\x1b[?1002$p", "\x1b[?1000;2$y\x1b[?1002;1$y"},
		{"\x1b[?1049h\x1b[?1049$p", "\x1b[?1049;1$y"},
		{"\x1b[?2004$p\x1b[?7$p\x1b[?1$p\x1b[?6$p", "\x1b[?2004;2$y\x1b[?7;1$y\x1b[?1;2$y\x1b[?6;2$y"},
		{"\x1b[?9999$p", "\x1b[?9999;0$y"},
		{"\x1b[4$p\x1b[4h\x1b[4$p\x1b[20$p", "\x1b[4;2$y\x1b[4;1$y\x1b[20;2$y"},
		// XTVERSION and the kitty keyboard query.
		{"\x1b[>q", "\x1bP>|myterm 1.2.3\x1b\\"},
		{"\x1b[>0q", "\x1bP>|myterm 1.2.3\x1b\\"},
		{"\x1b[?u", "\x1b[?0u"},
		// The colour scheme (the test theme is dark), and mode 2031.
		{"\x1b[?996n", "\x1b[?997;1n"},
		{"\x1b[?2031$p\x1b[?2031h\x1b[?2031$p", "\x1b[?2031;2$y\x1b[?2031;1$y"},
	}
	for _, tt := range tests {
		s, rep := newTest(20, 5)
		s.version = "myterm 1.2.3"
		s.SetColors(testColors())
		feed(s, tt.in)
		if got := string(*rep); got != tt.want {
			t.Errorf("%q: reply %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestColorQueryFollowsTheme(t *testing.T) {
	s, rep := newTest(20, 5)
	feed(s, "\x1b]11;?\a") // no theme known yet: nothing to say
	if len(*rep) != 0 {
		t.Fatalf("reply %q without colours", *rep)
	}
	s.SetColors(testColors())
	light := testColors()
	light.Background = 0xffffff
	s.SetColors(light)
	feed(s, "\x1b]11;?\a")
	if got := string(*rep); got != "\x1b]11;rgb:ffff/ffff/ffff\a" {
		t.Errorf("reply %q", got)
	}
}

func TestSyncHold(t *testing.T) {
	s, _ := newTest(20, 5)
	now := time.Now()
	if d := s.SyncHold(now); d != 0 {
		t.Fatalf("hold %v with the mode off", d)
	}
	feed(s, "\x1b[?2026h")
	if !s.Modes().SyncOutput {
		t.Fatal("mode not set")
	}
	if d := s.SyncHold(s.syncStart); d <= 0 || d > syncTimeout {
		t.Errorf("hold %v right after begin, want up to %v", d, syncTimeout)
	}
	// Setting it again mid-update must not extend the hold.
	start := s.syncStart
	feed(s, "\x1b[?2026h")
	if s.syncStart != start {
		t.Error("a repeated begin restarted the timeout")
	}
	// A program that never ends its update can't freeze the display.
	if d := s.SyncHold(time.Now().Add(syncTimeout + time.Millisecond)); d != 0 {
		t.Errorf("hold %v after the timeout", d)
	}
	feed(s, "\x1b[?2026l")
	if d := s.SyncHold(time.Now()); d != 0 || s.Modes().SyncOutput {
		t.Errorf("hold %v after end", d)
	}
	feed(s, "\x1b[?2026h\x1bc") // RIS ends it too
	if s.Modes().SyncOutput {
		t.Error("RIS left synchronized output on")
	}
}

func TestFocusReportMode(t *testing.T) {
	s, _ := newTest(20, 5)
	feed(s, "\x1b[?1004h")
	if !s.Modes().FocusReport {
		t.Error("1004h did not set the mode")
	}
	feed(s, "\x1b[?1004l")
	if s.Modes().FocusReport {
		t.Error("1004l did not reset the mode")
	}
}

func TestAppKeypadMode(t *testing.T) {
	var out []byte
	s := NewScreen(10, 2, &Options{OnReply: func(b []byte) { out = append(out, b...) }})
	s.Write([]byte("\x1b="))
	if !s.Modes().AppKeypad {
		t.Fatal("ESC = did not set application keypad mode")
	}
	s.Write([]byte("\x1b[?66$p"))
	s.Write([]byte("\x1b>"))
	if s.Modes().AppKeypad {
		t.Fatal("ESC > did not reset it")
	}
	s.Write([]byte("\x1b[?66h"))
	if !s.Modes().AppKeypad {
		t.Fatal("DECNKM (?66h) did not set it")
	}
	s.Write([]byte("\x1bc"))
	if s.Modes().AppKeypad {
		t.Fatal("RIS kept it")
	}
	if string(out) != "\x1b[?66;1$y" {
		t.Errorf("DECRQM 66: got %q", out)
	}
}

func TestCursorStyle(t *testing.T) {
	var out []byte
	s := NewScreen(10, 2, &Options{OnReply: func(b []byte) { out = append(out, b...) }})
	s.SetCursorDefault(CursorBar, false)
	check := func(step string, shape CursorShape, blink bool) {
		t.Helper()
		if m := s.Modes(); m.CursorShape != shape || m.CursorBlink != blink {
			t.Errorf("%s: shape %d blink %v, want %d %v", step, m.CursorShape, m.CursorBlink, shape, blink)
		}
	}
	check("default", CursorBar, false)
	for ps, want := range []struct {
		shape CursorShape
		blink bool
	}{{CursorBar, false}, {CursorBlock, true}, {CursorBlock, false}, {CursorUnderline, true},
		{CursorUnderline, false}, {CursorBar, true}, {CursorBar, false}} {
		s.Write([]byte("\x1b[" + strconv.Itoa(ps) + " q"))
		check("DECSCUSR "+strconv.Itoa(ps), want.shape, want.blink)
	}
	s.Write([]byte("\x1b[4 q\x1b[?12h"))
	check("mode 12 on", CursorUnderline, true)
	out = nil
	s.Write([]byte("\x1bP$q q\x1b\\\x1b[?12$p"))
	if string(out) != "\x1bP1$r3 q\x1b\\\x1b[?12;1$y" {
		t.Errorf("DECRQSS / DECRQM: got %q", out)
	}
	s.Write([]byte("\x1b[7 q")) // unknown: ignored
	check("DECSCUSR 7", CursorUnderline, true)
	s.SetCursorDefault(CursorBlock, true) // config reload keeps the program's choice
	check("reload", CursorUnderline, true)
	s.Write([]byte("\x1bc"))
	check("RIS", CursorBlock, true)
}

func TestDECRQSS(t *testing.T) {
	for _, tt := range []struct{ in, want string }{
		{"\x1b[1;4:3;31;48;5;200;58:2::1:2:3m\x1bP$qm\x1b\\", "\x1bP1$r0;1;4:3;31;48:5:200;58:2::1:2:3m\x1b\\"},
		{"\x1b[0;4;93;102;38;2;9;8;7;53m\x1bP$qm\x1b\\", "\x1bP1$r0;53;4;38:2::9:8:7;102m\x1b\\"},
		{"\x1bP$qm\x1b\\", "\x1bP1$r0m\x1b\\"},
		{"\x1b[2;5r\x1bP$qr\x1b\\", "\x1bP1$r2;5r\x1b\\"},
		{"\x1bP$qr\x1b\\", "\x1bP1$r1;10r\x1b\\"},
		{"\x1bP$q\"p\x1b\\", "\x1bP1$r62;1\"p\x1b\\"},
		{"\x1bP$q\"q\x1b\\", "\x1bP1$r0\"q\x1b\\"},
		{"\x1b[1\"q\x1bP$q\"q\x1b\\", "\x1bP1$r1\"q\x1b\\"},
		{"\x1bP$q*x\x1b\\", "\x1bP1$r0*x\x1b\\"},
		{"\x1bP$q q\x1b\\", "\x1bP1$r2 q\x1b\\"}, // steady block
	} {
		var out []byte
		s := NewScreen(20, 10, &Options{OnReply: func(b []byte) { out = append(out, b...) }})
		s.Write([]byte(tt.in))
		if string(out) != tt.want {
			t.Errorf("%q: got %q, want %q", tt.in, out, tt.want)
		}
	}
}

func TestSoftResetModes(t *testing.T) {
	s := NewScreen(10, 4, nil)
	s.Write([]byte("ab\x1b[1;31m\x1b[4h\x1b[?1h\x1b=\x1b[?25l\x1b[?7l\x1b(0\x1b7\x1b[!p"))
	m := s.Modes()
	if !m.CursorVisible || m.AppCursor || m.AppKeypad {
		t.Errorf("modes after DECSTR: %+v", m)
	}
	if s.insert || !s.autowrap || s.cur.style != (Style{}) || s.cur.charset[0] != charsetASCII {
		t.Error("insert, autowrap, SGR or charset not reset")
	}
	if l := s.Line(0); l[0].Rune != 'a' || l[1].Rune != 'b' {
		t.Error("DECSTR cleared the screen")
	}
	if x, _ := s.Cursor(); x != 2 {
		t.Errorf("DECSTR moved the cursor to column %d", x)
	}
}

// With mode 2031 on, a program hears when the theme turns light or dark,
// and only then.
func TestColorSchemeReport(t *testing.T) {
	s, rep := newTest(20, 5)
	s.SetColors(testColors())
	light := testColors()
	light.Background = 0xfafafa
	s.SetColors(light) // not asked for yet
	if len(*rep) != 0 {
		t.Fatalf("reply %q before mode 2031", *rep)
	}
	feed(s, "\x1b[?2031h")
	s.SetColors(testColors())
	other := testColors()
	other.Background = 0x000000
	s.SetColors(other) // dark to dark: nothing to say
	s.SetColors(light)
	if got := string(*rep); got != "\x1b[?997;1n\x1b[?997;2n" {
		t.Errorf("reports %q", got)
	}
	*rep = (*rep)[:0]
	feed(s, "\x1b[?2031l")
	s.SetColors(testColors())
	if len(*rep) != 0 {
		t.Errorf("reply %q after mode 2031 off", *rep)
	}
}
