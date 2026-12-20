package docx

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unicode"
)

// words splits text into words for comparison, dropping punctuation.
func words(s string) map[string]int {
	m := map[string]int{}
	for _, w := range strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if len([]rune(w)) == 1 || strings.Trim(w, "0123456789") == "" {
			continue // list numbers and letters, which pandoc writes out
		}
		m[strings.ToLower(w)]++
	}
	return m
}

// TestCorpusPandoc compares the words of each DOCX file in $DOCX_CORPUS
// with pandoc's plain-text conversion of it.
func TestCorpusPandoc(t *testing.T) {
	dir := os.Getenv("DOCX_CORPUS")
	if dir == "" {
		t.Skip("DOCX_CORPUS not set")
	}
	if _, err := exec.LookPath("pandoc"); err != nil {
		t.Skip("pandoc not installed")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.docx"))
	var sumSame, sumAll int
	for _, f := range files {
		doc, err := ReadFile(f, nil)
		if err != nil {
			t.Errorf("%s: %v", filepath.Base(f), err)
			continue
		}
		out, err := exec.Command("pandoc", "--wrap=none", "-t", "plain", f).Output()
		if err != nil {
			t.Logf("%s: pandoc failed: %v", filepath.Base(f), err)
			continue
		}
		ours, theirs := words(doc.Text()), words(string(out))
		same, all := 0, 0
		var missing, extra []string
		for w, n := range theirs {
			all += n
			same += min(n, ours[w])
			if ours[w] < n {
				missing = append(missing, w)
			}
		}
		for w, n := range ours {
			if n > theirs[w] {
				all += n - theirs[w]
				extra = append(extra, w)
			}
		}
		sumSame += same
		sumAll += all
		if all > 0 && float64(same)/float64(all) < 0.97 {
			t.Logf("%s: %d/%d words agree; missing %v; extra %v", filepath.Base(f), same, all, trim(missing), trim(extra))
		}
	}
	t.Logf("overall %d/%d words agree (%.3f)", sumSame, sumAll, float64(sumSame)/float64(max(sumAll, 1)))
}

func trim(s []string) []string {
	if len(s) > 12 {
		return append(s[:12], "...")
	}
	return s
}
