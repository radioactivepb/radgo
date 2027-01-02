package codec

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestGenerated compares the files that gen_neon.go and its helpers write with
// those that are there.
func TestGenerated(t *testing.T) {
	if testing.Short() {
		t.Skip("it compiles the generators")
	}
	tool, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go command")
	}
	dir := t.TempDir()
	cmd := exec.Command(tool, "run", "gen_neon.go", "gen_draw.go", "gen_transforms.go", "gen_vec.go",
		"gen_itx16.go", "gen_kernels.go", "gen_deblock.go", "gen_intra.go", dir)
	// They run here, whatever this test was built for.
	cmd.Env = append(os.Environ(), "GOOS=", "GOARCH=", "GOFLAGS=")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 9 {
		t.Fatalf("%d files, %v", len(files), err)
	}
	for _, f := range files {
		want, err := os.ReadFile(filepath.Join(dir, f.Name()))
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(f.Name())
		if err != nil {
			t.Fatal(err)
		}
		// Git may have checked them out with other line ends on Windows.
		if !bytes.Equal(bytes.ReplaceAll(got, []byte("\r\n"), []byte("\n")), want) {
			t.Errorf("%s isn't what its generator writes: run go generate in this directory on arm64, or the go:generate line in kernels_arm64.go", f.Name())
		}
	}
}
