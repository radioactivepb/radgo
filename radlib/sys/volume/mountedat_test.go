package volume

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestMountedAt(t *testing.T) {
	vols := []Volume{{MountPoint: "/", Device: "a"}, {MountPoint: "/x", Device: "b"}, {MountPoint: "/x", Device: "c"}}
	if v, ok := mountedAt(vols, "/x"); !ok || v.Device != "c" {
		t.Errorf("mountedAt(/x) = %+v, %v, want the last mount", v, ok)
	}
	if _, ok := mountedAt(vols, "/x/y"); ok {
		t.Error("mountedAt found a folder that is no mount point")
	}
}

func TestUnhidden(t *testing.T) {
	vols := []Volume{{MountPoint: "/", Device: "a"}, {MountPoint: "/x", Device: "map"}, {MountPoint: "/y", Device: "b"}, {MountPoint: "/x", Device: "c"}}
	want := []Volume{vols[0], vols[2], vols[3]}
	if got := unhidden(vols); !slices.Equal(got, want) {
		t.Errorf("unhidden = %+v, want %+v", got, want)
	}
	if got := unhidden(nil); len(got) != 0 {
		t.Errorf("unhidden(nil) = %+v", got)
	}
}

func TestFolderOf(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(dir, "sub")
	file := filepath.Join(sub, "f")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, ok := folderOf(file); !ok || got != sub {
		t.Errorf("folderOf(file) = %q, %v, want %q", got, ok, sub)
	}
	for _, p := range []string{dir, sub, filepath.Join(dir, "none")} {
		if got, ok := folderOf(p); ok {
			t.Errorf("folderOf(%q) = %q", p, got)
		}
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(file, link); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	if got, ok := folderOf(link); !ok || got != sub {
		t.Errorf("folderOf(link) = %q, %v, want %q", got, ok, sub)
	}
}
