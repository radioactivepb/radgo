package glob

import (
	"errors"
	"io/fs"
	"testing"
	"testing/fstest"
)

// TestStubsFailLoudly checks that every unimplemented function either
// panics or returns an error matching errors.ErrUnsupported, so that no
// stub can give a silent wrong answer. Remove a case when its function is
// written.
func TestStubsFailLoudly(t *testing.T) {
	p := &Pattern{src: "*.go"}
	ig := NewIgnore(nil)
	panics := map[string]func(){
		"QuoteMeta":               func() { QuoteMeta("a*b") },
		"QuoteIgnore":             func() { QuoteIgnore("#a", false) },
		"Pattern.Match":           func() { p.Match("a.go") },
		"Pattern.CouldMatchUnder": func() { p.CouldMatchUnder("a") },
		"Pattern.LiteralPrefix":   func() { p.LiteralPrefix() },
		"Ignore.Match":            func() { ig.Match("a.go", false) },
		"Ignore.Check":            func() { ig.Check("a.go", false) },
		"Ignore.Rules":            func() { ig.Rules() },
		"MustCompile":             func() { MustCompile("*.go", nil) },
	}
	for name, f := range panics {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if r := recover(); r != unimplemented {
					// Must* functions panic with an error instead.
					if err, ok := r.(error); !ok || !errors.Is(err, errors.ErrUnsupported) {
						t.Fatalf("panic = %v, want %q or an error matching errors.ErrUnsupported", r, unimplemented)
					}
				}
			}()
			f()
		})
	}

	fsys := fstest.MapFS{"a.go": {Data: []byte("package a\n")}}
	walk := func(string, fs.DirEntry, error) error { return nil }
	errs := map[string]func() error{
		"Compile":         func() error { _, err := Compile("*.go", nil); return err },
		"Match":           func() error { _, err := Match("*.go", "a.go"); return err },
		"Glob":            func() error { _, err := Glob(fsys, "*.go"); return err },
		"Expand":          func() error { _, err := Expand("{a,b}", nil); return err },
		"LoadIgnore":      func() error { _, err := LoadIgnore(fsys, nil); return err },
		"Pattern.Glob":    func() error { _, err := p.Glob(fsys); return err },
		"Pattern.WalkDir": func() error { return p.WalkDir(fsys, ".", walk) },
		"Ignore.AddFS":    func() error { return ig.AddFS(fsys) },
		"Ignore.AddFile":  func() error { return ig.AddFile("", ".gitignore", []byte("*.o\n")) },
		"Ignore.AddLines": func() error { return ig.AddLines("", "*.o") },
		"Ignore.WalkDir":  func() error { return ig.WalkDir(fsys, ".", walk) },
	}
	for name, f := range errs {
		t.Run(name, func(t *testing.T) {
			if err := f(); !errors.Is(err, errors.ErrUnsupported) {
				t.Fatalf("err = %v, want one matching errors.ErrUnsupported", err)
			}
		})
	}
}
