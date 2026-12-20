package highlight

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestVSCodeDiff compares the tokenizer with vscode-textmate. Set
// HL_DIFF=dir to a directory holding ref.jsonl and injections.json made by
// testdata/tok.js, and HL_GRAMMARS to npm tm-grammars' grammars directory.
func TestVSCodeDiff(t *testing.T) {
	dir, gdir := os.Getenv("HL_DIFF"), os.Getenv("HL_GRAMMARS")
	if dir == "" || gdir == "" {
		t.Skip("set HL_DIFF and HL_GRAMMARS")
	}
	reg := NewRegistry()
	files, _ := filepath.Glob(filepath.Join(gdir, "*.json"))
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := reg.Add(data); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
	}
	var inj map[string][]string
	if data, err := os.ReadFile(filepath.Join(dir, "injections.json")); err == nil {
		json.Unmarshal(data, &inj)
	}
	for target, list := range inj {
		for _, s := range list {
			reg.AddInjection(target, s)
		}
	}
	f, err := os.Open(filepath.Join(dir, "ref.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<28)
	only := os.Getenv("HL_ONLY")
	var nFiles, nLines, badLines, badFiles, stale int
	for sc.Scan() {
		var c struct {
			Scope string
			File  string
			Lines [][][]any
		}
		if err := json.Unmarshal(sc.Bytes(), &c); err != nil {
			t.Fatal(err)
		}
		if only != "" && !strings.Contains(c.Scope+" "+c.File, only) {
			continue
		}
		g, err := reg.Grammar(c.Scope)
		if err != nil {
			t.Errorf("%s: %v", c.Scope, err)
			continue
		}
		data, err := os.ReadFile(c.File)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(string(data), "\n")
		if len(lines) != len(c.Lines) {
			// The file changed since the reference was made.
			stale++
			continue
		}
		nFiles++
		var st *State
		fileBad := 0
		for i, line := range lines {
			line = strings.TrimSuffix(line, "\r")
			toks, next := g.TokenizeLine(line, st)
			st = next
			nLines++
			want := convertRef(line, c.Lines[i])
			if !sameTokens(toks, want) {
				badLines++
				fileBad++
				if fileBad == 1 && badFiles < 25 {
					t.Errorf("%s %s line %d %q:\n got  %s\n want %s", c.Scope, c.File, i+1, line, fmtTokens(line, toks), fmtTokens(line, want))
				}
			}
		}
		if fileBad > 0 {
			badFiles++
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	t.Logf("%d files, %d lines, %d lines differ in %d files (%d files skipped: changed since the reference was made)", nFiles, nLines, badLines, badFiles, stale)
	if errs := reg.Errors(); len(errs) > 0 {
		t.Logf("%d regexps failed to compile, first: %s", len(errs), errs[0])
	}
}

func convertRef(line string, ref [][]any) []Token {
	_, idx := encode(line + "\n")
	n := len(idx) - 1
	var out []Token
	for _, r := range ref {
		s, e := int(r[0].(float64)), int(r[1].(float64))
		s, e = idx[min(s, n)], idx[min(e, n)]
		s, e = min(s, len(line)), min(e, len(line))
		if e <= s && len(line) > 0 {
			continue
		}
		var scopes []string
		for _, x := range r[2:] {
			scopes = append(scopes, x.(string))
		}
		out = append(out, Token{s, e, scopes})
	}
	return out
}

func sameTokens(a, b []Token) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Start != b[i].Start || a[i].End != b[i].End || strings.Join(a[i].Scopes, " ") != strings.Join(b[i].Scopes, " ") {
			return false
		}
	}
	return true
}

func fmtTokens(line string, ts []Token) string {
	var b strings.Builder
	for _, t := range ts {
		b.WriteString("\n   ")
		b.WriteString(strings.ReplaceAll(line[t.Start:t.End], "\t", "\\t"))
		b.WriteString(" | ")
		b.WriteString(strings.Join(t.Scopes, " "))
	}
	return b.String()
}
