// Command oracle records what git and bash answer for text/glob's test
// corpus (corpus.json, our own inputs) and for seeded random inputs, into
// ../oracle.json, which oracle_test.go reads. git and bash are run as
// programs; none of their source or test data is used.
//
// Run from text/glob: go run ./testdata/oracle > testdata/oracle.json
// It needs git and bash on PATH and records their versions.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type corpus struct {
	Patterns    []string
	Names       []string
	IgnoreCases []struct {
		Name  string
		Files map[string]string
		Paths []string
	}
	Braces []string
}

// Verdict is check-ignore's answer for one path: the deciding rule, or
// an empty Pattern when none matched.
type Verdict struct {
	Path    string `json:"path"`
	Source  string `json:"source,omitempty"`
	Line    string `json:"line,omitempty"`
	Pattern string `json:"pattern,omitempty"`
}

type patternCase struct {
	Pattern  string    `json:"pattern"`
	ICase    bool      `json:"icase"`
	Verdicts []Verdict `json:"verdicts"`
}

type ignoreCase struct {
	Name     string            `json:"name"`
	ICase    bool              `json:"icase"`
	Files    map[string]string `json:"files"`
	Verdicts []Verdict         `json:"verdicts"`
	Dirs     []string          `json:"dirs"`
}

type braceCase struct {
	Pattern string   `json:"pattern"`
	Bash    []string `json:"bash"`
}

func main() {
	var c corpus
	b, err := os.ReadFile("testdata/oracle/corpus.json")
	check(err)
	check(json.Unmarshal(b, &c))
	gitVersion, err := exec.Command("git", "--version").Output()
	check(err)
	bashVersion, err := exec.Command("bash", "-c", "echo $BASH_VERSION").Output()
	check(err)

	r := rand.New(rand.NewPCG(343, 2))
	patterns := c.Patterns
	names := c.Names
	for range 200 {
		patterns = append(patterns, randString(r, "ab*?/[]!-\\.", 8))
	}
	for range 60 {
		names = append(names, randString(r, "ab/.", 8))
	}

	var out struct {
		Git      string        `json:"git"`
		Bash     string        `json:"bash"`
		Patterns []patternCase `json:"patterns"`
		Ignore   []ignoreCase  `json:"ignore"`
		Braces   []braceCase   `json:"braces"`
	}
	out.Git = strings.TrimSpace(string(gitVersion))
	out.Bash = strings.TrimSpace(string(bashVersion))

	// Pattern cases: the rule "/PATTERN" in the root .gitignore, every
	// valid name and its parent directories asked of check-ignore.
	var paths []string
	seen := map[string]bool{}
	for _, n := range names {
		if !fs.ValidPath(n) || n == "." || strings.ContainsAny(n, "\r\n") {
			continue
		}
		for i := 0; i <= len(n); i++ {
			if i == len(n) || n[i] == '/' {
				if p := n[:i]; !seen[p] {
					seen[p] = true
					paths = append(paths, p)
				}
			}
		}
	}
	for _, p := range patterns {
		if p == "" || strings.HasPrefix(p, "/") || strings.HasSuffix(p, "/") || strings.HasSuffix(p, " ") ||
			strings.ContainsAny(p, "\r\n{}") || strings.HasSuffix(p, "\\") && !strings.HasSuffix(p, "\\\\") {
			continue
		}
		for _, icase := range []bool{false, true} {
			v := checkIgnore(map[string]string{".gitignore": "/" + p + "\n"}, paths, nil, icase)
			out.Patterns = append(out.Patterns, patternCase{p, icase, v})
		}
	}

	// Ignore cases from the corpus, then random rule files.
	type icase struct {
		name  string
		files map[string]string
		paths []string
	}
	var cases []icase
	for _, ic := range c.IgnoreCases {
		cases = append(cases, icase{ic.Name, ic.Files, ic.Paths})
	}
	for i := range 150 {
		files := map[string]string{}
		for _, f := range []string{".gitignore", "a/.gitignore", "a/b/.gitignore"} {
			if r.IntN(3) == 0 && f != ".gitignore" {
				continue
			}
			var lines []string
			for range 1 + r.IntN(4) {
				lines = append(lines, randString(r, "ab*?/!.\\[]", 6))
			}
			files[f] = strings.Join(lines, "\n") + "\n"
		}
		var ps []string
		for range 20 {
			p := randString(r, "ab/", 7)
			if fs.ValidPath(p) && p != "." {
				if r.IntN(2) == 0 {
					p += "/"
				}
				ps = append(ps, p)
			}
		}
		cases = append(cases, icase{fmt.Sprint("random ", i), files, ps})
	}
	for _, ic := range cases {
		var ps, dirs []string
		for _, p := range ic.paths {
			if d, ok := strings.CutSuffix(p, "/"); ok {
				dirs = append(dirs, d)
				ps = append(ps, d)
			} else {
				ps = append(ps, p)
			}
		}
		for _, icase := range []bool{false, true} {
			v := checkIgnore(ic.files, ps, dirs, icase)
			if v == nil {
				continue // the tree could not be built (a path is both file and directory)
			}
			out.Ignore = append(out.Ignore, ignoreCase{ic.name, icase, ic.files, v, dirs})
		}
	}

	for _, p := range c.Braces {
		o, err := exec.Command("bash", "--norc", "-c", "set -f; printf '%s\\n' "+p).Output()
		check(err)
		out.Braces = append(out.Braces, braceCase{p, strings.Split(strings.TrimSuffix(string(o), "\n"), "\n")})
	}

	enc := json.NewEncoder(os.Stdout)
	check(enc.Encode(out))
}

