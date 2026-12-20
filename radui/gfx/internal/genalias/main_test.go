package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestGenerateOrderIndependent checks that the output does not depend
// on the order of declarations or on the files that hold them.
func TestGenerateOrderIndependent(t *testing.T) {
	decls := []string{
		"// Zeta is a var.\nvar Zeta = 1",
		"// Alpha is a var.\nvar Alpha = 2",
		"var (\n\t// Mid is a var.\n\tMid = 3\n\thidden = 4\n)",
		"const (\n\tZCap = iota\n\tACap\n)",
		"// One is a const.\nconst One = 1",
		"const (\n\tMJoin = iota\n\tBJoin\n)",
		"// Point is a type.\ntype Point struct{ X int }",
		"// Box is a type.\ntype Box struct{ W int }",
		"// Zoom does nothing.\nfunc Zoom(k int) int { return k }",
		"// Add does nothing.\nfunc Add(a, b int) int { return a + b }",
	}
	write := func(files [][]string) string {
		dir := t.TempDir()
		for i, ds := range files {
			src := "package gfx\n\n" + strings.Join(ds, "\n\n") + "\n"
			if err := os.WriteFile(filepath.Join(dir, string(rune('a'+i))+".go"), []byte(src), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}
	rev := make([]string, len(decls))
	for i, d := range decls {
		rev[len(decls)-1-i] = d
	}
	layouts := [][][]string{
		{decls},
		{rev},
		{rev[:4], rev[4:]},
		{decls[5:], decls[:5]},
	}
	var want []byte
	for i, l := range layouts {
		got, err := generate(write(l))
		if err != nil {
			t.Fatalf("layout %d: %v", i, err)
		}
		if i == 0 {
			want = got
			continue
		}
		if !bytes.Equal(got, want) {
			t.Errorf("layout %d output differs:\n%s\nwant:\n%s", i, got, want)
		}
	}
	s := string(want)
	last := -1
	for _, w := range []string{"type Box", "type Point", "MJoin =", "One =", "ZCap =", "var Alpha", "var Mid", "var Zeta", "func Add", "func Zoom"} {
		k := strings.Index(s, w)
		if k < 0 {
			t.Fatalf("output lacks %q:\n%s", w, s)
		}
		if k < last {
			t.Errorf("%q is out of order:\n%s", w, s)
		}
		last = k
	}
	if strings.Contains(s, "hidden") {
		t.Errorf("unexported var in output:\n%s", s)
	}
}
