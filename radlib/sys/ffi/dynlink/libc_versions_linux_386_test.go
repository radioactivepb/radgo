//go:build linux && 386 && dynlink386 && !cgo

package dynlink_test

import (
	"bufio"
	"debug/elf"
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"
)

// TestLibcVersionPins checks the symbol versions in libc_linux_386.go
// against the libc.so.6 this process loaded. An unversioned import binds
// to the oldest version, so a glibc that gives an unpinned function a
// second version would silently bind the old one; this test fails then,
// and when a pinned version is missing or no longer the default.
func TestLibcVersionPins(t *testing.T) {
	path := loadedLibc(t)
	f, err := elf.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	syms, err := f.DynamicSymbols()
	if err != nil {
		t.Fatal(err)
	}
	defined := map[string][]libcVersion{}
	for _, s := range syms {
		if s.Section == elf.SHN_UNDEF || elf.ST_TYPE(s.Info) != elf.STT_FUNC {
			continue
		}
		defined[s.Name] = append(defined[s.Name], libcVersion{s.Version, s.HasVersion && !s.VersionIndex.IsHidden()})
	}

	imports := libcImports(t, "libc_linux_386.go")
	if len(imports) < 10 {
		t.Fatalf("found only %d imports in libc_linux_386.go", len(imports))
	}
	for _, p := range pinProblems(imports, defined) {
		t.Errorf("%s (in %s)", p, path)
	}
	t.Logf("%d imports checked against %s", len(imports), path)
}

// loadedLibc returns the path of the libc.so.6 mapped into this process.
func loadedLibc(t *testing.T) string {
	t.Helper()
	m, err := os.Open("/proc/self/maps")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	sc := bufio.NewScanner(m)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if p := fields[len(fields)-1]; strings.HasSuffix(p, "/libc.so.6") || strings.Contains(p, "/libc-2.") {
			return p
		}
	}
	t.Fatal("libc.so.6 not mapped")
	return ""
}

// libcImports reads the //go:cgo_import_dynamic lines of file and returns
// each imported symbol with its pinned version ("" if unpinned).
func libcImports(t *testing.T, file string) map[string]string {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]string{}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) != 4 || f[0] != "//go:cgo_import_dynamic" || f[3] != `"libc.so.6"` {
			continue
		}
		sym, pin, _ := strings.Cut(f[2], "#")
		if sym == "_" {
			continue // the DT_NEEDED line
		}
		m[sym] = pin
	}
	return m
}

type libcVersion struct {
	name string
	def  bool // the default (@@) version
}

// pinProblems compares imports (symbol to pinned version, "" if none)
// with the versions libc defines.
func pinProblems(imports map[string]string, defined map[string][]libcVersion) []string {
	var out []string
	for sym, pin := range imports {
		vs := defined[sym]
		switch {
		case len(vs) == 0:
			out = append(out, fmt.Sprintf("%s: not defined", sym))
		case pin == "" && len(vs) > 1:
			out = append(out, fmt.Sprintf("%s has %d versions %v but is not pinned; pin it to the default version in libc_linux_386.go", sym, len(vs), vs))
		case pin != "":
			found := false
			for _, v := range vs {
				if v.name == pin {
					found = true
					if !v.def {
						out = append(out, fmt.Sprintf("%s is pinned to %s, which is not the default version (versions %v); check the change and re-pin", sym, pin, vs))
					}
				}
			}
			if !found {
				out = append(out, fmt.Sprintf("%s: pinned version %s not defined (versions %v)", sym, pin, vs))
			}
		}
	}
	sort.Strings(out)
	return out
}

// TestPinProblems checks pinProblems on a made-up newer glibc.
func TestPinProblems(t *testing.T) {
	defined := map[string][]libcVersion{
		"malloc":            {{"GLIBC_2.0", true}},
		"free":              {{"GLIBC_2.0", false}, {"GLIBC_2.99", true}}, // gained a version
		"pthread_create":    {{"GLIBC_2.1", false}, {"GLIBC_2.34", false}, {"GLIBC_2.99", true}},
		"pthread_attr_init": {{"GLIBC_2.0", false}, {"GLIBC_2.1", true}},
	}
	imports := map[string]string{
		"malloc":            "",
		"free":              "",
		"pthread_create":    "GLIBC_2.34",
		"pthread_attr_init": "GLIBC_2.1",
		"dlopen":            "GLIBC_2.34",
		"nanosleep":         "",
	}
	got := strings.Join(pinProblems(imports, defined), "\n")
	for _, want := range []string{"dlopen: not defined", "free has 2 versions", "nanosleep: not defined", "pthread_create is pinned to GLIBC_2.34, which is not the default"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if n := len(pinProblems(imports, defined)); n != 4 {
		t.Errorf("%d problems, want 4:\n%s", n, got)
	}
}