func randString(r *rand.Rand, alphabet string, max int) string {
	n := 1 + r.IntN(max)
	b := make([]byte, n)
	for i := range b {
		b[i] = alphabet[r.IntN(len(alphabet))]
	}
	return string(b)
}

// checkIgnore builds a repository with files (ignore files by path) and
// the given paths (dirs as directories, the rest as files), and returns
// check-ignore's verdicts for paths. It returns nil if the tree cannot be
// built.
func checkIgnore(files map[string]string, paths, dirs []string, icase bool) []Verdict {
	dir, err := os.MkdirTemp("", "glob-oracle")
	check(err)
	defer os.RemoveAll(dir)
	run(dir, nil, "git", "init", "-q", ".")
	isDir := map[string]bool{}
	for _, d := range dirs {
		isDir[d] = true
	}
	for _, p := range paths {
		for i := 0; i < len(p); i++ {
			if p[i] == '/' {
				isDir[p[:i]] = true
			}
		}
	}
	for f := range files {
		for i := 0; i < len(f); i++ {
			if f[i] == '/' {
				isDir[f[:i]] = true
			}
		}
	}
	for d := range isDir {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			return nil
		}
	}
	for _, p := range paths {
		if !isDir[p] {
			if err := os.WriteFile(filepath.Join(dir, p), nil, 0o644); err != nil {
				return nil
			}
		}
	}
	for f, data := range files {
		if err := os.WriteFile(filepath.Join(dir, f), []byte(data), 0o644); err != nil {
			return nil
		}
	}
	var in bytes.Buffer
	for _, p := range paths {
		in.WriteString(p)
		in.WriteByte(0)
	}
	o := run(dir, &in, "git", "-c", fmt.Sprint("core.ignorecase=", icase), "-c", "core.excludesFile=/dev/null",
		"check-ignore", "--no-index", "-v", "-n", "-z", "--stdin")
	f := strings.Split(string(o), "\x00")
	var v []Verdict
	for i := 0; i+3 < len(f); i += 4 {
		v = append(v, Verdict{Source: f[i], Line: f[i+1], Pattern: f[i+2], Path: f[i+3]})
	}
	return v
}

func run(dir string, stdin *bytes.Buffer, name string, args ...string) []byte {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	if stdin != nil {
		cmd.Stdin = stdin
	}
	cmd.Stderr = os.Stderr
	o, err := cmd.Output()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok && ee.ExitCode() == 1 {
			return o // check-ignore: nothing ignored
		}
		check(err)
	}
	return o
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
