package ffi

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestArm64AsmKeepsX27 assembles the darwin/arm64 C-callable functions
// and checks that none of them uses R27. Go's assembler takes R27 as a
// scratch register (REGTMP) for symbol loads and large constants, but
// for C it is callee-saved: the stub runs as an Objective-C method, and
// clobbering it corrupts AppKit's state. It runs on any system that has
// the go command, since it only assembles.
func TestArm64AsmKeepsX27(t *testing.T) {
	if testing.Short() {
		t.Skip("assembles with the go command")
	}
	gocmd, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go command:", err)
	}
	root, err := exec.Command(gocmd, "env", "GOROOT").Output()
	if err != nil {
		t.Skip("go env GOROOT:", err)
	}
	inc := filepath.Join(strings.TrimSpace(string(root)), "pkg", "include")
	for _, src := range []string{"stub_darwin_arm64.s", "trampoline_darwin_arm64.s"} {
		obj := filepath.Join(t.TempDir(), "out.o")
		asm := exec.Command(gocmd, "tool", "asm", "-p", "ffi", "-I", inc, "-o", obj, src)
		asm.Env = append(os.Environ(), "GOOS=darwin", "GOARCH=arm64")
		if out, err := asm.CombinedOutput(); err != nil {
			t.Fatalf("assemble %s: %v\n%s", src, err, out)
		}
		dis := exec.Command(gocmd, "tool", "objdump", obj)
		out, err := dis.CombinedOutput()
		if err != nil {
			t.Fatalf("objdump %s: %v\n%s", src, err, out)
		}
		for _, line := range strings.Split(string(out), "\n") {
			if strings.Contains(line, "R27") {
				t.Errorf("%s uses R27 (callee-saved x27 in C): %s", src, strings.TrimSpace(line))
			}
		}
	}
}
