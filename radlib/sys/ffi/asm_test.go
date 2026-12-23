package ffi

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// TestAsmKeepsCalleeSaved assembles the C-callable functions for
// darwin/arm64, darwin/amd64, linux/arm64 and linux/amd64, in a normal build and with -dynlink (as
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
		// got is the register the assembler loads GOT entries into with
		// -dynlink, if the function takes any symbol address.
		got string
	}{
		{"stub_darwin_arm64.s", "arm64", arm64Saved, map[string][2]string{
			"R19": {"STP\t(R19, R20), 16(RSP)", "LDP\t16(RSP), (R19, R20)"},
			"R20": {"STP\t(R19, R20), 16(RSP)", "LDP\t16(RSP), (R19, R20)"},
			"R21": {"MOVD\tR21, 160(RSP)", "MOVD\t160(RSP), R21"},
			"R27": {"MOVD\tR27, 168(RSP)", "MOVD\t168(RSP), R27"},
		}, "R27"},
		{"trampoline_darwin_arm64.s", "arm64", arm64Saved, map[string][2]string{
			"R19": {"STP\t(R19, R20), 16(RSP)", "LDP\t16(RSP), (R19, R20)"},
			"R20": {"STP\t(R19, R20), 16(RSP)", "LDP\t16(RSP), (R19, R20)"},
		}, ""},
		// linux/arm64 (radlib-go#120): x18 is not reserved on Linux, but
		// the trampoline leaves it alone all the same.
		{"trampoline_linux_arm64.s", "arm64", arm64Saved, map[string][2]string{
			"R19": {"STP\t(R19, R20), 16(RSP)", "LDP\t16(RSP), (R19, R20)"},
			"R20": {"STP\t(R19, R20), 16(RSP)", "LDP\t16(RSP), (R19, R20)"},
			"R21": {"MOVD\tR21, 32(RSP)", "MOVD\t32(RSP), R21"},
		}, ""},
		// Callback entry points (#346).
		{"callback_linux_arm64.s", "arm64", arm64Saved, map[string][2]string{
			"R19": {"STP\t(R19, R20), 16(RSP)", "LDP\t16(RSP), (R19, R20)"},
			"R20": {"STP\t(R19, R20), 16(RSP)", "LDP\t16(RSP), (R19, R20)"},
			"R27": {"MOVD\tR27, 32(RSP)", "MOVD\t32(RSP), R27"},
		}, "R27"},
		{"callback_linux_amd64.s", "amd64", amd64Saved, map[string][2]string{
			"BP":  {"PUSHQ\tBP", "POPQ\tBP"},
			"BX":  {"MOVQ\tBX, 208(SP)", "MOVQ\t208(SP), BX"},
			"R12": {"MOVQ\tR12, 216(SP)", "MOVQ\t216(SP), R12"},
		}, ""},
		{"callback_darwin_arm64.s", "arm64", arm64Saved, map[string][2]string{
			"R19": {"STP\t(R19, R20), 16(RSP)", "LDP\t16(RSP), (R19, R20)"},
			"R20": {"STP\t(R19, R20), 16(RSP)", "LDP\t16(RSP), (R19, R20)"},
			"R27": {"MOVD\tR27, 32(RSP)", "MOVD\t32(RSP), R27"},
		}, "R27"},
		{"callback_darwin_amd64.s", "amd64", amd64Saved, map[string][2]string{
			"BP":  {"PUSHQ\tBP", "POPQ\tBP"},
			"BX":  {"MOVQ\tBX, 208(SP)", "MOVQ\t208(SP), BX"},
			"R12": {"MOVQ\tR12, 216(SP)", "MOVQ\t216(SP), R12"},
		}, ""},
		{"stub_darwin_amd64.s", "amd64", amd64Saved, map[string][2]string{
			"BP":  {"PUSHQ\tBP", "POPQ\tBP"},
			"BX":  {"MOVQ\tBX, 112(SP)", "MOVQ\t112(SP), BX"},
			"R12": {"MOVQ\tR12, 120(SP)", "MOVQ\t120(SP), R12"},
			"R13": {"MOVQ\tR13, 128(SP)", "MOVQ\t128(SP), R13"},
			"R14": {"MOVQ\tR14, 136(SP)", "MOVQ\t136(SP), R14"},
			"R15": {"MOVQ\tR15, 144(SP)", "MOVQ\t144(SP), R15"},
		}, "R15"},
		{"trampoline_darwin_amd64.s", "amd64", amd64Saved, map[string][2]string{
			"BP":  {"PUSHQ\tBP", "POPQ\tBP"},
			"BX":  {"PUSHQ\tBX", "POPQ\tBX"},
			"R12": {"PUSHQ\tR12", "POPQ\tR12"},
		}, ""},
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
		// The source line numbers of each save and restore, so that the
		// assembled instructions can be checked against them in order.
		srcLines := strings.Split(string(text), "\n")
		lineOf := func(l string) int {
			n := 0
			for i, sl := range srcLines {
				if strings.TrimSpace(sl) == l {
					if n != 0 {
						t.Errorf("%s: %q appears more than once", c.src, l)
					}
					n = i + 1
				}
			}
			return n
		}
		saveAt := map[string][2]int{}
		for reg, lines := range c.saves {
			saveAt[reg] = [2]int{lineOf(lines[0]), lineOf(lines[1])}
		}
		regRE := regexp.MustCompile(`\b(` + strings.Join(c.callee, "|") + `)\b`)
		for _, mode := range []string{"", "-dynlink"} {
			obj := filepath.Join(t.TempDir(), "out.o")
			args := []string{"tool", "asm", "-p", "ffi", "-I", inc, "-o", obj}
			if mode != "" {
				args = append(args, mode)
			}
			asm := exec.Command(gocmd, append(args, c.src)...)
			goos := "darwin"
			if strings.Contains(c.src, "_linux_") {
				goos = "linux"
			}
			asm.Env = append(os.Environ(), "GOOS="+goos, "GOARCH="+c.arch)
			if out, err := asm.CombinedOutput(); err != nil {
				t.Fatalf("assemble %s %s: %v\n%s", c.src, mode, err, out)
			}
			out, err := exec.Command(gocmd, "tool", "objdump", obj).CombinedOutput()
			if err != nil {
				t.Fatalf("objdump %s: %v\n%s", c.src, err, out)
			}
			var insns []asmInsn // in order, with their source lines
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
				in := asmInsn{text: fields[3]}
				if i := strings.LastIndex(fields[0], ":"); i >= 0 {
					in.line, _ = strconv.Atoi(fields[0][i+1:])
				}
				if len(fields) > 4 {
					in.rel = fields[4]
				}
				if c.arch == "amd64" && !lockOK(in.text) {
					t.Errorf("%s %s: LOCK prefix on an instruction that cannot take it: %s (line %d)", c.src, mode, in.text, in.line)
				}
				insns = append(insns, in)
			}
			checkSaveOrder(t, c.src+" "+mode, insns, saveAt, regRE, c.got, mode == "-dynlink")
		}
	}
}

