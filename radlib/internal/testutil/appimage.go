package testutil

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// CheckAppImageSelf tests self, which returns the program a package
// registers for the running one, with the variables of an AppImage set:
//
//   - inherited from another program that runs from an AppImage, such as
//     a terminal, self must give this executable;
//   - in a copy of the test binary that does run from an AppImage (one
//     unpacked as --appimage-extract-and-run does), it must give the
//     AppImage, and an error once the AppImage was moved. For that the
//     test runs itself again.
func CheckAppImageSelf(t *testing.T, self func() (string, error)) {
	t.Helper()
	const inside = "RADLIB_TEST_APPIMAGE"
	exe, err := os.Executable()
	if err != nil {
		t.Skip(err)
	}
	if img := os.Getenv(inside); img == "moved" {
		if got, err := self(); err == nil {
			t.Errorf("inside an AppImage that was moved: %q, want an error", got)
		}
		return
	} else if img != "" {
		if got, err := self(); err != nil || got != img {
			t.Errorf("inside an AppImage: %q, %v; want %q", got, err, img)
		}
		return
	}

	dir := t.TempDir()
	if dir, err = filepath.EvalSymlinks(dir); err != nil {
		t.Fatal(err)
	}
	img := filepath.Join(dir, "Other.AppImage")
	if err := os.WriteFile(img, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	app := filepath.Join(dir, "appimage_extracted_0a")
	if err := os.Mkdir(app, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("APPIMAGE", img)
	for _, appdir := range []string{app, "/tmp/.mount_OtherX", ""} {
		t.Setenv("APPDIR", appdir)
		if got, err := self(); err != nil || got != exe {
			t.Errorf("APPIMAGE of another program, APPDIR=%q: %q, %v; want %q", appdir, got, err, exe)
		}
	}
	if runtime.GOOS != "linux" {
		return
	}

	bin := filepath.Join(app, "app")
	copyFile(t, bin, exe)
	cmd := exec.Command(bin, "-test.run=^"+t.Name()+"$", "-test.v")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "TMPDIR="+dir, "APPDIR="+app, inside+"="+img)
	out, err := cmd.CombinedOutput()
	if errors.Is(err, fs.ErrPermission) {
		t.Skip("no program can be run from the temporary folder:", err)
	}
	if err != nil {
		t.Errorf("from an AppImage: %v\n%s", err, out)
	}
	// The same after the image was moved.
	if err := os.Remove(img); err != nil {
		t.Fatal(err)
	}
	cmd = exec.Command(bin, "-test.run=^"+t.Name()+"$", "-test.v")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "TMPDIR="+dir, "APPDIR="+app, inside+"=moved")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("from a moved AppImage: %v\n%s", err, out)
	}
}

func copyFile(t *testing.T, dst, src string) {
	t.Helper()
	r, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	w, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(w, r); err != nil {
		w.Close()
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
}
