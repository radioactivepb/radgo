package docscheck_test

import (
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var (
	goBlock = regexp.MustCompile("(?ms)^```go\n(.*?)^```")
	imgSrc  = regexp.MustCompile(`<img src="([^"]+)"`)
)

// trimmed is code with each line's indentation and the blank lines left
// out, so that a piece of a program can be shown out of its block.
func trimmed(code string) string {
	var b strings.Builder
	b.WriteByte('\n')
	for _, line := range strings.Split(code, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			b.WriteString(line + "\n")
		}
	}
	return b.String()
}

// TestTour checks that the Go code a chapter of docs/tour shows is in that
// chapter's program, or in the package the programs share, and that its
// picture exists.
func TestTour(t *testing.T) {
	const programs = "radui/examples/tour"
	chapters, err := filepath.Glob(filepath.Join(root, "docs/tour/[0-9]*.md"))
	if err != nil {
		t.Fatal(err)
	}
	dirs, err := filepath.Glob(filepath.Join(root, programs, "[0-9]*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) == 0 || len(chapters) != len(dirs) {
		t.Fatalf("%d chapters for %d programs", len(chapters), len(dirs))
	}
	for _, file := range chapters {
		name := strings.TrimSuffix(filepath.Base(file), ".md")
		files, err := filepath.Glob(filepath.Join(root, programs, name, "*.go"))
		if err != nil || len(files) == 0 {
			t.Errorf("%s: no program: %v", name, err)
			continue
		}
		files = append(files, filepath.Join(root, programs, "packing/packing.go"))
		var sources []string
		for _, f := range files {
			src, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			sources = append(sources, trimmed(string(src)))
		}
		text := read(t, path.Join("docs/tour", name+".md"))
		blocks := goBlock.FindAllStringSubmatch(text, -1)
		if len(blocks) == 0 {
			t.Errorf("%s: shows no code", name)
		}
	block:
		for _, m := range blocks {
			for _, src := range sources {
				if strings.Contains(src, trimmed(m[1])) {
					continue block
				}
			}
			t.Errorf("%s: shows code that is not in its program:\n%s", name, m[1])
		}
		for _, img := range imgSrc.FindAllStringSubmatch(text, -1) {
			if _, err := os.Stat(filepath.Join(root, "docs/tour", img[1])); err != nil {
				t.Errorf("%s: %v", name, err)
			}
		}
	}
}
