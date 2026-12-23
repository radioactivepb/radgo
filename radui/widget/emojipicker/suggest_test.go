package emojipicker

import (
	"slices"
	"strings"
	"testing"
)

func TestShortcodeAt(t *testing.T) {
	for _, c := range []struct {
		text  string
		caret int
		start int
		pre   string
	}{
		{":thu", 4, 0, "thu"},
		{"hi :thu", 7, 3, "thu"},
		{"hi :thu there", 7, 3, "thu"},
		{"(:+1", 4, 1, "+1"},
		{":t", 2, 0, "t"},
		{":", 1, -1, ""},
		{":t", 1, -1, ""}, // one letter before the caret
		{"12:30", 5, -1, ""},
		{"a:bc", 4, -1, ""},
		{"http://ab", 9, -1, ""},
		{"::ab", 4, -1, ""},
		{"thu", 3, -1, ""},
		{":Thu", 4, -1, ""},
		{":thu", 9, -1, ""},
		{":thu", -1, -1, ""},
		{"é:sm", len("é:sm"), -1, ""},
		{"NOTE:sm", 7, -1, ""},
		{"10AM:ok", 7, -1, ""},
		{"время:he", len("время:he"), -1, ""},
		{"«:sm", len("«:sm"), len("«"), "sm"},
		{"a_:sm", 5, 2, "sm"},
		{"cafe\u0301:sm", len("cafe\u0301:sm"), -1, ""},
		{"x\u00B2:sm", len("x\u00B2:sm"), -1, ""},
		{"\u65E5\u672C\u8A9E:sm", len("\u65E5\u672C\u8A9E:sm"), len("\u65E5\u672C\u8A9E"), "sm"},
		{"\u0301:sm", len("\u0301:sm"), 2, "sm"},
		{"\u30B3\u30FC\u30D2\u30FC:co", len("\u30B3\u30FC\u30D2\u30FC:co"), len("\u30B3\u30FC\u30D2\u30FC"), "co"},
		{"\uFF7A\uFF70:co", len("\uFF7A\uFF70:co"), len("\uFF7A\uFF70"), "co"},
	} {
		start, pre := shortcodeAt(c.text, c.caret)
		if c.pre == "t" { // fewer than two letters
			c.start, c.pre = -1, ""
		}
		if start != c.start || pre != c.pre {
			t.Errorf("shortcodeAt(%q, %d) = %d, %q; want %d, %q", c.text, c.caret, start, pre, c.start, c.pre)
		}
	}
}

func TestSuggest(t *testing.T) {
	sug := Suggest(nil)
	got := sug("ok :thumbsu", len("ok :thumbsu"))
	if len(got) == 0 {
		t.Fatal("no suggestions")
	}
	s := got[0]
	if s.Insert != "\U0001F44D" || s.Start != 3 || s.End != len("ok :thumbsu") || !strings.Contains(s.Text, ":thumbsup:") || s.Detail != "thumbs up" {
		t.Fatalf("%+v", s)
	}
	if n := len(sug(":s", 2)); n != 0 {
		t.Fatalf("one letter: %d rows", n)
	}
	if n := len(sug(":sm", 3)); n == 0 || n > maxSuggest {
		t.Fatalf(":sm: %d rows", n)
	}
	if sug("12:30", 5) != nil {
		t.Fatal("a time completed")
	}
}

func TestSuggestOrder(t *testing.T) {
	sug := Suggest(nil)
	codes := func(text string) []string {
		var out []string
		for _, s := range sug(text, len(text)) {
			_, code, _ := strings.Cut(s.Text, "  :")
			out = append(out, strings.TrimSuffix(code, ":"))
		}
		return out
	}
	// Byte order would offer thumbs down first (#165).
	if got := codes(":thu"); !slices.Equal(got, []string{"thumbsup", "thumbsdown"}) {
		t.Errorf(":thu: %v", got)
	}
	// What was typed comes first, though smiley's emoji stands before it.
	if got := codes(":smile"); len(got) < 2 || got[0] != "smile" || got[1] != "smiley" {
		t.Errorf(":smile: %v", got)
	}
	// The cut to maxSuggest comes after the sort, and common emoji stay
	// in it: in the picker's order alone, heart is far down.
	if got := codes(":sm"); len(got) != maxSuggest || !slices.Equal(got[:3], []string{"smile", "smirk", "smiley"}) {
		t.Errorf(":sm: %v", got)
	}
	if got := codes(":hea"); len(got) != maxSuggest || got[0] != "heart" {
		t.Errorf(":hea: %v", got)
	}
}

func FuzzSuggest(f *testing.F) {
	f.Add("hi :thu", 7)
	f.Add("12:30", 5)
	f.Add(":\xff\xfe", 3)
	sug := Suggest(nil)
	f.Fuzz(func(t *testing.T, text string, caret int) {
		for _, s := range sug(text, caret) {
			if s.Start < 0 || s.End != caret || s.Start >= s.End || s.End > len(text) || text[s.Start] != ':' || s.Insert == "" {
				t.Fatalf("%q at %d: %+v", text, caret, s)
			}
		}
	})
}
