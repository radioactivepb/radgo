package highlight_test

import (
	"fmt"
	"os"
	"strings"

	"git.radon.win/radon/radgo/radlib/text/buffer"
	"git.radon.win/radon/radgo/radlib/text/highlight"
)

func mustRead(name string) []byte {
	b, err := os.ReadFile(name)
	if err != nil {
		panic(err)
	}
	return b
}

func goGrammar() *highlight.Grammar {
	reg := highlight.NewRegistry()
	if _, err := reg.Add(mustRead("testdata/go.json")); err != nil {
		panic(err)
	}
	g, err := reg.Grammar("source.go")
	if err != nil {
		panic(err)
	}
	return g
}

func Example() {
	g := goGrammar()
	th, err := highlight.ParseTheme(mustRead("testdata/dark-plus.json"))
	if err != nil {
		panic(err)
	}
	line := `x := "hi" // greet`
	toks, _ := g.TokenizeLine(line, nil)
	for _, sp := range th.Spans(toks) {
		fmt.Printf("%-10q %s\n", line[sp.Start:sp.End], highlight.Hex(sp.Style.Foreground))
	}
	// Output:
	// "x"        #9cdcfe
	// " := "     #d4d4d4
	// "\"hi\""   #ce9178
	// " "        #d4d4d4
	// "// greet" #6a9955
}

func ExampleGrammar_TokenizeLine() {
	g := goGrammar()
	var st *highlight.State
	for _, line := range []string{"/* a", "b */ x"} {
		var toks []highlight.Token
		toks, st = g.TokenizeLine(line, st)
		for _, t := range toks {
			fmt.Printf("%q %s\n", line[t.Start:t.End], t.Scopes[len(t.Scopes)-1])
		}
	}
	// Output:
	// "/*" punctuation.definition.comment.go
	// " a" comment.block.go
	// "b " comment.block.go
	// "*/" punctuation.definition.comment.go
	// " " source.go
	// "x" variable.other.go
}

func ExampleRegistry_ForFile() {
	reg := highlight.NewRegistry()
	for _, f := range []string{"testdata/go.json", "testdata/json.json", "testdata/markdown.json"} {
		if _, err := reg.Add(mustRead(f)); err != nil {
			panic(err)
		}
	}
	// VS Code's grammars keep their extensions outside the grammar file.
	reg.AddFileTypes("source.go", "go")
	reg.AddFileTypes("source.json", "json", ".jsonc")
	reg.AddFileTypes("text.html.markdown", "md", "markdown")
	for _, name := range []string{"main.go", "package.json", "README.md", "notes.txt"} {
		if g := reg.ForFile(name, ""); g != nil {
			fmt.Println(name, g.ScopeName())
		} else {
			fmt.Println(name, "no grammar")
		}
	}
	// Output:
	// main.go source.go
	// package.json source.json
	// README.md text.html.markdown
	// notes.txt no grammar
}

func ExampleWriteHTML() {
	g := goGrammar()
	th, _ := highlight.ParseTheme(mustRead("testdata/light-plus.json"))
	var b strings.Builder
	highlight.WriteHTML(&b, g, th, "return nil")
	fmt.Println(b.String())
	// Output:
	// <pre style="background-color:#ffffff;color:#000000"><code><span style="color:#af00db">return</span> <span style="color:#0000ff">nil</span></code></pre>
}

func ExampleHighlighter() {
	g := goGrammar()
	buf := buffer.NewString("a := 1\nb := `x\ny`\n")
	h := highlight.NewHighlighter(g, buf)
	defer h.Close()

	show := func() {
		for i := 0; i < buf.LineCount(); i++ {
			line := buf.Line(i)
			var parts []string
			for _, t := range h.Line(i) {
				parts = append(parts, fmt.Sprintf("%q:%s", line[t.Start:t.End], t.Scopes[len(t.Scopes)-1]))
			}
			fmt.Println(i, strings.Join(parts, " "))
		}
	}
	show()
	// Closing the raw string early changes how the next line highlights.
	buf.InsertString(len("a := 1\nb := `x"), "`")
	fmt.Println("--")
	show()
	// Output:
	// 0 "a":variable.other.assignment.go " ":source.go ":=":keyword.operator.assignment.go " ":source.go "1":constant.numeric.decimal.go
	// 1 "b":variable.other.assignment.go " ":source.go ":=":keyword.operator.assignment.go " ":source.go "`":punctuation.definition.string.begin.go "x":string.quoted.raw.go
	// 2 "y":string.quoted.raw.go "`":punctuation.definition.string.end.go
	// 3 "":source.go
	// --
	// 0 "a":variable.other.assignment.go " ":source.go ":=":keyword.operator.assignment.go " ":source.go "1":constant.numeric.decimal.go
	// 1 "b":variable.other.assignment.go " ":source.go ":=":keyword.operator.assignment.go " ":source.go "`":punctuation.definition.string.begin.go "x":string.quoted.raw.go "`":punctuation.definition.string.end.go
	// 2 "y":variable.other.go "`":punctuation.definition.string.begin.go
	// 3 "":string.quoted.raw.go
}
