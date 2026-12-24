//go:build linux && (amd64 || arm64)

package chelper

import (
	"debug/elf"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "write code_*.go from the assembly")

// The bytes in code_amd64.go and code_arm64.go are the ones that the
// assembly in asm gives.
func TestCode(t *testing.T) {
	for _, arch := range []string{"amd64", "arm64"} {
		t.Run(arch, func(t *testing.T) {
			t.Parallel()
			exe := filepath.Join(t.TempDir(), "asm")
			cmd := exec.Command("go", "build", "-o", exe, "./asm")
			cmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH="+arch, "CGO_ENABLED=0", "GOFLAGS=")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			start, loop := function(t, exe, "main.start.abi0"), function(t, exe, "main.loop.abi0")
			if len(start) > mainAt || len(loop) > 0x1000-mainAt {
				t.Fatalf("too long: %d and %d bytes", len(start), len(loop))
			}
			want := "// Made by go test -run TestCode -update; DO NOT EDIT.\n\n//go:build linux\n\npackage chelper\n\n" +
				"// The machine code of asm/helper_" + arch + ".s.\nconst (\n\tstartCode = " + literal(start) + "\n\tloopCode = " + literal(loop) + "\n)\n"
			name := "code_" + arch + ".go"
			if *update {
				if err := os.WriteFile(name, []byte(want), 0o666); err != nil {
					t.Fatal(err)
				}
				return
			}
			got, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != want {
				t.Errorf("%s doesn't match the assembly; run go test -run TestCode -update", name)
			}
		})
	}
}

// function returns the machine code of a function in a program.
func function(t *testing.T, exe, name string) []byte {
	f, err := elf.Open(exe)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	syms, err := f.Symbols()
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range syms {
		if s.Name == name {
			sec := f.Sections[s.Section]
			b := make([]byte, s.Size)
			if _, err := sec.ReadAt(b, int64(s.Value-sec.Addr)); err != nil {
				t.Fatal(err)
			}
			return b
		}
	}
	t.Fatalf("no %s in the program", name)
	return nil
}

// literal writes b as a Go string, 16 bytes a line.
func literal(b []byte) string {
	var s strings.Builder
	s.WriteString(`"" +`)
	for i := 0; i < len(b); i += 16 {
		s.WriteString("\n\t\t\"")
		for _, c := range b[i:min(i+16, len(b))] {
			fmt.Fprintf(&s, `\x%02x`, c)
		}
		s.WriteString(`"`)
		if i+16 < len(b) {
			s.WriteString(" +")
		}
	}
	return s.String()
}
