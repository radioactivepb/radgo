package css_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/web/css"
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

func ExampleParseColorString() {
	cv, _ := css.ParseColorString("color-mix(in oklch, rebeccapurple 40%, currentcolor)")
	fmt.Println(cv) // the specified form keeps currentcolor
	c := cv.Resolve(&css.ColorContext{CurrentColor: css.RGB8(255, 165, 0, 255)})
	fmt.Println(c)
	r, g, b, _ := c.SRGB()
	fmt.Printf("%.3f %.3f %.3f\n", r, g, b)
	// Output:
	// color-mix(in oklch, rebeccapurple 40%, currentcolor 60%)
	// oklch(0.651722 0.166734 19.7511)
	// 0.891 0.366 0.394
}

func ExampleColor_ToGamut() {
	p3 := css.NewColor(css.DisplayP3, 0, 1, 0, 1) // outside sRGB
	fmt.Println(p3.InGamut(css.SRGB), p3.ToGamut(css.SRGB))
	// Output: false color(srgb 0 0.985764 0.159742)
}

func ExampleParseMath() {
	v, _ := css.ParseComponentValue("clamp(1rem, 2.5vw + 4px, 3rem)")
	m, _ := css.ParseMath(v)
	q, err := m.Eval(&css.MathEnv{Length: func(v float64, unit string) (float64, bool) {
		switch unit {
		case "rem":
			return v * 16, true
		case "vw":
			return v * 12.8, true // a 1280px viewport
		}
		return 0, false
	}})
	fmt.Println(q, err)
	// Output: 36px <nil>
}
