package width

import "testing"

func TestRune(t *testing.T) {
	for _, tc := range []struct {
		r    rune
		want int
	}{
		{'a', 1}, {0, 0}, {'\n', 0}, {0x7F, 0},
		{0x0301, 0},   // combining acute accent (Mn)
		{0x200D, 0},   // zero width joiner (Cf)
		{0x200B, 0},   // zero width space (Cf)
		{0x00AD, 1},   // soft hyphen: Cf, but drawn
		{0x0600, 1},   // Arabic number sign: Prepend
		{0x1160, 0},   // Hangul vowel jamo
		{0x16D63, 1},  // Kirat Rai vowel: GCB=V but spacing
		{0xE0041, 0},  // tag character
		{0x4E00, 2},   // CJK ideograph
		{0xFF21, 2},   // fullwidth A
		{0x00E9, 1},   // é
		{0x2764, 1},   // heavy black heart: text by default
		{0x1F600, 2},  // grinning face
		{0x1F1FA, 1},  // regional indicator U
		{0x1F3FB, 2},  // skin tone modifier
		{0x2630, 2},   // trigram: Wide since Unicode 16
		{0x3248, 1},   // circled number on black square: Ambiguous
		{0x10FFFF, 1}, // unassigned
		{0x110000, 0}, // not Unicode
		{-1, 0},
	} {
		if got := Rune(tc.r); got != tc.want {
			t.Errorf("Rune(U+%04X) = %d, want %d", tc.r, got, tc.want)
		}
	}
}

func TestEmojiProperties(t *testing.T) {
	if !EmojiPresentation(0x1F600) || EmojiPresentation(0x2764) || EmojiPresentation('a') {
		t.Error("EmojiPresentation")
	}
	if !EmojiVariation(0x2764) || !EmojiVariation('#') || EmojiVariation('a') || EmojiVariation(0x4E00) {
		t.Error("EmojiVariation")
	}
	if !EmojiModifier(0x1F3FD) || EmojiModifier(0x1F600) {
		t.Error("EmojiModifier")
	}
}

func TestCluster(t *testing.T) {
	for _, tc := range []struct {
		name, s string
		want    int
	}{
		{"empty", "", 0},
		{"ascii", "a", 1},
		{"mark", "é", 1},
		{"cjk", "中", 2},
		{"emoji", "😀", 2},
		{"heart text", "❤", 1},
		{"heart VS16", "❤️", 2},
		{"smiley VS15", "\U0001F600︎", 2}, // no text variation sequence: unchanged
		{"umbrella VS15", "☔︎", 1},        // wide by default, text form asked for
		{"keycap", "1️⃣", 2},
		{"keycap without VS16", "1⃣", 1},
		{"flag", "\U0001F1FA\U0001F1F8", 2},
		{"lone regional indicator", "\U0001F1FA", 1},
		{"skin tone", "\U0001F44B\U0001F3FD", 2},
		{"zwj family", "\U0001F468‍\U0001F469‍\U0001F467", 2},
		{"zwj on text-default base", "❤‍\U0001F525", 2},
		{"VS16 on non-emoji", "a️", 1},
		{"hangul jamo", "각", 2},
		{"control", "\r\n", 0},
	} {
		if got := Cluster(tc.s); got != tc.want {
			t.Errorf("%s: Cluster(%+q) = %d, want %d", tc.name, tc.s, got, tc.want)
		}
		if got := Cluster([]byte(tc.s)); got != tc.want {
			t.Errorf("%s: Cluster([]byte) = %d, want %d", tc.name, got, tc.want)
		}
	}
}

func TestString(t *testing.T) {
	s := "a中\U0001F44B\U0001F3FD❤️ é\U0001F1FA\U0001F1F8"
	if got, want := String(s), 1+2+2+2+1+1+2; got != want {
		t.Errorf("String = %d, want %d", got, want)
	}
	// wcswidth counts every code point: 1+2+2+2+1+0+1+1+0+1+1.
	if got, want := Runes(s), 12; got != want {
		t.Errorf("Runes = %d, want %d", got, want)
	}
	if got := Runes("\xff\xfe"); got != 2 {
		t.Errorf("Runes(invalid) = %d, want 2", got)
	}
}

func FuzzString(f *testing.F) {
	f.Add("a中😀❤️")
	f.Add("\U0001F468‍\U0001F469‍\U0001F467\xff")
	f.Fuzz(func(t *testing.T, s string) {
		w := String(s)
		if w < 0 || w > 2*len(s) {
			t.Fatalf("String(%q) = %d", s, w)
		}
		if b := String([]byte(s)); b != w {
			t.Fatalf("string %d, []byte %d", w, b)
		}
	})
}
