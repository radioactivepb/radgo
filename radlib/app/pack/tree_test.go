package pack

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// A value of Resources or LinuxFiles may be a folder.
func TestFolders(t *testing.T) {
	dir := t.TempDir()
	put := func(name, content string) string {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	exe := put("notes", "binary")
	put("docs/a.txt", "a")
	put("docs/sub/b.txt", "b")
	put("docs/.git/config", "not packaged")
	put("tools/helper", "#!/bin/sh\n")
	own := put("own.txt", "replaced")
	docs := filepath.Join(dir, "docs")
	linked := filepath.Join(dir, "linked")
	// Links need a privilege on Windows.
	links := runtime.GOOS != "windows"
	if links {
		for _, l := range [][2]string{
			{own, filepath.Join(docs, "link.txt")},
			{filepath.Join(dir, "tools"), filepath.Join(docs, "dirlink")},
			{filepath.Join(dir, "gone"), filepath.Join(docs, "dangling")},
			{docs, linked},
		} {
			if err := os.Symlink(l[0], l[1]); err != nil {
				t.Fatal(err)
			}
		}
	} else {
		linked = docs
	}

	want := map[string]string{"a.txt": "a", "sub/b.txt": "replaced"}
	if links {
		want["link.txt"] = "replaced"
	}
	check := func(root string) {
		t.Helper()
		got := map[string]string{}
		err := filepath.Walk(root, func(p string, fi os.FileInfo, err error) error {
			if err != nil || fi.IsDir() {
				return err
			}
			rel, _ := filepath.Rel(root, p)
			b, err := os.ReadFile(p)
			got[filepath.ToSlash(rel)] = string(b)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != len(want) {
			t.Errorf("%s: %v, want %v", root, got, want)
		}
		for k, v := range want {
			if got[k] != v {
				t.Errorf("%s: %s = %q, want %q", root, k, got[k], v)
			}
		}
	}

	a := &App{
		ID: "org.example.Notes", Name: "Notes", Executable: exe,
		// A file named under a folder's key replaces the folder's.
		Resources: map[string]string{"docs": linked, "docs/sub/b.txt": own},
		LinuxFiles: map[string]string{
			"share/doc/notes":           linked,
			"share/doc/notes/sub/b.txt": own,
			"bin":                       filepath.Join(dir, "tools"),
		},
	}
	app, err := a.Bundle(filepath.Join(dir, "out"))
	if err != nil {
		t.Fatal(err)
	}
	check(filepath.Join(app, "Contents", "Resources", "docs"))

	prefix := filepath.Join(dir, "prefix")
	if _, err := a.installTree(prefix, exe); err != nil {
		t.Fatal(err)
	}
	check(filepath.Join(prefix, "share", "doc", "notes"))
	fi, err := os.Stat(filepath.Join(prefix, "bin", "helper"))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o755 {
		t.Errorf("bin/helper has mode %v", fi.Mode())
	}

	// A package written inside a folder it takes does not copy itself.
	a.Resources = map[string]string{"all": dir}
	a.LinuxFiles = nil
	if _, err := a.Bundle(filepath.Join(dir, "inside")); err != nil {
		t.Fatal(err)
	}

	a.Resources = map[string]string{"x": filepath.Join(dir, "missing")}
	if _, err := a.Bundle(filepath.Join(dir, "out")); err == nil {
		t.Error("a missing source is no error")
	}
}
