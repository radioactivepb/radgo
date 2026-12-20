package main

import (
	"bytes"
	"image"
	"os"
	"path/filepath"
	"testing"
)

// Store.abs must refuse a backslash path on every system: on Windows
// filepath.Join resolves `..\..\x` outside Root (#260).
func TestIssue260AbsRefusesBackslash(t *testing.T) {
	s := &Store{Root: filepath.Join(t.TempDir(), "notes")}
	for _, rel := range []string{
		`..\..\Pictures\x.png`, `..\x.png`, `a\..\..\x.png`, `sub/..\..\x.png`,
		`\x.png`, `\\host\share\x.png`, `a\b.png`,
		"../x.png", "a/../../x.png", "/x.png", "a//b.png", "..",
	} {
		if p, err := s.abs(rel); err == nil {
			t.Errorf("abs(%q) = %q, want an error", rel, p)
		}
	}
	for rel, want := range map[string]string{
		"":             s.Root,
		"a.md":         filepath.Join(s.Root, "a.md"),
		"sub/pic.png":  filepath.Join(s.Root, "sub", "pic.png"),
		"sub/..a.md":   filepath.Join(s.Root, "sub", "..a.md"),
		".trash/a.md":  filepath.Join(s.Root, ".trash", "a.md"),
		"a (b) [c].md": filepath.Join(s.Root, "a (b) [c].md"),
	} {
		if p, err := s.abs(rel); err != nil || p != want {
			t.Errorf("abs(%q) = %q, %v; want %q", rel, p, err, want)
		}
	}
}

// A note's image source must not reach a picture outside the notes
// folder, with either slash (#260). The backslash half only shows the
// bug on Windows, where a backslash is a separator.
func TestIssue260ImageOutsideFolder(t *testing.T) {
	a, dir := newTestApp(t, map[string]string{"A.md": "# A\n", "sub/B.md": "# B\n"})
	var pic bytes.Buffer
	pngEncode(&pic, image.NewRGBA(image.Rect(0, 0, 3, 2)))
	outside := filepath.Join(filepath.Dir(dir), "secret.png")
	for _, p := range []string{outside, filepath.Join(dir, "in.png")} {
		if err := os.WriteFile(p, pic.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a.open("A.md")
	if a.loadImage("in.png") == nil {
		t.Fatal("a picture inside the notes folder did not load")
	}
	for _, src := range []string{`..\secret.png`, `.\..\secret.png`, `sub\..\..\secret.png`, `sub/..\..\secret.png`, "../secret.png", `/..\secret.png`} {
		if a.loadImage(src) != nil {
			t.Errorf("loadImage(%q) read a picture outside the notes folder", src)
		}
	}
	a.open("sub/B.md")
	if a.loadImage("../in.png") == nil {
		t.Fatal("a picture in the folder above the note, inside the notes folder, did not load")
	}
	for _, src := range []string{`..\..\secret.png`, "../../secret.png", `../..\secret.png`} {
		if a.loadImage(src) != nil {
			t.Errorf("loadImage(%q) read a picture outside the notes folder", src)
		}
	}
}
