package purego

import (
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// cgoAllowed are the only files that may import "C" outside tests, each
// with its reason. Each is built only with CGO_ENABLED=1.
var cgoAllowed = []string{
	// A program built with cgo (go test -race, or its own C code) cannot
	// also load sys/ffi's fake cgo, so the real one takes its place.
	"radlib/sys/ffi/dynlink/cgo_linux.go",
}

// The graph above is what one platform selects. This reads every Go file of
// the module whatever its build constraints, so an import that only another
// platform or tag would build is found too. It returns what is wrong.
func checkSource(root, module string, std func(string) bool, cgo []string) ([]string, error) {
	var bad []string
	// Left behind, they would let a build use code from outside.
	for _, name := range []string{"vendor", "go.work", "go.sum"} {
		if _, err := os.Lstat(filepath.Join(root, name)); err == nil {
			bad = append(bad, name+": the module has no dependencies, so it must not exist")
		}
	}
	err := filepath.WalkDir(root, func(file string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		rel, err := filepath.Rel(root, file)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if file == root {
				return nil
			}
			// What the go tool skips, and other modules.
			if name == "testdata" || name == "vendor" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
				return filepath.SkipDir
			}
			if _, err := os.Stat(filepath.Join(file, "go.mod")); err == nil {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
			return nil
		}
		test := strings.HasSuffix(name, "_test.go")
		switch path.Ext(name) {
		case ".go":
		case ".c", ".cc", ".cpp", ".cxx", ".h", ".hpp", ".m", ".swift", ".f", ".syso", ".o", ".a", ".so", ".dll", ".dylib":
			bad = append(bad, rel+": C source or a built object")
			return nil
		default:
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, spec := range f.Imports {
			imp, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}
			switch {
			case imp == "C":
				if !test && !slices.Contains(cgo, rel) {
					bad = append(bad, rel+": imports \"C\" outside a test")
				}
			case imp == module || strings.HasPrefix(imp, module+"/"):
			case !std(imp):
				bad = append(bad, fmt.Sprintf("%s: imports %s, which is neither the standard library nor this module", rel, imp))
			}
		}
		return nil
	})
	return bad, err
}

// stdlib reports whether an import path is a package of the Go in use,
// for any platform.
func stdlib(t *testing.T) func(string) bool {
	t.Helper()
	out, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(strings.TrimSpace(string(out)), "src")
	return func(imp string) bool {
		s, err := os.Stat(filepath.Join(src, filepath.FromSlash(imp)))
		return err == nil && s.IsDir()
	}
}

func TestProductionSource(t *testing.T) {
	root := filepath.Join("..", "..")
	bad, err := checkSource(root, "git.radon.win/radon/radgo", stdlib(t), cgoAllowed)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range bad {
		t.Error(b)
	}
	// An entry for a file that is gone would allow its return.
	for _, name := range cgoAllowed {
		if _, err := os.Stat(filepath.Join(root, name)); err != nil {
			t.Errorf("cgoAllowed: %v", err)
		}
	}
}

func TestSourceFixtures(t *testing.T) {
	const external = "package app\n\nimport _ \"example.invalid/lib\"\n"
	const cgo = "package app\n\nimport \"C\"\n"
	for _, tc := range []struct{ name, file, source, want string }{
		{"clean", "a.go", "package app\n\nimport (\n\t_ \"fmt\"\n\t_ \"log/syslog\"\n\t_ \"syscall/js\"\n\t_ \"example.invalid/app/x\"\n)\n", ""},
		{"other platform", "a_plan9.go", external, "imports example.invalid/lib"},
		{"custom tag", "a.go", "//go:build never\n\n" + external, "imports example.invalid/lib"},
		{"external in a test", "a_test.go", external, "imports example.invalid/lib"},
		{"cgo behind a tag", "a.go", "//go:build cgo\n\n" + cgo, "imports \"C\""},
		{"cgo in a test", "a_test.go", cgo, ""},
		{"allowed cgo", "ok/cgo.go", cgo, ""},
		{"object", "a.syso", "x", "built object"},
		{"vendor", "vendor/modules.txt", "x", "vendor: "},
		{"go.sum", "go.sum", "x", "go.sum: "},
		{"testdata", "testdata/a.go", external, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			file := filepath.Join(dir, filepath.FromSlash(tc.file))
			if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, []byte(tc.source), 0o600); err != nil {
				t.Fatal(err)
			}
			bad, err := checkSource(dir, "example.invalid/app", stdlib(t), []string{"ok/cgo.go"})
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(bad, "\n"); (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) {
				t.Errorf("checkSource = %q, want %q", got, tc.want)
			}
		})
	}
}
