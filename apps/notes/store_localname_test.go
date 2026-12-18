package main

import (
	"path/filepath"
	"strings"
	"testing"
)

// windowsLocal stands in for filepath.IsLocal on Windows: a path
// element that is a device name, with or without an extension, is not
// local.
func windowsLocal(name string) bool {
	for _, e := range strings.Split(filepath.ToSlash(name), "/") {
		base, _, _ := strings.Cut(e, ".")
		switch strings.ToUpper(strings.TrimRight(base, " ")) {
		case "CON", "PRN", "AUX", "NUL", "COM1", "LPT1":
			return false
		}
	}
	return filepath.IsLocal(name)
}

// A note or folder named after a Windows device gets another name there
// instead of failing with "bad path".
func TestStoreDeviceNames(t *testing.T) {
	old := localName
	localName = windowsLocal
	t.Cleanup(func() { localName = old })
	s := &Store{Root: t.TempDir()}
	for _, title := range []string{"CON", "nul", "Aux", "COM1"} {
		rel, err := s.Create("", title, "x")
		if err != nil {
			t.Fatalf("Create(%q): %v", title, err)
		}
		if want := title + " 2.md"; rel != want {
			t.Errorf("Create(%q) = %q, want %q", title, rel, want)
		}
	}
	dir, err := s.CreateFolder("", "PRN")
	if err != nil || dir != "PRN 2" {
		t.Fatalf("CreateFolder(PRN) = %q, %v", dir, err)
	}
	rel, err := s.Create("", "note", "x")
	if err != nil {
		t.Fatal(err)
	}
	if to, err := s.Rename(rel, "LPT1"); err == nil {
		t.Fatalf("Rename to LPT1 = %q, want an error", to)
	}
	fileIs(t, s.Root, rel, "x")
}
