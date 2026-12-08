package spell

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestHunspellSuite compares Check and Suggest with Hunspell on the
// dictionaries and words of Hunspell's own test suite. Set
// SPELL_HUNSPELL_TESTS to the suite directory (hunspell/tests) and
// SPELL_ORACLE to a program built from testdata/oracle.cxx against
// libhunspell; SPELL_ONLY limits the run to one test name.
func TestHunspellSuite(t *testing.T) {
	dir, oracle := os.Getenv("SPELL_HUNSPELL_TESTS"), os.Getenv("SPELL_ORACLE")
	if dir == "" || oracle == "" {
		t.Skip("SPELL_HUNSPELL_TESTS and SPELL_ORACLE not set")
	}
	dics, _ := filepath.Glob(filepath.Join(dir, "*.dic"))
	only := os.Getenv("SPELL_ONLY")
	var checked, sugs, badCheck, badSug int
	for _, dic := range dics {
		name := strings.TrimSuffix(dic, ".dic")
		if only != "" && filepath.Base(name) != only {
			continue
		}
		aff := name + ".aff"
		affData, err1 := os.ReadFile(aff)
		dicData, err2 := os.ReadFile(dic)
		if err1 != nil || err2 != nil {
			continue
		}
		d, err := Load(affData, dicData)
		if err != nil {
			t.Logf("%s: %v", filepath.Base(name), err)
			continue
		}
		var words []string
		for _, ext := range []string{".good", ".wrong"} {
			data, err := os.ReadFile(name + ext)
			if err != nil {
				continue
			}
			for _, l := range strings.Split(string(data), "\n") {
				l = strings.TrimSuffix(l, "\r")
				if l != "" && !slices.Contains(words, l) {
					words = append(words, l)
				}
			}
		}
		var enc []string
		var in []string
		for _, w := range words {
			e, ok := d.cs.encode(w)
			if !ok || strings.ContainsAny(e, "\x00") {
				continue
			}
			enc = append(enc, e)
			in = append(in, w)
		}
		if len(enc) == 0 {
			continue
		}
		cmd := exec.Command(oracle, aff, dic, "s")
		cmd.Stdin = strings.NewReader(strings.Join(enc, "\n") + "\n")
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			t.Logf("%s: oracle: %v", filepath.Base(name), err)
			continue
		}
		lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
		if len(lines) != len(enc) {
			t.Logf("%s: oracle gave %d lines for %d words", filepath.Base(name), len(lines), len(enc))
			continue
		}
		for i, l := range lines {
			okStr, sugStr, _ := strings.Cut(l, "\t")
			want := okStr == "1"
			var wantSug []string
			if sugStr != "" {
				for _, s := range strings.Split(sugStr, "\x1f") {
					wantSug = append(wantSug, d.cs.decode(s))
				}
			}
			checked++
			if got := d.Check(in[i]); got != want {
				badCheck++
				t.Errorf("%s: Check(%q) = %v, Hunspell %v", filepath.Base(name), in[i], got, want)
			}
			sugs++
			if got := d.Suggest(in[i]); !slices.Equal(got, wantSug) {
				badSug++
				t.Errorf("%s: Suggest(%q) = %q, Hunspell %q", filepath.Base(name), in[i], got, wantSug)
			}
		}
	}
	t.Logf("%d checks (%d differ), %d suggestion lists (%d differ)", checked, badCheck, sugs, badSug)
}
