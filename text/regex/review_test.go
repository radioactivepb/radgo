package regex

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"
)

// With u or v, a lastIndex in the middle of a surrogate pair means the
// code point that contains it, as in V8 and JavaScriptCore.
func TestLastIndexInsideSurrogatePair(t *testing.T) {
	in := utf16.Encode([]rune("😀x"))
	for _, c := range []struct {
		pat, flags string
		last       int
		want       []int
	}{
		{`.`, "ug", 1, []int{0, 2}},
		{`.`, "vy", 1, []int{0, 2}},
		{``, "uy", 1, []int{0, 0}},
		{`x`, "uy", 1, nil},
		{`\ude00`, "ug", 1, nil},
		{`.`, "g", 1, []int{1, 2}},  // code units: the lone trail surrogate
		{`.`, "ug", 2, []int{2, 3}}, // already on a boundary
	} {
		m, err := MustCompile(c.pat, c.flags).ExecUTF16(in, c.last)
		if err != nil {
			t.Fatal(err)
		}
		var got []int
		if m != nil {
			got = m.Groups
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("/%s/%s from %d: got %v, want %v", c.pat, c.flags, c.last, got, c.want)
		}
	}
}

// \k is an identity escape only in a pattern with no named groups, in a
// class as well as outside one.
func TestClassEscapeKWithNamedGroups(t *testing.T) {
	for pat, ok := range map[string]bool{
		`[\k]`:         true,
		`\k`:           true,
		`(?<n>a)[\k]`:  false,
		`[\k](?<n>a)`:  false,
		`(?<n>a)\k`:    false,
		`(?<n>a)[\c]`:  true,
		`(?<n>a)\k<n>`: true,
	} {
		if _, err := Compile(pat, ""); (err == nil) != ok {
			t.Errorf("/%s/: err = %v, want ok = %v", pat, err, ok)
		}
	}
}

// Nothing a pattern or an input can do may run the goroutine out of
// stack, which Go cannot recover from.
func TestStackLimits(t *testing.T) {
	a := make([]uint16, 1<<22)
	for i := range a {
		a[i] = 'a'
	}
	// Repeated groups recurse once per iteration and give up cleanly.
	for _, pat := range []string{`(?:a|b)*c`, `(a)*c`, `(?:ab|a)*?$`, `(?:(?:a|b){1000}){1000}c`} {
		if _, err := MustCompile(pat, "y").ExecUTF16(a, 0); err != ErrStackLimit {
			t.Errorf("/%s/: err = %v, want ErrStackLimit", pat, err)
		}
	}
	// The same patterns still work on inputs of a sensible size.
	if m, err := MustCompile(`(?:a|b)*c`, "y").ExecUTF16(append(a[:100000:100000], 'c'), 0); err != nil || m == nil || m.End() != 100001 {
		t.Errorf("(?:a|b)*c on 100000 characters: %v, %v", m, err)
	}
	// Single-character repeats and long literals do not recurse at all.
	for _, pat := range []string{`a*$`, `[^b]*?$`, `.*$`, strings.Repeat("a", len(a))} {
		if m, err := MustCompile(pat, "y").ExecUTF16(a, 0); err != nil || m == nil || m.End() != len(a) {
			t.Errorf("/%.10s/: %v, %v", pat, m, err)
		}
	}
	// Patterns too deep or too large to match safely do not compile.
	var se *SyntaxError
	for _, pat := range []string{
		strings.Repeat("(", 1<<20) + strings.Repeat(")", 1<<20),
		strings.Repeat("(?=", 1<<20) + strings.Repeat(")", 1<<20),
		strings.Repeat("(a)?", 1<<20),
		strings.Repeat(`\b`, 1<<20),
	} {
		if _, err := Compile(pat, ""); !errors.As(err, &se) {
			t.Errorf("/%.10s.../: err = %v, want a SyntaxError", pat, err)
		}
	}
	if _, err := Compile(strings.Repeat("[a", 1<<20)+strings.Repeat("]", 1<<20), "v"); !errors.As(err, &se) {
		t.Errorf("nested classes: err = %v, want a SyntaxError", err)
	}
	// Wide is fine: alternatives are tried in turn, not nested.
	if re, err := Compile(strings.Repeat("b|", 1<<20)+"a", ""); err != nil || !re.MatchString("a") {
		t.Errorf("wide alternation: %v", err)
	}
}
