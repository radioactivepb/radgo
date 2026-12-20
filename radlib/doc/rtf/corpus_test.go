package rtf

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode"
)

// TestCorpus compares the words of each RTF_CORPUS/*.rtf file with
// RTF_CORPUS/<RTF_REF>/<name>.txt, a reference text export: "pandoc"
// (the default; pandoc -f rtf -t plain --wrap=none) or "txt" (LibreOffice,
// soffice --convert-to "txt:Text (encoded):UTF8", which also prints list
// labels and deleted tracked changes).
func TestCorpus(t *testing.T) {
	dir := os.Getenv("RTF_CORPUS")
	if dir == "" {
		t.Skip("RTF_CORPUS not set")
	}
	refDir := os.Getenv("RTF_REF")
	if refDir == "" {
		refDir = "pandoc"
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.rtf"))
	var same, total int
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".rtf")
		ref, err := os.ReadFile(filepath.Join(dir, refDir, name+".txt"))
		if err != nil {
			continue
		}
		d, err := ReadFile(f, nil)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		got := wordBag(d.Text())
		want := wordBag(strings.TrimPrefix(string(ref), "\ufeff"))
		n, m := overlap(got, want)
		same += n
		total += m
		if n < m || len(got) > m+m/20 {
			t.Logf("%s: %d/%d words (got %d)", name, n, m, count(got))
			if os.Getenv("RTF_DIFF") != "" {
				for w, c := range want {
					if got[w] < c {
						t.Logf("  missing %q x%d", w, c-got[w])
					}
				}
				for w, c := range got {
					if want[w] < c {
						t.Logf("  extra %q x%d", w, c-want[w])
					}
				}
			}
		}
	}
	t.Logf("total %d/%d words", same, total)
}

var (
	markup     = regexp.MustCompile(`[_^]\(`)
	listMarker = regexp.MustCompile(`^([0-9]+|[a-zA-Z]|[ivxlcIVXLC]+)[.)]$`)
)

// wordBag counts the words of s, ignoring pandoc's plain-text markup
// (^(sup), _(sub), ~~strike~~, table rules), list labels and image
// placeholders, which differ between tools.
func wordBag(s string) map[string]int {
	m := map[string]int{}
	for _, w := range strings.Fields(s) {
		if listMarker.MatchString(w) {
			continue
		}
		w = markup.ReplaceAllString(w, "")
		w = strings.Map(func(r rune) rune {
			if strings.ContainsRune("()~|[]", r) {
				return -1
			}
			return r
		}, w)
		if w == "image" || strings.IndexFunc(w, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) < 0 {
			continue
		}
		m[w]++
	}
	return m
}

func count(m map[string]int) int {
	n := 0
	for _, c := range m {
		n += c
	}
	return n
}

func overlap(got, want map[string]int) (int, int) {
	n, m := 0, 0
	for w, c := range want {
		m += c
		n += min(c, got[w])
	}
	return n, m
}
