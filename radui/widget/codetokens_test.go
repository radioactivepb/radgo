package widget

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/text/buffer"
	"git.radon.win/radon/radgo/radui/gfx"
)

func tokenColor(kind int) gfx.Color { return gfx.RGB(200, uint8(kind), 0) }

func tokenStyle(kind int) TextStyle { return TextStyle{Color: tokenColor(kind)} }

// tokenEditor returns an editor whose text is s without the brackets, and
// with a token for each [bracketed] part.
func tokenEditor(s string) *CodeEditor {
	c := NewCodeEditor()
	var toks []CodeToken
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '[':
			toks = append(toks, CodeToken{Start: b.Len(), Kind: len(toks)})
		case ']':
			toks[len(toks)-1].End = b.Len()
		default:
			b.WriteRune(r)
		}
	}
	c.SetText(b.String())
	c.SetTokens(toks, tokenStyle)
	return c
}

// showTokens is the text with its tokens in brackets.
func showTokens(c *CodeEditor) string {
	text, at := c.Text(), 0
	var b strings.Builder
	for _, t := range c.Tokens() {
		b.WriteString(text[at:t.Start] + "[" + text[t.Start:t.End] + "]")
		at = t.End
	}
	return b.String() + text[at:]
}

func TestCodeTokensFollowEdits(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		off, del   int
		ins, want  string
	}{
		{"typing on a word", "a [foo] b", 5, 0, "d", "a [food] b"},
		{"typing before a word", "a [foo] b", 2, 0, "x", "a [xfoo] b"},
		{"typing in a word", "a [foo] b", 3, 0, "x", "a [fxoo] b"},
		{"not a letter after it", "a [foo] b", 5, 0, "(", "a [foo]( b"},
		{"a word and more after it", "a [foo] b", 5, 0, "d(x", "a [food](x b"},
		{"more and a word before it", "a [foo] b", 2, 0, "x.y", "a x.[yfoo] b"},
		{"a letter after a sign", "a [+] b", 3, 0, "x", "a [+]x b"},
		{"another alphabet", "a [foo] b", 5, 0, "é日", "a [fooé日] b"},
		{"backspace", "a [foo] b", 4, 1, "", "a [fo] b"},
		{"deleted", "a [foo] b", 2, 3, "", "a  b"},
		{"replaced", "a [foo] b", 2, 3, "bar", "a bar b"},
		{"its end replaced", "a [foobar] b", 5, 3, "d()", "a [food]() b"},
		{"its start replaced", "a [foobar] b", 1, 4, "(x", "a([xbar] b"},
		{"its middle deleted", "a [foobar] b", 3, 4, "", "a [fr] b"},
		{"Enter in a word", "a [foobar] b", 5, 0, "\n\t", "a [foo]\n\tbar b"},
		{"Enter after a word", "a [foo] b", 5, 0, "\n", "a [foo]\n b"},
		{"a line above", "a\n[foo] [b]", 0, 0, "x\ny\n", "x\ny\na\n[foo] [b]"},
		{"two words joined", "[foo] [bar] [c]", 3, 1, "", "[foo][bar] [c]"},
		{"a word between tokens that touch", "[a][b]", 1, 0, "x", "[ax][b]"},
		{"several deleted", "[a] [b] [c] [d]", 2, 3, "", "[a]  [d]"},
		{"from one into another", "[abc] x [def]", 2, 5, "", "[ab][ef]"},
	} {
		c := tokenEditor(tc.text)
		c.Buffer().ReplaceString(tc.off, tc.del, tc.ins)
		if got := showTokens(c); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
	c := tokenEditor("[foo] b")
	c.SetText("foo b")
	if got := showTokens(c); got != "foo b" {
		t.Errorf("after SetText: %q", got)
	}
}

// TestCodeTokensModel makes random edits and checks that the tokens, which
// move only near an edit, are where moving all of them would put them.
func TestCodeTokensModel(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	pieces := []string{"a", "bc", "é", " ", "\n", "(", "x y", "z\nw", "+", ""}
	for range 60 {
		var text strings.Builder
		for range 40 {
			w := pieces[r.IntN(len(pieces))]
			if r.IntN(2) == 0 && w != "" && !strings.Contains(w, "\n") {
				w = "[" + w + "]"
			}
			text.WriteString(w)
		}
		c := tokenEditor(text.String())
		all := &codeTokens{}
		if c.tokens != nil {
			all.toks = slices.Clone(c.tokens.toks)
		}
		c.buf.Watch(func(ch buffer.Change) {
			all.gap = len(all.toks) // every token says where it is
			all.shift = 0
			all.change(c.buf, ch)
			for i := range all.toks {
				all.toks[i] = all.at(i)
			}
		})
		for step := range 60 {
			switch n := c.buf.Len(); r.IntN(8) {
			case 0:
				c.buf.Undo()
			case 1:
				at := r.IntN(n + 1)
				c.buf.Apply([]buffer.Edit{{Off: at / 2, Text: []byte("q")}, {Off: at, Len: (n - at) / 4, Text: []byte("r\n")}})
			default:
				at := r.IntN(n + 1)
				c.buf.ReplaceString(at, r.IntN(min(4, n-at)+1), pieces[r.IntN(len(pieces))])
			}
			at := 0
			var want []CodeToken
			for _, k := range all.toks {
				if k.Start < at || k.End < k.Start || k.End > c.buf.Len() {
					t.Fatalf("step %d: token %+v after %d in %d bytes", step, k, at, c.buf.Len())
				}
				at = k.End
				if k.Start < k.End {
					want = append(want, k)
				}
			}
			if got := c.Tokens(); !slices.Equal(got, want) {
				t.Fatalf("step %d: %v, want %v", step, got, want)
			}
		}
	}
}

