package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRenameKeepsDotsInName(t *testing.T) {
	s := &Store{Root: t.TempDir()}
	for name, want := range map[string]string{
		"Meeting 2024.05": "Meeting 2024.05.md",
		"Dr. Smith":       "Dr. Smith.md",
		"v1.2 plan":       "v1.2 plan.md",
		"plain.md":        "plain.md",
		"upper.MD":        "upper.md",
	} {
		p, err := s.Create("", "x", "body")
		if err != nil {
			t.Fatal(err)
		}
		to, err := s.Rename(p, name)
		if err != nil || to != want {
			t.Fatalf("Rename to %q = %q, %v; want %q", name, to, err, want)
		}
		os.Remove(filepath.Join(s.Root, to))
	}
}
