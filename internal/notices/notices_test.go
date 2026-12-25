// Package notices checks that the module's NOTICE is complete.
package notices

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// holder matches a copyright line with a year, up to who holds it.
var holder = regexp.MustCompile(`(?i)copyright[\s(c)©]*\d{4}[\d\s,-]*(?:by\s+)?(\pL[^\n,.(]*)`)

// Every copyright holder that a Go source file names is in NOTICE, so
// that a program shipping NOTICE ships the notice too.
func TestNoticeNamesHolders(t *testing.T) {
	root := filepath.Join("..", "..")
	data, err := os.ReadFile(filepath.Join(root, "NOTICE"))
	if err != nil {
		t.Fatal(err)
	}
	norm := func(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }
	notice := norm(string(data))
	found := 0
	for _, tree := range []string{"radlib", "radui", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, tree), func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && d.Name() == "testdata" {
				return filepath.SkipDir
			}
			if d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return nil
			}
			src, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			for _, m := range holder.FindAllStringSubmatch(string(src), -1) {
				found++
				if !strings.Contains(notice, norm(m[1])) {
					t.Errorf("%s: %q is not in NOTICE", p, m[1])
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if found < 10 {
		t.Errorf("only %d copyright lines found: does the pattern still match?", found)
	}
}
