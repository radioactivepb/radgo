package highlight

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"math/rand/v2"
	"os"
	"runtime"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/text/buffer"
)

func testRegistry(t testing.TB) *Registry {
	t.Helper()
	reg := NewRegistry()
	for _, f := range []string{"go.json", "markdown.json", "json.json"} {
		data, err := os.ReadFile("testdata/" + f)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := reg.Add(data); err != nil {
			t.Fatal(err)
		}
	}
	return reg
}

func testTheme(t testing.TB, name string) *Theme {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	th, err := ParseTheme(data)
	if err != nil {
		t.Fatal(err)
	}
	return th
}

// TestGolden compares with vscode-textmate's tokens for the samples in
// testdata (made by testdata/tok.js with ONLY_SCOPES set to the three
// grammars here).
func TestGolden(t *testing.T) {
	reg := testRegistry(t)
	f, err := os.Open("testdata/golden.jsonl.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	sc := bufio.NewScanner(zr)
	sc.Buffer(nil, 1<<24)
	n := 0
	for sc.Scan() {
		var c struct {
			Scope, File string
			Lines       [][][]any
		}
		if err := json.Unmarshal(sc.Bytes(), &c); err != nil {
			t.Fatal(err)
		}
		g, err := reg.Grammar(c.Scope)
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile("testdata/" + c.File)
		if err != nil {
			t.Fatal(err)
		}
		for i, toks := range g.Tokenize(string(data)) {
			line := strings.TrimSuffix(strings.Split(string(data), "\n")[i], "\r")
			want := convertRef(line, c.Lines[i])
			if !sameTokens(toks, want) {
				t.Errorf("%s line %d:\n got  %s\n want %s", c.File, i+1, fmtTokens(line, toks), fmtTokens(line, want))
			}
		}
		n++
	}
	if n != 3 {
		t.Fatalf("%d golden files", n)
	}
	if errs := reg.Errors(); len(errs) > 0 {
		t.Errorf("regexps that failed: %v", errs)
	}
}

func TestEmbedded(t *testing.T) {
	reg := testRegistry(t)
	g, _ := reg.Grammar("text.html.markdown")
	data, _ := os.ReadFile("testdata/sample.md")
	lines := strings.Split(string(data), "\n")
	toks := g.Tokenize(string(data))
	for i, l := range lines {
		if !strings.HasPrefix(l, "func main") {
			continue
		}
		found := false
		for _, tk := range toks[i] {
			if l[tk.Start:tk.End] == "func" && strings.Contains(strings.Join(tk.Scopes, " "), "keyword.function.go") {
				found = true
			}
		}
		if !found {
			t.Fatalf("Go code in a fenced block is not highlighted: %v", toks[i])
		}
		return
	}
	t.Fatal("sample has no Go block")
}

func TestThemeStyles(t *testing.T) {
	reg := testRegistry(t)
	g, _ := reg.Grammar("source.go")
	dark := testTheme(t, "dark-plus.json")
	if !dark.Dark || Hex(dark.Default().Background) != "#1e1e1e" {
		t.Fatalf("dark-plus: dark %v, background %s", dark.Dark, Hex(dark.Default().Background))
	}
	light := testTheme(t, "light-plus.json")
	if light.Dark {
		t.Fatal("light-plus is dark")
	}
	line := `func f() string { return "s" } // c`
	toks, _ := g.TokenizeLine(line, nil)
	want := map[string]string{"func": "#569cd6", `"`: "#ce9178", "//": "#6a9955", "return": "#c586c0"}
	for _, tk := range toks {
		text := line[tk.Start:tk.End]
		if w, ok := want[text]; ok {
			if got := Hex(dark.Style(tk.Scopes).Foreground); got != w {
				t.Errorf("%q: %s, want %s", text, got, w)
			}
			delete(want, text)
		}
	}
	if len(want) > 0 {
		t.Errorf("tokens not found: %v", want)
	}
	spans := dark.Spans(toks)
	if spans[0].Start != 0 || spans[len(spans)-1].End != len(line) {
		t.Fatal("spans do not cover the line")
	}
	for i := 1; i < len(spans); i++ {
		if spans[i].Start != spans[i-1].End || spans[i].Style == spans[i-1].Style {
			t.Fatal("spans not joined")
		}
	}
}

func TestThemeRules(t *testing.T) {
	th, err := ParseTheme([]byte(`{
		"name": "t", "type": "light",
		"colors": {"editor.foreground": "#111111", "editor.background": "#fefefe"},
		"tokenColors": [
			{"scope": "comment", "settings": {"foreground": "#00ff00", "fontStyle": "italic"}},
			{"scope": "string, constant.numeric", "settings": {"foreground": "#abc"}},
			{"scope": "meta.tag string", "settings": {"foreground": "#ff0000", "fontStyle": "bold underline"}},
			{"scope": "a > b", "settings": {"background": "#0000ff80"}},
			{"scope": ["markup.bold"], "settings": {"fontStyle": "bold strikethrough"}}
		]}`))
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		scopes []string
		fg, bg string
		fs     FontStyle
	}{
		{[]string{"source.x"}, "#111111", "#fefefe", 0},
		{[]string{"source.x", "comment.line"}, "#00ff00", "#fefefe", Italic},
		{[]string{"source.x", "string.quoted"}, "#aabbcc", "#fefefe", 0},
		{[]string{"source.x", "meta.tag.html", "string.quoted"}, "#ff0000", "#fefefe", Bold | Underline},
		{[]string{"source.x", "constant.numeric.int"}, "#aabbcc", "#fefefe", 0},
		{[]string{"a", "b"}, "#111111", "#0000ff80", 0},
		{[]string{"a", "x", "b"}, "#111111", "#fefefe", 0},
		{[]string{"markup.bold"}, "#111111", "#fefefe", Bold | Strikethrough},
	}
	for _, c := range cases {
		s := th.Style(c.scopes)
		if Hex(s.Foreground) != c.fg || Hex(s.Background) != c.bg || s.FontStyle != c.fs {
			t.Errorf("%v: %s %s %d, want %s %s %d", c.scopes, Hex(s.Foreground), Hex(s.Background), s.FontStyle, c.fg, c.bg, c.fs)
		}
	}
}

