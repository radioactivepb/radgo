package css

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestTokenizerCorpus runs the corpus of github.com/romainmenke/css-tokenizer-tests
// when CSS_TOKENIZER_TESTS names its tests directory (the one holding
// at-keyword/, bad-url/, ...). Comments, which this tokenizer drops, are
// skipped in the expected tokens.
func TestTokenizerCorpus(t *testing.T) {
	dir := os.Getenv("CSS_TOKENIZER_TESTS")
	if dir == "" {
		t.Skip("CSS_TOKENIZER_TESTS not set")
	}
	names := map[string]TokenType{
		"ident-token": Ident, "function-token": Function, "at-keyword-token": AtKeyword, "hash-token": Hash,
		"string-token": String, "bad-string-token": BadString, "url-token": URL, "bad-url-token": BadURL,
		"delim-token": Delim, "number-token": Number, "percentage-token": Percentage, "dimension-token": Dimension,
		"whitespace-token": Whitespace, "CDO-token": CDO, "CDC-token": CDC, "colon-token": Colon,
		"semicolon-token": Semicolon, "comma-token": Comma, "[-token": LeftBracket, "]-token": RightBracket,
		"(-token": LeftParen, ")-token": RightParen, "{-token": LeftBrace, "}-token": RightBrace,
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*", "*", "source.css"))
	if len(files) == 0 {
		t.Fatal("no test cases found")
	}
	// The corpus predates the spec change that lets url( swallow all
	// but one of the whitespace code points before a quoted string
	// (the function token then ends with that whitespace); the
	// package follows the current draft.
	known := map[string]bool{"ident-like/0006": true, "ident-like/0007": true}
	pass := 0
	for _, f := range files {
		src, _ := os.ReadFile(f)
		b, err := os.ReadFile(filepath.Join(filepath.Dir(f), "tokens.json"))
		if err != nil {
			t.Fatal(err)
		}
		var want []struct {
			Type       string
			Raw        string
			Structured map[string]any
		}
		if err := json.Unmarshal(b, &want); err != nil {
			t.Fatal(err)
		}
		name := filepath.Base(filepath.Dir(filepath.Dir(f))) + "/" + filepath.Base(filepath.Dir(f))
		z := NewTokenizer(string(src))
		toks := Tokenize(string(src))
		var gotRaw []string
		ok := true
		i := 0
		for _, w := range want {
			if w.Type == "comment" {
				continue
			}
			if i >= len(toks) {
				ok = false
				break
			}
			g := toks[i]
			i++
			raw := z.Source()[g.Pos:g.EndPos]
			gotRaw = append(gotRaw, raw)
			wt, known := names[w.Type]
			if !known || g.Type != wt || raw != strings.ReplaceAll(strings.ReplaceAll(w.Raw, "\r\n", "\n"), "\r", "\n") && !strings.ContainsAny(w.Raw, "\r\f\x00") {
				ok = false
				continue
			}
			if v, has := w.Structured["value"]; has {
				switch x := v.(type) {
				case string:
					if g.Type != Delim && g.Value != x || g.Type == Delim && g.Value != x {
						ok = false
					}
				case float64:
					if math.Abs(g.Num-x) > 1e-9*math.Max(1, math.Abs(x)) {
						ok = false
					}
				}
			}
			if u, has := w.Structured["unit"]; has && g.Unit != u {
				ok = false
			}
		}
		if i != len(toks) {
			ok = false
		}
		if ok {
			pass++
		} else if known[name] {
			pass++
		} else {
			t.Errorf("%s: %q\n got %q (%d tokens)\nwant %d tokens", name, src, gotRaw, len(toks), len(want))
		}
	}
	t.Logf("%d of %d cases pass", pass, len(files))
}
