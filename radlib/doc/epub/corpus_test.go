package epub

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
			continue // numbers: pandoc numbers notes and drops page numbers differently
		}
		m[strings.ToLower(w)]++
	}
	return m
}

// TestCorpusPandoc compares the text of each EPUB in $EPUB_CORPUS with
// pandoc's plain-text conversion, as bags of words.
func TestCorpusPandoc(t *testing.T) {
	dir := os.Getenv("EPUB_CORPUS")
	if dir == "" {
		t.Skip("EPUB_CORPUS not set")
	}
	if _, err := exec.LookPath("pandoc"); err != nil {
		t.Skip("pandoc not installed")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.epub"))
	var same, all int
	for _, f := range files {
		b, err := OpenFile(f, nil)
		if err != nil {
			t.Errorf("%s: %v", f, err)
			continue
		}
		text, err := b.Text()
		b.Close()
		if err != nil {
			t.Errorf("%s: %v", f, err)
		}
		out, err := exec.Command("pandoc", "--wrap=none", "-f", "epub", "-t", "plain", f).Output()
		if err != nil {
			t.Logf("%s: pandoc: %v", filepath.Base(f), err)
			continue
		}
		ours, theirs := words(text), words(string(out))
		s, n := 0, 0
		var missing []string
		for w, c := range theirs {
			n += c
			s += min(c, ours[w])
			if ours[w] < c && len(missing) < 8 {
				missing = append(missing, w)
			}
		}
		extra := 0
		for w, c := range ours {
			extra += max(0, c-theirs[w])
		}
		same += s
		all += n
		t.Logf("%s: %d/%d of pandoc's words, %d extra; missing e.g. %q", filepath.Base(f), s, n, extra, missing)
	}
	if all > 0 {
		t.Logf("overall %d/%d (%.3f)", same, all, float64(same)/float64(all))
	}
}
