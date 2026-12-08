package odf

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unicode"
)

func words(s string) map[string]int {
	m := map[string]int{}
	for _, w := range strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if len([]rune(w)) < 2 || strings.Trim(w, "0123456789") == "" {
			continue // list numbers and note marks, which pandoc writes out
		}
		m[strings.ToLower(w)]++
	}
	return m
}

// TestCorpusPandoc compares the words of each ODT file in $ODT_CORPUS
// with pandoc's plain-text conversion of it.
func TestCorpusPandoc(t *testing.T) {
	dir := os.Getenv("ODT_CORPUS")
	if dir == "" {
		t.Skip("ODT_CORPUS not set")
	}
	if _, err := exec.LookPath("pandoc"); err != nil {
		t.Skip("pandoc not installed")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.odt"))
	var same, all int
	for _, f := range files {
		d, err := ReadTextFile(f, nil)
		if err != nil {
			t.Errorf("%s: %v", filepath.Base(f), err)
			continue
		}
		out, err := exec.Command("pandoc", "--wrap=none", "-f", "odt", "-t", "plain", f).Output()
		if err != nil {
			t.Logf("%s: pandoc: %v", filepath.Base(f), err)
			continue
		}
		ours, theirs := words(d.Text()), words(string(out))
		s, n := 0, 0
		var missing []string
		for w, c := range theirs {
			n += c
			s += min(c, ours[w])
			if ours[w] < c && len(missing) < 6 {
				missing = append(missing, w)
			}
		}
		extra := 0
		for w, c := range ours {
			extra += max(0, c-theirs[w])
		}
		same += s
		all += n
		if s < n || extra > 0 {
			t.Logf("%s: %d/%d, %d extra; missing e.g. %q", filepath.Base(f), s, n, extra, missing)
		}
	}
	t.Logf("overall %d/%d words agree (%.3f)", same, all, float64(same)/float64(max(all, 1)))
}
