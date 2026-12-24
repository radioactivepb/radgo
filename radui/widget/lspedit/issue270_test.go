package lspedit

import "testing"

func TestRowDetail(t *testing.T) {
	for _, c := range []struct{ label, detail, want string }{
		// gopls: the signature twice.
		{"(a ...any) (n int, err error)", "func(a ...any) (n int, err error)", "(a ...any) (n int, err error)"},
		// clangd: parameters and return type.
		{"(int x)", "int", "(int x) int"},
		{"", "string", "string"},
		// gopls adds the import: the path stays.
		{"(a int) *sub.S", "func(a int) *sub.S (from \"example.com/m/sub\")", "(a int) *sub.S (from \"example.com/m/sub\")"},
		{"struct{...}", "struct{...} (from \"example.com/m/sub\")", "struct{...} (from \"example.com/m/sub\")"},
		{"(x float64) float64", "func (from \"math\")", "(x float64) float64 (from \"math\")"},
		{" int", "int", "int"},
		// A type that happens to hold the parameters stays.
		{"()", "std::function<void ()>", "() std::function<void ()>"},
		{"(int)", "void (*)(int)", "(int) void (*)(int)"},
		{" T", "Type", "T Type"},
		{"(x int)", "", "(x int)"},
	} {
		if got := rowDetail(c.label, c.detail); got != c.want {
			t.Errorf("rowDetail(%q, %q) = %q, want %q", c.label, c.detail, got, c.want)
		}
	}
}
