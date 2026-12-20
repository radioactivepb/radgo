package grammars_test

import (
	"fmt"
	"os"

	"git.radon.win/radon/radlib-go/v2/text/highlight"
	"git.radon.win/radon/radlib-go/v2/text/highlight/grammars"
	"git.radon.win/radon/radlib-go/v2/text/highlight/themes"
)

func Example() {
	g := grammars.ForFile("main.go", "")
	highlight.WriteHTML(os.Stdout, g, themes.LightPlus(), "return nil")
	fmt.Println()
	// Output:
	// <pre style="background-color:#ffffff;color:#000000"><code><span style="color:#af00db">return</span> <span style="color:#0000ff">nil</span></code></pre>
}

func ExampleFenceLanguage() {
	// The info string of a Markdown fence such as ```rust title="main.rs".
	l, ok := grammars.Lookup(grammars.FenceLanguage(`rust title="main.rs"`))
	fmt.Println(l.Title, l.Scope, ok)
	// Output:
	// Rust source.rust true
}

func ExampleLanguageForFile() {
	for _, name := range []string{"README.md", "Cargo.lock", ".bashrc", "notes.txt"} {
		l, ok := grammars.LanguageForFile(name)
		fmt.Println(name, l.Name, ok)
	}
	// Output:
	// README.md markdown true
	// Cargo.lock toml true
	// .bashrc shellscript true
	// notes.txt  false
}

func ExampleNew() {
	// A registry of your own: the bundled grammars plus any you add.
	r := grammars.New()
	// r.Add(myGrammarJSON)
	g := r.ForFile("app.tsx", "")
	fmt.Println(g.ScopeName())
	// Output:
	// source.tsx
}
