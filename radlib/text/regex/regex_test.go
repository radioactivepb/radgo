package regex

import (
	"strings"
	"testing"
)

type tcase struct {
	pat, flags, in string
	want           []string // nil = no match; "\x00" marks an undefined group
}

const U = "\x00"

var cases = []tcase{
	{`a+`, ``, `baaac`, []string{"aaa"}},
	{`a+?`, ``, `baaac`, []string{"a"}},
	{`(a)|b`, ``, `b`, []string{"b", U}},
	{`(z)((a+)?(b+)?(c))*`, ``, `zaacbbbcac`, []string{"zaacbbbcac", "z", "ac", "a", U, "c"}},
	{`(a*)*`, ``, `b`, []string{"", U}},
	{`(a*)b\1+`, ``, `baaaac`, []string{"b", ""}},
	{`(?=(a+))`, ``, `baaabac`, []string{"", "aaa"}},
	{`(?=(a+))a*b\1`, ``, `baaabac`, []string{"aba", "a"}},
	{`(.*?)a(?!(a+)b\2c)\2(.*)`, ``, `baaabaac`, []string{"baaabaac", "ba", U, "abaac"}},
	{`(?<=\$)\d+(\.\d*)?`, ``, `cost $10.53`, []string{"10.53", ".53"}},
	{`(?<!\$)\b\d+`, ``, `$10 20`, []string{"20"}},
	{`(?<=(\d+)(\d+))$`, ``, `1053`, []string{"", "1", "053"}},
	{`(?<=\1(a))b`, ``, `aab`, []string{"b", "a"}},
	{`(?<year>\d{4})-(?<month>\d{2})`, ``, `on 2024-05-01`, []string{"2024-05", "2024", "05"}},
	{`(?<a>x)|(?<a>y)`, ``, `y`, []string{"y", U, "y"}},
	{`(?:(?<a>x)|(?<a>y))\k<a>`, ``, `yy`, []string{"yy", U, "y"}},
	{`^abc$`, `m`, "x\nabc\ny", []string{"abc"}},
	{`^abc$`, ``, "x\nabc\ny", nil},
	{`a.c`, ``, "a\nc", nil},
	{`a.c`, `s`, "a\nc", []string{"a\nc"}},
	{`ABC`, `i`, `xabcx`, []string{"abc"}},
	{`[a-z]+`, `i`, `XYZ`, []string{"XYZ"}},
	{`\u017f`, `i`, `s`, nil},
	{`\u017f`, `iu`, `s`, []string{"s"}},
	{`\w`, `iu`, "\u017f", []string{"\u017f"}},
	{`\w`, `i`, "\u017f", nil},
	{`\u00df`, `i`, `SS`, nil},
	{`\u212a`, `i`, `k`, nil},
	{`\u212a`, `iu`, `k`, []string{"k"}},
	{`^.$`, ``, "\U0001f600", nil},
	{`^.$`, `u`, "\U0001f600", []string{"\U0001f600"}},
	{`^..$`, ``, "\U0001f600", []string{"\U0001f600"}},
	{`\u{1F600}`, `u`, "x\U0001f600", []string{"\U0001f600"}},
	{`\p{Script=Greek}+`, `u`, "abc \u03b1\u03b2\u03b3", []string{"\u03b1\u03b2\u03b3"}},
	{`\p{Lu}`, `u`, "abcD", []string{"D"}},
	{`\P{L}+`, `u`, "ab12cd", []string{"12"}},
	{`[\p{L}--[a-z]]+`, `v`, "abcDEF", []string{"DEF"}},
	{`[\p{ASCII}&&\p{L}]+`, `v`, "12ab", []string{"ab"}},
	{`[\q{abc|d}x]+`, `v`, "zabcdx", []string{"abcdx"}},
	{`\bfoo\b`, ``, `a foo b`, []string{"foo"}},
	{`\Bfoo`, ``, `afoo`, []string{"foo"}},
	{`a{2,3}`, ``, `aaaa`, []string{"aaa"}},
	{`a{2,}?`, ``, `aaaa`, []string{"aa"}},
	{`a{,2}`, ``, `a{,2}`, []string{"a{,2}"}},
	{`x{`, ``, `x{`, []string{"x{"}},
	{`]`, ``, `]`, []string{"]"}},
	{`\1(a)`, ``, `aa`, []string{"a", "a"}},
	{`\8`, ``, `8`, []string{"8"}},
	{`\101`, ``, `A`, []string{"A"}},
	{`[\101]`, ``, `A`, []string{"A"}},
	{`\c`, ``, `\c`, []string{"\\c"}},
	{`[\c_]`, ``, "\x1f", []string{"\x1f"}},
	{`\k`, ``, `k`, []string{"k"}},
	{`[\d-x]+`, ``, `1-x`, []string{"1-x"}},
	{`(?i:a)b`, ``, `Ab`, []string{"Ab"}},
	{`(?i:a)b`, ``, `AB`, nil},
	{`(?-i:a)b`, `i`, `aB`, []string{"aB"}},
	{`(?m:^b)`, ``, "a\nb", []string{"b"}},
	{`(a)|(b)`, `d`, `b`, []string{"b", U, "b"}},
	{`(?:)`, ``, `x`, []string{""}},
	{`a|ab`, ``, `abc`, []string{"a"}},
	{`((a)|b)+`, ``, `ab`, []string{"ab", "b", U}},
	{`(a|ab)(c|bcd)(d*)`, ``, `abcd`, []string{"abcd", "a", "bcd", ""}},
	{`[^]`, ``, "\n", []string{"\n"}},
	{`[]`, ``, "a", nil},
	{`\s+`, ``, "a \u00a0\ufeff\u3000b", []string{" \u00a0\ufeff\u3000"}},
	{`\0`, ``, "\x00", []string{"\x00"}},
	{"(?<\U0001d49c>.)", `u`, "x", []string{"x", "x"}},
	{`(?<\u{1d49c}>.)`, ``, "x", []string{"x", "x"}},
	{`^(?:(?=(a))a)*$`, ``, "aa", []string{"aa", "a"}},
	{`(?!(a))\1b`, ``, "b", []string{"b", U}},
	{`[\u{1F600}-\u{1F64F}]`, `u`, "\U0001f603", []string{"\U0001f603"}},
	{`\p{RGI_Emoji}`, `v`, "x", nil},
	// Properties of strings: the longest sequence wins.
	{`^\p{RGI_Emoji}$`, `v`, "\U0001F468\u200D\U0001F469\u200D\U0001F467", []string{"\U0001F468\u200D\U0001F469\u200D\U0001F467"}},
	{`\p{RGI_Emoji}`, `v`, "x\U0001F1FA\U0001F1F8y", []string{"\U0001F1FA\U0001F1F8"}},
	{`\p{RGI_Emoji_Flag_Sequence}`, `v`, "\U0001F1FA", nil},
	{`\p{Emoji_Keycap_Sequence}`, `v`, "1#\uFE0F\u20E3", []string{"#\uFE0F\u20E3"}},
	{`[\p{RGI_Emoji}--\p{RGI_Emoji_ZWJ_Sequence}]`, `v`, "\U0001F468\u200D\U0001F469", []string{"\U0001F468"}},
	{`\p{RGI_Emoji}+`, `v`, "\U0001F44D\U0001F3FD\u2764\uFE0F!", []string{"\U0001F44D\U0001F3FD\u2764\uFE0F"}},
	{`(?<=\p{RGI_Emoji})x`, `v`, "\U0001F1FA\U0001F1F8x", []string{"x"}},
	{`[\q{}a]`, `v`, "b", []string{""}},
	{`[\q{}a]`, `v`, "a", []string{"a"}},
	{`[\p{L}&&\p{Lu}]`, `iv`, "a", []string{"a"}},
	{`[\p{ASCII}--[a-z]]`, `iv`, "K", nil},
	{`\P{Lu}`, `iv`, "Bb1", []string{"1"}},
	{`\W`, `iu`, "s\u017fK\u212a!", []string{"!"}},
}

