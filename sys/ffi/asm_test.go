package ffi

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestAsmKeepsCalleeSaved assembles the C-callable functions for
// darwin/arm64 and darwin/amd64, in a normal build and with -dynlink (as
// -buildmode=plugin builds them), and checks that they touch no register
// the C caller expects back unchanged, except those they save on entry
// and restore before returning.
//
// Go's assembler takes such registers for itself: R27 (REGTMP) on arm64
// for symbol loads, large constants and, with -dynlink, GOT accesses;
// R15 on amd64 for GOT accesses with -dynlink. The stub runs as an
// Objective-C method, so a clobbered register corrupts AppKit's state.
// The test only assembles, so it runs on any system with the go command.
func TestAsmKeepsCalleeSaved(t *testing.T) {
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

	// Callee-saved in C: x19-x28 and d8-d15 on arm64 (x18 is Apple's
	// platform register and off limits too; x29 and x30 are saved by
	// every frame); rbx, rbp and r12-r15 on amd64.
	arm64Saved := []string{"R18", "R19", "R20", "R21", "R22", "R23", "R24", "R25", "R26", "R27", "R28",
		"F8", "F9", "F10", "F11", "F12", "F13", "F14", "F15"}
	amd64Saved := []string{"BX", "BP", "R12", "R13", "R14", "R15"}

	for _, c := range []struct {
		src, arch string
		callee    []string
		// saves lists, for each register the function may use, the
		// source lines that save and restore it.
		saves map[string][2]string
	}{
		{"stub_darwin_arm64.s", "arm64", arm64Saved, map[string][2]string{
			"R19": {"STP\t(R19, R20), 16(RSP)", "LDP\t16(RSP), (R19, R20)"},
			"R20": {"STP\t(R19, R20), 16(RSP)", "LDP\t16(RSP), (R19, R20)"},
			"R21": {"MOVD\tR21, 160(RSP)", "MOVD\t160(RSP), R21"},
			"R27": {"MOVD\tR27, 168(RSP)", "MOVD\t168(RSP), R27"},
		}},
		{"trampoline_darwin_arm64.s", "arm64", arm64Saved, map[string][2]string{
			"R19": {"STP\t(R19, R20), 16(RSP)", "LDP\t16(RSP), (R19, R20)"},
			"R20": {"STP\t(R19, R20), 16(RSP)", "LDP\t16(RSP), (R19, R20)"},
		}},
		{"stub_darwin_amd64.s", "amd64", amd64Saved, map[string][2]string{
			"BP":  {"PUSHQ\tBP", "POPQ\tBP"},
			"BX":  {"MOVQ\tBX, 112(SP)", "MOVQ\t112(SP), BX"},
			"R12": {"MOVQ\tR12, 120(SP)", "MOVQ\t120(SP), R12"},
			"R13": {"MOVQ\tR13, 128(SP)", "MOVQ\t128(SP), R13"},
			"R14": {"MOVQ\tR14, 136(SP)", "MOVQ\t136(SP), R14"},
			"R15": {"MOVQ\tR15, 144(SP)", "MOVQ\t144(SP), R15"},
		}},
		{"trampoline_darwin_amd64.s", "amd64", amd64Saved, map[string][2]string{
			"BP":  {"PUSHQ\tBP", "POPQ\tBP"},
			"BX":  {"PUSHQ\tBX", "POPQ\tBX"},
			"R12": {"PUSHQ\tR12", "POPQ\tR12"},
		}},
	} {
		text, err := os.ReadFile(c.src)
		if err != nil {
			t.Fatal(err)
		}
		for reg, lines := range c.saves {
			for _, l := range lines {
				if !strings.Contains(string(text), l) {
					t.Errorf("%s: %s is listed as saved, but %q is missing", c.src, reg, l)
				}
			}
		}
		regRE := regexp.MustCompile(`\b(` + strings.Join(c.callee, "|") + `)\b`)
		for _, mode := range []string{"", "-dynlink"} {
			obj := filepath.Join(t.TempDir(), "out.o")
			args := []string{"tool", "asm", "-p", "ffi", "-I", inc, "-o", obj}
			if mode != "" {
				args = append(args, mode)
			}
			asm := exec.Command(gocmd, append(args, c.src)...)
			asm.Env = append(os.Environ(), "GOOS=darwin", "GOARCH="+c.arch)
			if out, err := asm.CombinedOutput(); err != nil {
				t.Fatalf("assemble %s %s: %v\n%s", c.src, mode, err, out)
			}
			out, err := exec.Command(gocmd, "tool", "objdump", obj).CombinedOutput()
			if err != nil {
				t.Fatalf("objdump %s: %v\n%s", c.src, err, out)
			}
			for _, line := range strings.Split(string(out), "\n") {
				// file:line, address, encoding, instruction, relocation
				var fields []string
				for _, f := range strings.Split(line, "\t") {
					if f = strings.TrimSpace(f); f != "" {
						fields = append(fields, f)
					}
				}
				if len(fields) < 4 {
					continue
				}
				for _, reg := range regRE.FindAllString(fields[3], -1) {
					if _, ok := c.saves[reg]; !ok {
						t.Errorf("%s %s uses callee-saved %s without saving it: %s", c.src, mode, reg, fields[3])
					}
				}
			}
		}
	}
}