// spanColors lists the colours of the line as laid out, "text:R,G,B", for
// parts that have one.
func spanColors(c *CodeEditor, ln int) string {
	src := c.lineText(ln)
	st, _ := c.lineStyles(ln, src)
	var out []string
	for _, s := range st {
		if s.Color.A != 0 {
			out = append(out, fmt.Sprintf("%s:%d,%d,%d", src[s.Start:s.End], s.Color.R, s.Color.G, s.Color.B))
		}
	}
	return strings.Join(out, " ")
}

type lineStyler struct{ st []TextStyle }

func (l lineStyler) TextChanged(int, int, string)      {}
func (l lineStyler) StyleLine(int, string) []TextStyle { return l.st }

// TestCodeTokensLayers checks that tokens lie over the styler's colours and
// under decorations, and that only lines that look different are laid out
// again.
func TestCodeTokensLayers(t *testing.T) {
	c, _, _ := newTestCode(t, "aa bb cc\nplain\ndd\n")
	c.SetStyler(lineStyler{[]TextStyle{{Start: 0, End: 5, Color: gfx.RGB(1, 1, 1)}}})
	toks := []CodeToken{{0, 2, 7}, {3, 5, 255}, {6, 8, 9}, {15, 17, 0}}
	style := func(kind int) TextStyle {
		if kind == 255 {
			return TextStyle{} // no look: the styler's stays
		}
		return tokenStyle(kind)
	}
	c.SetTokens(toks, style)
	c.SetDecorations("d", []CodeDecoration{{Start: 7, End: 8, Style: TextStyle{Color: gfx.RGB(9, 9, 9)}}})
	if got, want := spanColors(c, 0), "aa:200,7,0  bb:1,1,1 c:200,9,0 c:9,9,9"; got != want {
		t.Errorf("line 0: %q, want %q", got, want)
	}
	for ln := range 3 {
		c.row(ln)
	}
	r0, r2 := c.rows[0], c.rows[2]
	if r0 == nil || r2 == nil {
		t.Fatal("the lines are not cached")
	}
	toks[3].Kind = 5
	c.SetTokens(toks, style)
	if c.rows[0] != r0 || c.rows[2] != nil {
		t.Errorf("laid out again: line 0 %v, line 2 %v", c.rows[0] != r0, c.rows[2] != r2)
	}
	c.SetTokens(nil, nil)
	if c.rows[0] != nil || c.Tokens() != nil {
		t.Error("the tokens still show after they were removed")
	}
}

func TestCodeTokensInput(t *testing.T) {
	c := NewCodeEditor()
	c.SetText("héllo wörld")
	c.SetTokens([]CodeToken{{-5, 2, 1}, {1, 4, 2}, {3, 3, 0}, {6, 4, 0}, {8, 99, 3}, {50, 60, 0}}, tokenStyle)
	if got, want := c.Tokens(), []CodeToken{{0, 2, 1}, {2, 4, 2}, {8, 13, 3}}; !slices.Equal(got, want) {
		t.Errorf("tokens %v, want %v", got, want)
	}
	// Offsets inside a character show from its start.
	if got, want := spanColors(c, 0), "h:200,1,0 él:200,2,0 örld:200,3,0"; got != want {
		t.Errorf("%q, want %q", got, want)
	}
	// Too many, and a line too long.
	c.SetText(strings.Repeat("a ", codeMarkLimit+5))
	toks := make([]CodeToken, codeMarkLimit+5)
	for i := range toks {
		toks[i] = CodeToken{Start: 2 * i, End: 2*i + 1}
	}
	c.SetTokens(toks, tokenStyle)
	if n := len(c.Tokens()); n != codeMarkLimit {
		t.Errorf("%d tokens", n)
	}
	if got := spanColors(c, 0); got != "" {
		t.Errorf("a line of %d bytes shows tokens", c.buf.Len())
	}
}

// BenchmarkCodeTokensRename replaces 10,000 names among 100,000 tokens in
// one edit.
func BenchmarkCodeTokensRename(b *testing.B) {
	text := strings.Repeat("name = other + 1\n", 34_000)
	c := NewCodeEditor()
	c.SetText(text)
	var toks []CodeToken
	for i := 0; i < len(text); i += 17 {
		toks = append(toks, CodeToken{i, i + 4, 0}, CodeToken{i + 7, i + 12, 1}, CodeToken{i + 15, i + 16, 2})
	}
	var es []buffer.Edit
	for i := range 10_000 {
		es = append(es, buffer.Edit{Off: 17 * i, Len: 4, Text: []byte("name")})
	}
	c.SetTokens(toks, tokenStyle)
	for b.Loop() {
		c.buf.Apply(es)
	}
}
