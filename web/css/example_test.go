package css_test

import (
	"fmt"

	"git.radon.win/radon/radlib-go/web/css"
)

func ExampleParseStylesheet() {
	rules := css.ParseStylesheet(`
		@media (width > 600px) { .card { padding: 2em } }
		.card {
			color: rebeccapurple !important;
			&:hover { color: red }
			margin: 0;
		}`)
	for _, r := range rules {
		switch r.Kind {
		case css.AtRule:
			fmt.Printf("@%s %s: %d child rule(s)\n", r.Name, css.Serialize(css.TrimWhitespace(r.Prelude)), len(r.Rules))
		case css.QualifiedRule:
			fmt.Printf("rule %q\n", css.Serialize(css.TrimWhitespace(r.Prelude)))
			for _, d := range r.Decls {
				fmt.Printf("  %s = %s important=%v\n", d.Name, css.Serialize(d.Value), d.Important)
			}
			for _, c := range r.Rules {
				fmt.Printf("  %s\n", c.Kind)
			}
		}
	}
	// Output:
	// @media (width > 600px): 1 child rule(s)
	// rule ".card"
	//   color = rebeccapurple important=true
	//   qualified-rule
	//   nested-declarations
}

func ExampleParseDeclarations() {
	for _, d := range css.ParseDeclarations(`color: red; --gap:  4px  ; bogus; width: calc(100% - 2px)`) {
		fmt.Printf("%s: %s\n", d.Name, css.Serialize(d.Value))
	}
	// Output:
	// color: red
	// --gap: 4px
	// width: calc(100% - 2px)
}

func ExampleTokenize() {
	for _, t := range css.Tokenize(`a:hover{width:10px}`) {
		fmt.Printf("%s %q\n", t.Type, t.String())
	}
	// Output:
	// ident "a"
	// colon ":"
	// ident "hover"
	// { "{"
	// ident "width"
	// colon ":"
	// dimension "10px"
	// } "}"
}

func ExampleParseAnB() {
	a, b, ok := css.ParseAnB(css.ParseComponentValues("2n+1"))
	fmt.Println(a, b, ok)
	// Output: 2 1 true
}

func ExampleSerializeIdent() {
	fmt.Println(css.SerializeIdent("1st item"))
	// Output: \31 st\ item
}
