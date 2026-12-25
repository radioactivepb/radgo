package vt

import (
	"testing"

	"git.radon.win/radon/radgo/radlib/text/vt/keys"
)

func TestParseColorSpec(t *testing.T) {
	tests := []struct {
		in   string
		want uint32
		ok   bool
	}{
		{"rgb:ff/80/00", 0xff8000, true},
		{"rgb:ffff/8080/0000", 0xff8000, true},
		{"rgb:f/8/0", 0xff8800, true},
		{"rgb:fff/000/7ff", 0xff007f, true},
		{"#ff8000", 0xff8000, true},
		{"#f80", 0xf08000, true},
		{"#ffff80800000", 0xff8000, true},
		{"rgbi:1/0.5/0", 0xff8000, true},
		{"Red", 0xff0000, true},
		{"light gray", 0xd3d3d3, true},
		{"rgb:ff/80", 0, false},
		{"rgb:fffff/0/0", 0, false},
		{"#12345", 0, false},
		{"#", 0, false},
		{"rgbi:2/0/0", 0, false},
		{"nosuchcolour", 0, false},
	}
	for _, tt := range tests {
		got, ok := ParseColorSpec(tt.in)
		if ok != tt.ok || got != tt.want {
			t.Errorf("%q: %06x %v, want %06x %v", tt.in, got, ok, tt.want, tt.ok)
		}
	}
}

func TestSetAndResetColors(t *testing.T) {
	s, rep := newTest(20, 5)
	s.SetColors(testColors())
	if o, _ := s.ColorOverrides(); o != nil {
		t.Fatal("overrides before any were set")
	}
	feed(s, "\x1b]11;#000000\a\x1b]4;1;rgb:00/ff/00;200;#123456\a\x1b]12;red\x1b\\")
	o, gen := s.ColorOverrides()
	if o == nil || !o.HasBackground || o.Background != 0 || !o.HasPalette[1] || o.Palette[1] != 0x00ff00 ||
		!o.HasPalette[200] || o.Palette[200] != 0x123456 || !o.HasCursor || o.Cursor != 0xff0000 || o.HasForeground {
		t.Fatalf("overrides %+v", o)
	}
	// Queries report what was set.
	feed(s, "\x1b]11;?\a\x1b]4;1;?\a\x1b]10;?\a")
	want := "\x1b]11;rgb:0000/0000/0000\a\x1b]4;1;rgb:0000/ffff/0000\a\x1b]10;rgb:c5c5/c8c8/c6c6\a"
	if string(*rep) != want {
		t.Errorf("replies %q, want %q", *rep, want)
	}
	*rep = nil
	// The old set is unchanged by later writes.
	feed(s, "\x1b]104;1\a")
	if !o.HasPalette[1] {
		t.Error("a held override set changed")
	}
	o2, gen2 := s.ColorOverrides()
	if gen2 == gen || o2.HasPalette[1] || !o2.HasPalette[200] {
		t.Fatalf("after OSC 104;1: gen %d->%d %+v", gen, gen2, o2.HasPalette[1])
	}
	feed(s, "\x1b]104\a\x1b]111\a\x1b]112\a")
	if o, _ := s.ColorOverrides(); o != nil {
		t.Fatalf("everything reset but %+v", o)
	}
	feed(s, "\x1b]10;#ffffff\a\x1bc")
	if o, _ := s.ColorOverrides(); o != nil {
		t.Fatal("RIS kept overrides")
	}
	if len(*rep) != 0 {
		t.Errorf("sets and resets replied %q", *rep)
	}
}

