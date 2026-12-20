package highlight

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestVSCodeThemeDiff compares Theme.Style with the colors and font styles
// vscode-textmate gives each character (testdata/theme.js makes
// tref.jsonl). Needs HL_DIFF, HL_GRAMMARS and HL_THEMES (tm-themes'
// themes directory).
func TestVSCodeThemeDiff(t *testing.T) {
	dir, gdir, tdir := os.Getenv("HL_DIFF"), os.Getenv("HL_GRAMMARS"), os.Getenv("HL_THEMES")
	if dir == "" || gdir == "" || tdir == "" {
		t.Skip("set HL_DIFF, HL_GRAMMARS and HL_THEMES")
	}
	reg := NewRegistry()
	files, _ := filepath.Glob(filepath.Join(gdir, "*.json"))
	for _, f := range files {
		data, _ := os.ReadFile(f)
		reg.Add(data)
	}
	f, err := os.Open(filepath.Join(dir, "tref.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<28)
	themes := map[string]*Theme{}
	var nChars, bad int
	for sc.Scan() {
		var c struct {
			Theme, Scope, File string
			Lines              [][][]any
		}
		if err := json.Unmarshal(sc.Bytes(), &c); err != nil {
			t.Fatal(err)
		}
		th := themes[c.Theme]
		if th == nil {
			data, err := os.ReadFile(filepath.Join(tdir, c.Theme))
			if err != nil {
				t.Fatal(err)
			}
			if th, err = ParseTheme(data); err != nil {
				t.Fatal(err)
			}
			themes[c.Theme] = th
		}
		g, err := reg.Grammar(c.Scope)
		if err != nil {
			t.Fatal(err)
		}
		data, _ := os.ReadFile(c.File)
		lines := strings.Split(string(data), "\n")
		if len(lines) != len(c.Lines) {
			continue // the file changed since the reference was made
		}
		var st *State
		for i, line := range lines {
			line = strings.TrimSuffix(line, "\r")
			toks, next := g.TokenizeLine(line, st)
			st = next
			u, idx := encode(line)
			_ = u
			for _, r := range c.Lines[i] {
				s, e := int(r[0].(float64)), int(r[1].(float64))
				fg, _ := r[2].(string)
				bg, _ := r[3].(string)
				fs := FontStyle(r[4].(float64))
				for k := s; k < e && k < len(idx)-1; k++ {
					b := idx[k]
					var style Style
					found := false
					for _, tk := range toks {
						if b >= tk.Start && b < tk.End {
							style, found = th.Style(tk.Scopes), true
							break
						}
					}
					if !found {
						continue
					}
					nChars++
					if !strings.EqualFold(Hex(style.Foreground), hexOpaque(fg)) || !strings.EqualFold(Hex(style.Background), hexOpaque(bg)) || style.FontStyle != fs {
						bad++
						if bad <= 20 {
							t.Errorf("%s %s line %d col %d: got %s %s %d, want %s %s %d", c.Theme, c.File, i+1, k, Hex(style.Foreground), Hex(style.Background), style.FontStyle, fg, bg, fs)
						}
					}
				}
			}
		}
	}
	t.Logf("%d characters, %d differ", nChars, bad)
}

// hexOpaque normalizes a theme color as vscode-textmate keeps it (upper
// case, as written) to the form Hex prints.
func hexOpaque(s string) string {
	c, ok := parseHex(s)
	if !ok {
		return s
	}
	return Hex(c)
}
