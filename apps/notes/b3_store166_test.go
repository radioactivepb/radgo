package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRenameCaseOnlyDoesNotOverwrite(t *testing.T) {
	s := &Store{Root: t.TempDir()}
	writeFiles(t, s.Root, map[string]string{"a.md": "AAA", "A.md": "BIG"})
	if ents, _ := os.ReadDir(s.Root); len(ents) < 2 {
		t.Skip("case-insensitive file system")
	}
	if to, err := s.Rename("a.md", "A"); err == nil {
		t.Fatalf("Rename returned %q, nil; want an error", to)
	}
	b, _ := os.ReadFile(filepath.Join(s.Root, "A.md"))
	if string(b) != "BIG" {
		t.Fatalf("A.md = %q, want BIG", b)
	}
}

func TestRenameCaseOnlyOfOwnFile(t *testing.T) {
	s := &Store{Root: t.TempDir()}
	writeFiles(t, s.Root, map[string]string{"a.md": "AAA"})
	to, err := s.Rename("a.md", "A")
	if err != nil || to != "A.md" {
		t.Fatalf("Rename = %q, %v; want A.md", to, err)
	}
}
