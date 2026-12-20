package glob_test

import (
	"fmt"
	"io/fs"
	"testing/fstest"

	"git.radon.win/radon/radgo/radlib/internal/sketch/text/glob"
)

// While the package is a sketch the examples have no "Output:" line, so
// they compile but do not run. Each states the output it will print.

func ExampleCompile() {
	p, err := glob.Compile("src/**/*.{go,s}", nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, name := range []string{"src/x.go", "src/a/b/y.s", "src/a/z.c", "lib/x.go"} {
		fmt.Println(name, p.Match(name))
	}
	// Expected output:
	// src/x.go true
	// src/a/b/y.s true
	// src/a/z.c false
	// lib/x.go false
}

func ExampleCompile_options() {
	// Shell-like matching for a case-insensitive file system.
	p := glob.MustCompile("*.JPG", &glob.Options{IgnoreCase: true, ExplicitDot: true})
	fmt.Println(p.Match("photo.jpg"), p.Match(".hidden.jpg"))
	// Expected output:
	// true false
}

func ExampleCompile_error() {
	_, err := glob.Compile("a[bc", nil)
	fmt.Println(err)
	// Expected output:
	// glob: unclosed '[' at offset 1 in "a[bc"
}

func ExampleGlob() {
	fsys := fstest.MapFS{
		"a/x.go":     {},
		"a/b/y.go":   {},
		"a/b/c.txt":  {},
		".cfg/z.go":  {},
		"vendor/v.s": {},
	}
	matches, err := glob.Glob(fsys, "**/*.go")
	fmt.Println(matches, err)
	// Expected output:
	// [.cfg/z.go a/b/y.go a/x.go] <nil>
}

func ExampleExpand() {
	alts, err := glob.Expand("a{b,c{d,e}}f", nil)
	fmt.Println(alts, err)
	// Expected output:
	// [abf acdf acef] <nil>
}

func ExampleIgnore() {
	ig := glob.NewIgnore(nil)
	if err := ig.AddFile("", ".gitignore", []byte("*.o\n/build/\n!keep.o\n")); err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(ig.Match("x.o", false), ig.Match("keep.o", false), ig.Match("build/a.txt", false))
	r := ig.Check("src/keep.o", false)
	fmt.Println(r.Ignored, r.Rule.Source, r.Rule.Line, r.Rule.Pattern)
	r = ig.Check("build/a.txt", false)
	fmt.Println(r.Ignored, r.ExcludedDir, r.Rule.Pattern)
	// Expected output:
	// true false true
	// false .gitignore 3 !keep.o
	// true build /build/
}

func ExampleIgnore_WalkDir() {
	fsys := fstest.MapFS{
		".gitignore":     {Data: []byte("*.log\n")},
		"app/main.go":    {},
		"app/debug.log":  {},
		"app/.gitignore": {Data: []byte("gen/\n")},
		"app/gen/z.go":   {},
	}
	var ig glob.Ignore // the zero Ignore: no rules of its own, default options
	err := ig.WalkDir(fsys, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fmt.Println(path)
		return nil
	})
	if err != nil {
		fmt.Println(err)
	}
	// Expected output:
	// .
	// .gitignore
	// app
	// app/.gitignore
	// app/main.go
}

// Files to search: the Go files of a tree, minus what .gitignore files
// exclude, without entering directories that cannot hold a match.
func Example_filesToSearch() {
	fsys := fstest.MapFS{
		".gitignore":        {Data: []byte("/vendor/\n*_gen.go\n")},
		"cmd/tool/main.go":  {},
		"cmd/tool/api.go":   {},
		"cmd/tool/x_gen.go": {},
		"docs/guide.md":     {},
		"vendor/lib/lib.go": {},
	}
	p := glob.MustCompile("cmd/**/*.go", nil)
	var ig glob.Ignore
	err := ig.WalkDir(fsys, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != "." && !p.CouldMatchUnder(path) {
				return fs.SkipDir // "docs" cannot hold a match
			}
			return nil
		}
		if p.Match(path) {
			fmt.Println(path)
		}
		return nil
	})
	if err != nil {
		fmt.Println(err)
	}
	// Expected output:
	// cmd/tool/api.go
	// cmd/tool/main.go
}

func ExampleQuoteIgnore() {
	fmt.Println(glob.QuoteIgnore("notes/#draft [1].txt", false))
	fmt.Println(glob.QuoteIgnore("out", true))
	// Expected output:
	// /notes/#draft \[1].txt
	// /out/
}