func TestPlist(t *testing.T) {
	grammar := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
	<key>scopeName</key><string>source.demo</string>
	<key>fileTypes</key><array><string>demo</string></array>
	<key>patterns</key><array>
		<dict><key>match</key><string>\b(if|else)\b</string><key>name</key><string>keyword.demo</string></dict>
		<dict><key>begin</key><string>"</string><key>end</key><string>"</string><key>name</key><string>string.demo</string>
			<key>patterns</key><array><dict><key>include</key><string>#escape</string></dict></array></dict>
	</array>
	<key>repository</key><dict>
		<key>escape</key><dict><key>match</key><string>\\.</string><key>name</key><string>constant.character.escape.demo</string></dict>
	</dict>
</dict></plist>`
	reg := NewRegistry()
	scope, err := reg.Add([]byte(grammar))
	if err != nil || scope != "source.demo" {
		t.Fatal(scope, err)
	}
	g := reg.ForFile("x/y.demo", "")
	if g == nil {
		t.Fatal("ForFile")
	}
	toks, _ := g.TokenizeLine(`if "a\"b" else`, nil)
	var got []string
	for _, tk := range toks {
		got = append(got, strings.Join(tk.Scopes[1:], "+"))
	}
	want := "keyword.demo,,string.demo,string.demo,string.demo+constant.character.escape.demo,string.demo,string.demo,,keyword.demo"
	if strings.Join(got, ",") != want {
		t.Fatalf("got %v\nwant %s", got, want)
	}
	theme := `<plist version="1.0"><dict><key>name</key><string>P</string><key>settings</key><array>
		<dict><key>settings</key><dict><key>foreground</key><string>#FFFFFF</string><key>background</key><string>#000000</string></dict></dict>
		<dict><key>scope</key><string>keyword</string><key>settings</key><dict><key>foreground</key><string>#FF0000</string></dict></dict>
	</array></dict></plist>`
	th, err := ParseTheme([]byte(theme))
	if err != nil {
		t.Fatal(err)
	}
	if !th.Dark || Hex(th.Style(toks[0].Scopes).Foreground) != "#ff0000" {
		t.Fatal("plist theme")
	}
}

func TestSelectors(t *testing.T) {
	cases := []struct {
		sel    string
		scopes string
		want   bool
		prio   int
	}{
		{"source.go", "source.go string", true, 0},
		{"source.go -string", "source.go string.quoted", false, 0},
		{"source.go -string", "source.go comment", true, 0},
		{"L:text.html.markdown", "text.html.markdown meta.p", true, -1},
		{"R:source (comment | string)", "source.js string", true, 1},
		{"source string", "string source", false, 0},
		{"source.go, text.md", "text.md", true, 0},
	}
	for _, c := range cases {
		ms := parseSelector(c.sel)
		got := false
		prio := 0
		for _, m := range ms {
			if m.match(strings.Fields(c.scopes)) {
				got, prio = true, m.priority
				break
			}
		}
		if got != c.want || got && prio != c.prio {
			t.Errorf("%q on %q: %v %d, want %v %d", c.sel, c.scopes, got, prio, c.want, c.prio)
		}
	}
}

func TestHighlighterIncremental(t *testing.T) {
	reg := testRegistry(t)
	g, _ := reg.Grammar("source.go")
	src, _ := os.ReadFile("testdata/sample.go")
	r := rand.New(rand.NewPCG(1, 2))
	pieces := []string{"\"", "`", "/*", "*/", "\n", "func ", "x", "}", "{", "// ", "'a'", "\n\n", "0x1f"}
	for round := 0; round < 20; round++ {
		buf := buffer.New(bytes.Clone(src))
		h := NewHighlighter(g, buf)
		for step := 0; step < 30; step++ {
			// Read some lines, then edit.
			for k := 0; k < 3; k++ {
				h.Line(r.IntN(buf.LineCount()))
			}
			off := r.IntN(buf.Len() + 1)
			if r.IntN(3) == 0 && buf.Len() > 0 {
				n := min(r.IntN(8), buf.Len()-off)
				buf.Delete(off, n)
			} else {
				buf.InsertString(off, pieces[r.IntN(len(pieces))])
			}
			if r.IntN(4) == 0 {
				buf.Undo()
			}
			want := g.Tokenize(buf.String())
			for i := buf.LineCount() - 1; i >= 0; i -= 1 + r.IntN(3) {
				if got := h.Line(i); !sameTokens(got, want[i]) {
					t.Fatalf("round %d step %d line %d: %v, want %v", round, step, i, got, want[i])
				}
			}
		}
		if !h.Advance(1 << 20) {
			t.Fatal("Advance")
		}
		h.Close()
	}
}