func TestCases(t *testing.T) {
	for _, c := range cases {
		re, err := Compile(c.pat, c.flags)
		if err != nil {
			t.Errorf("/%s/%s: %v", c.pat, c.flags, err)
			continue
		}
		loc := re.FindStringSubmatchIndex(c.in)
		if c.want == nil {
			if loc != nil {
				t.Errorf("/%s/%s on %q: matched %q, want no match", c.pat, c.flags, c.in, c.in[loc[0]:loc[1]])
			}
			continue
		}
		if loc == nil {
			t.Errorf("/%s/%s on %q: no match, want %q", c.pat, c.flags, c.in, c.want)
			continue
		}
		var got []string
		for k := 0; k < len(loc); k += 2 {
			if loc[k] < 0 {
				got = append(got, U)
			} else {
				got = append(got, c.in[loc[k]:loc[k+1]])
			}
		}
		if strings.Join(got, "|") != strings.Join(c.want, "|") {
			t.Errorf("/%s/%s on %q = %q, want %q", c.pat, c.flags, c.in, got, c.want)
		}
	}
}

var syntaxErrors = []struct{ pat, flags string }{
	{`(`, ``}, {`)`, ``}, {`[`, ``}, {`*`, ``}, {`a**`, ``}, {`{1}`, ``}, {`a{2,1}`, ``},
	{`\u{110000}`, `u`}, {`\c`, `u`}, {`]`, `u`}, {`{`, `u`}, {`\1`, `u`}, {`(?<a>x)(?<a>y)`, ``},
	{`\k<b>(?<a>x)`, ``}, {`\p{Foo}`, `u`}, {`[a-\d]`, `u`}, {`[z-a]`, ``}, {`(?<=a)+`, ``},
	{`(?=a)+`, `u`}, {`[a&&&b]`, `v`}, {`[(]`, `v`}, {`[a--]`, `v`}, {`(?ii:a)`, ``}, {`(?-:a)`, ``},
	{`(?x:a)`, ``}, {`\P{RGI_Emoji}`, `v`}, {`[^\p{RGI_Emoji}]`, `v`}, {`\p{RGI_Emoji}`, `u`}, {`[a-z--b]`, `v`}, {`[^\q{ab}--a]`, `v`}, {`[a&&]`, `v`}, {`a`, `uv`}, {`a`, `gg`}, {`a`, `z`},
}

