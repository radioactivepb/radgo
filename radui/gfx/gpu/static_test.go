package gpu

import (
	"debug/elf"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The package needs no other module and no cgo: a program that uses it is
// one static file.
func TestStatic(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip(err)
	}
	mod, err := os.ReadFile(filepath.Join("..", "..", "..", "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(mod), "require") {
		t.Error("go.mod requires another module")
	}
	for _, arch := range []string{"amd64", "arm64"} {
		t.Run(arch, func(t *testing.T) {
			exe := filepath.Join(t.TempDir(), "static")
			cmd := exec.Command("go", "build", "-o", exe, "./testdata/static")
			cmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH="+arch, "CGO_ENABLED=0", "GOFLAGS=")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			f, err := elf.Open(exe)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			for _, s := range f.Progs {
				if s.Type == elf.PT_INTERP || s.Type == elf.PT_DYNAMIC {
					t.Errorf("the program has a %v segment", s.Type)
				}
			}
			if runtime.GOOS != "linux" || arch != runtime.GOARCH {
				return
			}
			if out, err := exec.Command(exe).CombinedOutput(); err != nil || string(out) != "true\n" {
				t.Errorf("%v\n%s", err, out)
			}
		})
	}
}
