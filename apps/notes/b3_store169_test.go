package main

import (
	"testing"
)

func TestMoveIntoOwnFolder(t *testing.T) {
	s := &Store{Root: t.TempDir()}
	writeFiles(t, s.Root, map[string]string{"x.md": "1", "sub/y.md": "2"})
	for rel, dir := range map[string]string{"x.md": "", "sub/y.md": "sub"} {
		if to, err := s.Move(rel, dir); err != nil || to != rel {
			t.Fatalf("Move(%q, %q) = %q, %v; want %q", rel, dir, to, err, rel)
		}
	}
}