// asmInsn is one instruction from go tool objdump.
type asmInsn struct {
	line      int    // source line
	text, rel string // instruction, relocation
}

// checkSaveOrder checks, for each register saveAt lists with the source
// lines of its save and restore, that the save comes before every other
// use of the register, that the restore comes after every other use, and
// that the restore comes before the first RET. With dynlink it also checks
// that the function loads at least one GOT entry into got, so that the
// order check covers the assembler's own use of that register.
func checkSaveOrder(t *testing.T, name string, insns []asmInsn, saveAt map[string][2]int, regRE *regexp.Regexp, got string, dynlink bool) {
	t.Helper()
	ret := -1
	for i, in := range insns {
		if in.text == "RET" {
			ret = i
			break
		}
	}
	if ret < 0 {
		t.Errorf("%s: no RET", name)
		return
	}
	for reg, at := range saveAt {
		save, restore := -1, -1
		for i, in := range insns {
			if in.line == at[0] && save < 0 {
				save = i
			}
			if in.line == at[1] {
				restore = i
			}
		}
		if save < 0 || restore < 0 {
			t.Errorf("%s: no instruction for the save or restore of %s (lines %d, %d)", name, reg, at[0], at[1])
			continue
		}
		if restore > ret {
			t.Errorf("%s: %s is restored after RET: %s", name, reg, insns[restore].text)
		}
		gotLoads := 0
		for i, in := range insns {
			if i == save || i == restore || !usesReg(regRE, in.text, reg) {
				continue
			}
			if reg == got && strings.Contains(in.rel, "GOT") {
				gotLoads++
			}
			switch {
			case i < save:
				t.Errorf("%s: %s is used before it is saved: %s (line %d, save on line %d)", name, reg, in.text, in.line, at[0])
			case i > restore:
				t.Errorf("%s: %s is used after it is restored: %s (line %d, restore on line %d)", name, reg, in.text, in.line, at[1])
			}
		}
		if dynlink && reg == got && gotLoads == 0 {
			t.Errorf("%s: no GOT load into %s: the order check covers nothing", name, reg)
		}
	}
}

func usesReg(regRE *regexp.Regexp, text, reg string) bool {
	for _, r := range regRE.FindAllString(text, -1) {
		if r == reg {
			return true
		}
	}
	return false
}

// lockOK reports whether an amd64 instruction, as go tool objdump prints
// it, is either not LOCK-prefixed or one of the read-modify-write
// instructions LOCK applies to, with a memory destination. With -dynlink
// the assembler loads a symbol's address from the GOT before the
// instruction that uses it, so "LOCK; XADDQ R, sym(SB)" becomes
// "LOCK MOVQ 0(IP), R15; XADDQ R, 0(R15)": an invalid opcode, and an
// add that is not atomic.
func lockOK(text string) bool {
	rest, ok := strings.CutPrefix(text, "LOCK ")
	if !ok {
		return true
	}
	op, args, _ := strings.Cut(rest, " ")
	switch op {
	case "CMPXCHG8B", "CMPXCHG16B":
	default:
		if op == "" || !strings.ContainsRune("BWLQ", rune(op[len(op)-1])) {
			return false
		}
		switch base := op[:len(op)-1]; base {
		case "ADD", "ADC", "AND", "BTC", "BTR", "BTS", "CMPXCHG", "DEC", "INC",
			"NEG", "NOT", "OR", "SBB", "SUB", "XOR", "XADD", "XCHG":
		default:
			return false
		}
	}
	// The destination, Go's last operand, must be in memory.
	parts := strings.Split(args, ", ")
	return strings.Contains(parts[len(parts)-1], "(")
}
