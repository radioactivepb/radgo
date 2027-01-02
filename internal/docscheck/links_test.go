// Package docscheck_test checks the repository's documentation: that
// links and the names it points to exist, and what a reader has to open
// to find a symbol.
package docscheck_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode"
)

const root = "../.."

// guides are the hand-written pages that readers are sent to.
func guides(t *testing.T) []string {
	files := []string{"README.md", "API.md", "PROJECT.md", "SUPPORT.md", "SECURITY.md", "MIGRATING.md",
		"radlib/README.md", "radui/README.md"}
	for _, dir := range []string{"docs", "docs/tour", "radlib/docs", "radui/docs"} {
		m, err := filepath.Glob(filepath.Join(root, dir, "*.md"))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range m {
			rel, _ := filepath.Rel(root, f)
			files = append(files, filepath.ToSlash(rel))
		}
	}
	return files
}

var (
	fence    = regexp.MustCompile("(?ms)^\\s*```.*?^\\s*```")
	codeSpan = regexp.MustCompile("`[^`\n]*`")
	link     = regexp.MustCompile(`\]\(([^()\s]+)\)`)
	heading  = regexp.MustCompile(`(?m)^#{1,6} +(.+?) *$`)
)

// anchor is the fragment a heading gets on the forge.
func anchor(h string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(h) {
		switch {
		case r == ' ':
			b.WriteByte('-')
		case r == '-' || r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
		}
	}
	return b.String()
}

func read(t *testing.T, path string) string {
	b, err := os.ReadFile(filepath.Join(root, path))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestLinks(t *testing.T) {
	for _, file := range guides(t) {
		text := codeSpan.ReplaceAllString(fence.ReplaceAllString(read(t, file), ""), "x")
		for _, m := range link.FindAllStringSubmatch(text, -1) {
			u := m[1]
			if strings.Contains(u, "://") || strings.HasPrefix(u, "mailto:") || strings.HasPrefix(u, "<") {
				continue
			}
			path, frag, _ := strings.Cut(u, "#")
			target := file
			if path != "" {
				target = filepath.ToSlash(filepath.Join(filepath.Dir(file), path))
			}
			info, err := os.Stat(filepath.Join(root, target))
			if err != nil {
				t.Errorf("%s: link %s: no %s", file, u, target)
				continue
			}
			if frag == "" || info.Mode()&fs.ModeType != 0 || !strings.HasSuffix(target, ".md") {
				continue
			}
			// gomarkdoc gives each name an anchor of its own.
			found := strings.Contains(read(t, target), `<a name="`+frag+`"></a>`)
			for _, h := range heading.FindAllStringSubmatch(fence.ReplaceAllString(read(t, target), ""), -1) {
				if anchor(h[1]) == frag {
					found = true
				}
			}
			if !found {
				t.Errorf("%s: link %s: no heading for #%s", file, u, frag)
			}
		}
	}
}

// Claude Code and Gemini read their own file; both must lead to
// AGENTS.md, which Codex reads directly, so that a change of tool keeps
// the same instructions.
func TestAgentFiles(t *testing.T) {
	for _, f := range []string{"CLAUDE.md", "GEMINI.md"} {
		if got := strings.TrimSpace(read(t, f)); got != "@./AGENTS.md" {
			t.Errorf("%s = %q, want an import of AGENTS.md only", f, got)
		}
	}
}
