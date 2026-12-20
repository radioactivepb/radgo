package editorconfig

import (
	"encoding/json"
	"os"
	"testing"
)

// TestVimOracle compares Match with the answers of the EditorConfig core
// in Vim 9.1 (testdata/vim-oracle.json, written by testdata/vimoracle)
// on random patterns built to avoid the places where this package
// deliberately differs from that core (see translate).
func TestVimOracle(t *testing.T) {
	file := "testdata/vim-oracle.json"
	if f := os.Getenv("EDITORCONFIG_VIM_ORACLE"); f != "" {
		file = f // a full run: go run ./testdata/vimoracle with VIMORACLE_ALL=1
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var oracle struct {
		Vim      string
		Patterns []struct {
			Glob           string
			Match, NoMatch []string
		}
	}
	if err := json.Unmarshal(data, &oracle); err != nil {
		t.Fatal(err)
	}
	if len(oracle.Patterns) < 300 {
		t.Fatalf("only %d patterns", len(oracle.Patterns))
	}
	// editorconfig-vim's "[!a]" matches '/'; this package's does not.
	negatedExcludesSlash = false
	defer func() { negatedExcludesSlash = true }()
	n, bad := 0, 0
	for _, p := range oracle.Patterns {
		m := compileSection(p.Glob)
		for _, want := range []bool{true, false} {
			names := p.NoMatch
			if want {
				names = p.Match
			}
			for _, name := range names {
				n++
				if m.match(name) != want {
					bad++
					if bad <= 400 {
						t.Errorf("Match(%q, %q) = %v, %s says %v", p.Glob, name, !want, oracle.Vim, want)
					}
				}
			}
		}
	}
	if bad > 0 {
		t.Errorf("%d of %d differ", bad, n)
	}
	t.Logf("%d pairs checked", n)
}
