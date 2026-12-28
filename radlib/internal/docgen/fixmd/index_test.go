package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Every package that an app can import is in the index of its library.
func TestPackageIndex(t *testing.T) {
	root := filepath.Join("..", "..", "..", "..")
	for _, lib := range []string{"radlib", "radui"} {
		index, err := os.ReadFile(filepath.Join(root, lib, "docs", "PACKAGES.md"))
		if err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(root, lib)
		err = filepath.WalkDir(dir, func(path string, e fs.DirEntry, err error) error {
			if err != nil || !e.IsDir() || path == dir {
				return err
			}
			if slices.Contains([]string{"internal", "testdata", "examples", "apps"}, e.Name()) {
				return fs.SkipDir
			}
			files, err := filepath.Glob(filepath.Join(path, "*.go"))
			if err != nil || !slices.ContainsFunc(files, func(f string) bool { return !strings.HasSuffix(f, "_test.go") }) {
				return err
			}
			pkg, err := filepath.Rel(dir, path)
			if pkg = filepath.ToSlash(pkg); err == nil && !strings.Contains(string(index), "| [`"+pkg+"`](../"+pkg+") |") {
				t.Errorf("%s/docs/PACKAGES.md has no line for %s", lib, pkg)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
