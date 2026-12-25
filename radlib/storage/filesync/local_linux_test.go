package filesync

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// mountExFAT mounts a new exFAT drive of exfat-fuse at dir, or skips the test
// where that is not possible.
func mountExFAT(t *testing.T, dir string) {
	t.Helper()
	for _, tool := range []string{"mkfs.exfat", "mount.exfat-fuse", "losetup", "umount"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(err)
		}
	}
	img := filepath.Join(tempDir(t), "exfat.img")
	if err := os.WriteFile(img, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(img, 16<<20); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("mkfs.exfat", img).CombinedOutput(); err != nil {
		t.Skipf("mkfs.exfat: %v: %s", err, out)
	}
	// exfat-fuse run by root takes block devices only.
	out, err := exec.Command("losetup", "-f", "--show", img).Output()
	if err != nil {
		t.Skipf("losetup: %v", err)
	}
	dev := strings.TrimSpace(string(out))
	t.Cleanup(func() {
		if out, err := exec.Command("losetup", "-d", dev).CombinedOutput(); err != nil {
			t.Errorf("losetup -d: %v: %s", err, out)
		}
	})
	if out, err := exec.Command("mount.exfat-fuse", dev, dir).CombinedOutput(); err != nil {
		t.Skipf("mount.exfat-fuse: %v: %s", err, out)
	}
	// It runs before the folders of the test are removed.
	t.Cleanup(func() {
		if out, err := exec.Command("umount", dir).CombinedOutput(); err != nil {
			t.Errorf("umount: %v: %s", err, out)
		}
	})
}

// TestDriveMountedBelowTop: a FUSE drive that makes up its file numbers,
// mounted in a folder of a disk that keeps them, is not taken to keep them
// too. Every file on it failed with ErrChanged.
func TestDriveMountedBelowTop(t *testing.T) {
	a, b := tempDir(t), tempDir(t)
	drive := filepath.Join(a, "drive")
	if err := os.Mkdir(drive, 0o755); err != nil {
		t.Fatal(err)
	}
	mountExFAT(t, drive)
	files := map[string]string{"top.txt": "1", "drive/one.txt": "2", "drive/sub/two.txt": "3"}
	if err := os.Mkdir(filepath.Join(drive, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	for p, c := range files {
		if err := os.WriteFile(filepath.Join(a, filepath.FromSlash(p)), []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s, err := killSyncer(a, b, filepath.Join(tempDir(t), "state"), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for i := range 2 {
		res, err := s.Sync(t.Context())
		if err != nil {
			t.Fatalf("sync %d: %v %v", i+1, err, res.Failed)
		}
		if i == 1 && len(res.Done) != 0 {
			t.Errorf("sync 2 did %v", res.Done)
		}
	}
	for p, c := range files {
		if got, err := os.ReadFile(filepath.Join(b, filepath.FromSlash(p))); string(got) != c {
			t.Errorf("%s in B: %q %v", p, got, err)
		}
	}
}
