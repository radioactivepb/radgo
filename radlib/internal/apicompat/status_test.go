package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestPackageStatus fails when a public library package under radlib/ or
// radui/ has no status line in its package doc (radlib #97, API.md
// "Stability and experimental packages"). radui/apps and radui/examples
// are commands and their parts, not API.
func TestPackageStatus(t *testing.T) {
	modRoot, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(modRoot, "go.mod")); err != nil {
		t.Fatalf("module root not found at %s: %v", modRoot, err)
	}
	for _, dir := range []string{"radlib", "radui"} {
		problems, err := checkStatus(filepath.Join(modRoot, dir))
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range problems {
			if dir == "radui" && (strings.HasPrefix(p, "apps/") || strings.HasPrefix(p, "examples/")) {
				continue
			}
			t.Errorf("%s/%s", dir, p)
		}
	}
}

func TestCheckStatus(t *testing.T) {
	root := t.TempDir()
	write := func(rel, src string) {
		t.Helper()
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.com/m\n")
	write("a/stable/doc.go", "// Package stable does x.\n//\n// # Status\n//\n// Stable: in the promise.\npackage stable\n")
	write("a/exp/doc.go", "// Package exp does y.\n//\n// Experimental: not checked.\npackage exp\n")
	write("a/split/a.go", "// Package split is documented in two files.\npackage split\n")
	write("a/split/b_linux.go", "// Stable: in the promise.\npackage split\n")
	write("a/missing/m.go", "// Package missing has no status.\npackage missing\n")
	write("a/missing/m_test.go", "// Stable: a test file does not count.\npackage missing\n")
	write("a/both/b.go", "// Package both.\n//\n// Stable: yes.\n//\n// Experimental: also.\npackage both\n")
	write("a/nodoc/n.go", "package nodoc\n")
	write("a/withgen/w.go", "// Package withgen.\n//\n// Stable: yes.\npackage withgen\n")
	write("a/withgen/gen.go", "//go:build ignore\n\n// Gen has no status and is a command.\npackage main\n")
	write("cmd/tool/main.go", "// Tool is a command.\npackage main\n")
	write("internal/x/x.go", "// Package x is internal.\npackage x\n")
	write("a/testdata/t/t.go", "package t\n")
	write("a/_skip/s.go", "package s\n")
	write("nested/go.mod", "module example.com/nested\n")
	write("nested/p/p.go", "package p\n")

	got, err := checkStatus(root)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"a/both: ", "a/missing: ", "a/nodoc: "}
	if len(got) != len(want) {
		t.Fatalf("checkStatus = %q, want problems for %q", got, want)
	}
	for i := range want {
		if !strings.HasPrefix(got[i], want[i]) {
			t.Errorf("problem %d = %q, want prefix %q", i, got[i], want[i])
		}
	}
}

func TestDocStatus(t *testing.T) {
	for doc, want := range map[string]string{
		"":                                statusNone,
		"Package p.\n\nStable: yes.\n":    statusStable,
		"  Experimental: no reference.\n": statusExperimental,
		"Stable: a.\nExperimental: b.\n":  statusBoth,
		"Not Stable: here.\n":             statusNone,
		"Status: Experimental, sketch.\n": statusNone,
	} {
		if got := docStatus(doc); got != want {
			t.Errorf("docStatus(%q) = %q, want %q", doc, got, want)
		}
	}
}
