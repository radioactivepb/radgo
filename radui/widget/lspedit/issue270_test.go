package lspedit

import "testing"

func TestRowDetail(t *testing.T) {
	for _, c := range []struct{ label, detail, want string }{
		// gopls: the signature twice.
		{"(a ...any) (n int, err error)", "func(a ...any) (n int, err error)", "(a ...any) (n int, err error)"},
		// clangd: parameters and return type.
		{"(int x)", "int", "(int x) int"},
		{"", "string", "string"},
		{" (from \"fmt\")", "func()", "(from \"fmt\") func()"},
		{"(x int)", "", "(x int)"},
	} {
		if got := rowDetail(c.label, c.detail); got != c.want {
			t.Errorf("rowDetail(%q, %q) = %q, want %q", c.label, c.detail, got, c.want)
		}
	}
}
