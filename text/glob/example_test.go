package glob_test

import (
	"fmt"
	"io/fs"
	"testing/fstest"

	"git.radon.win/radon/radlib-go/text/glob"
)

// The examples have no Output comments while the package is a sketch.

func ExampleCompile() {
	p, err := glob.Compile("src/**/*.{go,s}", nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, name := range []string{"src/x.go", "src/a/b/y.s", "src/a/z.c", "lib/x.go"} {
		fmt.Println(name, p.Match(name))
	}
}

func ExampleCompile_options() {
	// Shell-like matching for a case-insensitive file system.
	p := glob.MustCompile("*.JPG", &glob.Options{IgnoreCase: true, ExplicitDot: true})
	fmt.Println(p.Match("photo.jpg"), p.Match(".hidden.jpg"))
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
}

func ExampleExpand() {
	alts, err := glob.Expand("a{b,c{d,e}}f", nil)
	fmt.Println(alts, err)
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
}

func ExampleIgnore_WalkDir() {
	fsys := fstest.MapFS{
		".gitignore":     {Data: []byte("*.log\n")},
		"app/main.go":    {},
		"app/debug.log":  {},
		"app/.gitignore": {Data: []byte("gen/\n")},
		"app/gen/z.go":   {},
	}
	err := (*glob.Ignore)(nil).WalkDir(fsys, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fmt.Println(path)
		return nil
	})
	if err != nil {
		fmt.Println(err)
	}
}