func TestSyntaxErrors(t *testing.T) {
	for _, c := range syntaxErrors {
		if _, err := Compile(c.pat, c.flags); err == nil {
			t.Errorf("/%s/%s compiled, want SyntaxError", c.pat, c.flags)
		}
	}
}

func TestExecFlags(t *testing.T) {
	re := MustCompile(`a`, "g")
	in := []uint16{'a', 'b', 'a'}
	m, _ := re.ExecUTF16(in, 1)
	if m == nil || m.Index() != 2 {
		t.Fatalf("global exec from 1 = %v", m)
	}
	re = MustCompile(`a`, "y")
	if m, _ := re.ExecUTF16(in, 1); m != nil {
		t.Fatal("sticky matched away from lastIndex")
	}
	all := MustCompile(`\d*`, "").FindAllStringSubmatchIndex("a12b", -1)
	if len(all) != 4 {
		t.Errorf("FindAll = %v", all)
	}
	m, _ = MustCompile(`(?<y>\d+)`, "").ExecUTF16([]uint16{'x', '4', '2'}, 0)
	if s, e := m.Named("y"); s != 1 || e != 3 {
		t.Errorf("Named = %d, %d", s, e)
	}
}

func TestBacktrackLimit(t *testing.T) {
	re := MustCompile(`(a+)+b`, "")
	re.BacktrackLimit = 100000
	in := make([]uint16, 30)
	for i := range in {
		in[i] = 'a'
	}
	if _, err := re.ExecUTF16(in, 0); err != ErrBacktrackLimit {
		t.Errorf("err = %v, want ErrBacktrackLimit", err)
	}
}

func TestLongInput(t *testing.T) {
	s := strings.Repeat("x", 1<<20) + "y"
	if loc := MustCompile(`x*y`, "").FindStringIndex(s); loc == nil || loc[1] != len(s) {
		t.Error("x*y on long input")
	}
}

func FuzzCompile(f *testing.F) {
	f.Add(`(?<a>x)|[\p{L}--a]\k<a>`, "v", "xyz")
	f.Add(`(a*)*b\1`, "i", "aab")
	f.Fuzz(func(t *testing.T, pat, flags, in string) {
		if len(flags) > 4 {
			return
		}
		re, err := Compile(pat, flags)
		if err != nil {
			return
		}
		re.BacktrackLimit = 20000
		re.FindStringSubmatchIndex(in)
	})
}