func TestReviewQueries(t *testing.T) {
	tests := []struct{ in, want string }{
		// XTGETTCAP: TN, Co, a boolean and an unknown name.
		{"\x1bP+q544e\x1b\\", "\x1bP1+r544e=787465726D2D323536636F6C6F72\x1b\\"},
		{"\x1bP+q436f;5463;7a7a\x1b\\", "\x1bP1+r436f=323536\x1b\\\x1bP1+r5463\x1b\\\x1bP0+r7a7a\x1b\\"},
		{"\x1bP+q6c696e6573\x1b\\", "\x1bP1+r6c696e6573=35\x1b\\"},
		// DECXCPR, DA3.
		{"\x1b[3;4H\x1b[?6n", "\x1b[?3;4;1R"},
		{"\x1b[=c", "\x1bP!|00000000\x1b\\"},
		// OSC 17 and 19.
		{"\x1b]17;?\a\x1b]19;?\a", "\x1b]17;rgb:3333/3333/3333\a\x1b]19;rgb:c5c5/c8c8/c6c6\a"},
		// XTSAVE / XTRESTORE.
		{"\x1b[?2004h\x1b[?2004s\x1b[?2004l\x1b[?2004r\x1b[?2004$p", "\x1b[?2004;1$y"},
		{"\x1b[?7s\x1b[?7l\x1b[?7r\x1b[?7$p", "\x1b[?7;1$y"},
	}
	for _, tt := range tests {
		s, rep := newTest(20, 5)
		c := testColors()
		c.Selection, c.SelectionFG = 0x333333, c.Foreground
		s.SetColors(c)
		feed(s, tt.in)
		if got := string(*rep); got != tt.want {
			t.Errorf("%q: reply %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestReviewVTGaps(t *testing.T) {
	// ED 2 and ECH clear the pending wrap, as EL does.
	for _, seq := range []string{"\x1b[2J", "\x1b[X", "\x1b[K"} {
		s, _ := newTest(5, 3)
		feed(s, "12345"+seq+"X")
		if x, y := s.Cursor(); y != 0 || x != 4 {
			t.Errorf("%q: cursor at %d,%d after X, want 4,0", seq, x, y)
		}
	}
	// Mode 1048 saves and restores the cursor.
	s, _ := newTest(10, 5)
	feed(s, "\x1b[2;3H\x1b[?1048h\x1b[5;5H\x1b[?1048l")
	if x, y := s.Cursor(); x != 2 || y != 1 {
		t.Errorf("1048: cursor at %d,%d, want 2,1", x, y)
	}
	// A wide character at the last column with autowrap off goes in the
	// last two columns.
	s, _ = newTest(5, 2)
	feed(s, "\x1b[?7l1234\u4e2d")
	if c := s.Cell(3, 0); c.Rune != 0x4e2d || c.Width != 2 {
		t.Errorf("wide character with autowrap off: cell 3 is %q width %d", c.Rune, c.Width)
	}
	if c := s.Cell(0, 1); c.Rune != 0 && c.Rune != ' ' {
		t.Errorf("wide character with autowrap off wrapped: %q", c.Rune)
	}
}

func TestMouseEncodingModes(t *testing.T) {
	s, rep := newTest(10, 3)
	if !s.Modes().AltScroll {
		t.Error("mode 1007 is off by default")
	}
	for _, tt := range []struct {
		seq  string
		want keys.MouseFormat
	}{
		{"\x1b[?1006h", keys.FormatSGR}, {"\x1b[?1016h", keys.FormatSGRPixels}, {"\x1b[?1006l", keys.FormatSGRPixels},
		{"\x1b[?1016l", keys.FormatX10}, {"\x1b[?1005h", keys.FormatUTF8}, {"\x1b[?1015h", keys.FormatURXVT},
	} {
		feed(s, tt.seq)
		if got := s.Modes().MouseEncoding; got != tt.want {
			t.Errorf("after %q: %d, want %d", tt.seq, got, tt.want)
		}
	}
	feed(s, "\x1b[?1007l\x1b[?1007$p\x1b[?1015$p")
	if string(*rep) != "\x1b[?1007;2$y\x1b[?1015;1$y" {
		t.Errorf("DECRQM %q", *rep)
	}
	if s.Modes().AltScroll {
		t.Error("1007 didn't turn off")
	}
}