func TestLongLine(t *testing.T) {
	reg := testRegistry(t)
	g, _ := reg.Grammar("source.go")
	buf := buffer.NewString("/* open\n" + strings.Repeat("x", 100) + "\nclose */")
	h := NewHighlighter(g, buf)
	h.MaxLineLength = 50
	toks := h.Line(1)
	if len(toks) != 1 || toks[0].End != 100 || !strings.Contains(strings.Join(toks[0].Scopes, " "), "comment.block") {
		t.Fatal(toks)
	}
}

func TestHTML(t *testing.T) {
	reg := testRegistry(t)
	g, _ := reg.Grammar("source.go")
	var b strings.Builder
	if err := WriteHTML(&b, g, testTheme(t, "dark-plus.json"), "x := \"<a&b>\"\nreturn"); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, want := range []string{`<pre style="background-color:#1e1e1e;color:#d4d4d4"><code>`, `&lt;a&amp;b&gt;`, `<span style="color:#c586c0">return</span>`} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in %s", want, out)
		}
	}
}

func FuzzTokenize(f *testing.F) {
	reg := testRegistry(f)
	g, _ := reg.Grammar("text.html.markdown")
	data, _ := os.ReadFile("testdata/sample.md")
	f.Add(string(data))
	f.Add("```go\nfunc x() { `\n")
	f.Fuzz(func(t *testing.T, text string) {
		var st *State
		for _, line := range strings.Split(text, "\n") {
			var toks []Token
			toks, st = g.TokenizeLine(line, st)
			pos := 0
			for _, tk := range toks {
				if tk.Start != pos || tk.End < tk.Start || tk.End > len(line) {
					t.Fatalf("tokens %v do not tile %q", toks, line)
				}
				pos = tk.End
			}
			if pos != len(line) {
				t.Fatalf("tokens %v end at %d of %d", toks, pos, len(line))
			}
		}
	})
}

// An edit within a line used to copy the whole line table (every edit in
// a 200,000 line buffer allocated 8 MB), so typing was not "a line or
// two" of work.
func TestHighlighterEditDoesNotCopyLines(t *testing.T) {
	reg := testRegistry(t)
	g, _ := reg.Grammar("source.json")
	buf := buffer.NewString(strings.Repeat("{\"a\": 1}\n", 20000))
	h := NewHighlighter(g, buf)
	h.Line(1000) // tokenize the first 1000 lines before measuring
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for i := 0; i < 50; i++ {
		buf.InsertString(1000+i, "x") // inside one line
		h.Line(1000)
	}
	runtime.ReadMemStats(&after)
	if kb := (after.TotalAlloc - before.TotalAlloc) >> 10; kb > 4096 { // the race detector adds some
		t.Errorf("50 edits allocated %d KB", kb)
	}
	buf.InsertString(5, "\n")
	buf.Delete(2000, 12) // across a line break
	want := g.Tokenize(buf.String())
	if h.Line(buf.LineCount()-1) == nil && len(want[len(want)-1]) > 0 {
		t.Error("last line")
	}
	for _, i := range []int{0, 1, 1000, 1001, 15000, buf.LineCount() - 1} {
		if got := h.Line(i); !sameTokens(got, want[i]) {
			t.Errorf("line %d: %v, want %v", i, got, want[i])
		}
	}
}
