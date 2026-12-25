package build

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/app/pack"
)

// Two steps that write one file: the later one is refused (#479).
func TestSameOutput(t *testing.T) {
	linux := &ExeOptions{Targets: MustTargets("linux/amd64")}
	b, _ := newTest(t, "", "two")
	b.Exe("tool", "./cmd/a", linux)
	b.Exe("release/tool", "./cmd/b", linux)
	b.Exe("two", "./cmd/a", linux)
	if err := b.steps["release/tool"].invalid; err == nil || !strings.Contains(err.Error(), `step "tool" writes`) {
		t.Errorf("two Exe steps: %v", err)
	}
	if err := b.steps["two"].invalid; err != nil {
		t.Error(err)
	}
}

// A release holds files by name, and the files that name others go last
// (#479).
func TestReleaseFiles(t *testing.T) {
	p := func(s string) string { return filepath.FromSlash(s) }
	got, err := releaseFiles([]string{p("d/SUMS.txt"), p("d/a.AppImage"), p("d/a.AppImage.zsync"), p("d/a.AppImage"), p("d/SUMS.txt.minisig"), p("d/b.zip")}, map[string]bool{p("d/SUMS.txt"): true}, false)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{p("d/a.AppImage"), p("d/b.zip"), p("d/SUMS.txt"), p("d/a.AppImage.zsync"), p("d/SUMS.txt.minisig")}
	if !slices.Equal(got, want) {
		t.Errorf("order %v", got)
	}
	if _, err := releaseFiles([]string{p("bin/linux-amd64/cli"), p("bin/linux-arm64/cli")}, nil, false); err == nil {
		t.Error("two files of one name: no error")
	}
	got, err = releaseFiles([]string{p("d/SHA256SUMS"), p("d/z.zip")}, nil, false)
	if err != nil || !slices.Equal(got, []string{p("d/z.zip"), p("d/SHA256SUMS")}) {
		t.Errorf("own SHA256SUMS: %v, %v", got, err)
	}
	spaced := []string{p("a/My Pad.zip"), p("b/My.Pad.zip")}
	if _, err := releaseFiles(spaced, nil, false); err != nil {
		t.Error(err)
	}
	if _, err := releaseFiles(spaced, nil, true); err == nil {
		t.Error("one name on GitHub: no error")
	}
}

// The URL in a .zsync file is escaped; the file name is not (#479).
func TestZsyncSpace(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "My Pad.AppImage")
	writeFile(t, file, "content")
	if err := writeZsync(file+".zsync", file, time.Unix(0, 0)); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(file + ".zsync")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"Filename: My Pad.AppImage\n", "URL: My%20Pad.AppImage\n"} {
		if !strings.Contains(string(got), line) {
			t.Errorf("no %q in %q", line, got)
		}
	}
}

// App.Icons are relative to the project root, not the working folder
// (#479).
func TestRelativeIcons(t *testing.T) {
	dir := t.TempDir()
	b := New(&Options{Dir: dir, Args: []string{}})
	a := b.appCopy(&pack.App{ID: "org.example.Notes", Name: "Notes"}, []string{"icon.png"})
	if a.Icons[0] != filepath.Join(dir, "icon.png") {
		t.Errorf("icon %q", a.Icons[0])
	}
}
