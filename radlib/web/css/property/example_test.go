package property_test

import (
	"fmt"

	"git.radon.win/radon/radlib-go/v2/web/css"
	"git.radon.win/radon/radlib-go/v2/web/css/property"
)

func ExampleRegistry_Valid() {
	r := property.Standard()
	for _, d := range [][2]string{
		{"border", "1px solid red"},
		{"border", "solid solid"},
		{"grid-template-columns", "[a] 1fr [b] minmax(0, 2fr)"},
		{"margin", "var(--gap)"},
		{"width", "calc(100% - 2em)"},
	} {
		fmt.Println(d[0]+":", d[1], r.Valid(d[0], css.ParseComponentValues(d[1])))
	}
	// Output:
	// border: 1px solid red true
	// border: solid solid false
	// grid-template-columns: [a] 1fr [b] minmax(0, 2fr) true
	// margin: var(--gap) true
	// width: calc(100% - 2em) true
}

func ExampleRegistry_Lookup() {
	p := property.Standard().Lookup("padding")
	fmt.Println(p.Initial, p.Inherited, p.Longhands)
	// Output: 0 false [padding-top padding-right padding-bottom padding-left]
}

// Applications can define their own properties and value types.
func ExampleNewRegistry() {
	r := property.NewRegistry(property.Standard())
	if err := r.AddType("density", "compact | comfortable | <number [0,∞]>"); err != nil {
		panic(err)
	}
	r.Add(property.NewProperty("-app-density", "<density>", "comfortable", true))
	fmt.Println(r.Valid("-app-density", css.ParseComponentValues("compact")))
	fmt.Println(r.Valid("-app-density", css.ParseComponentValues("-1")))
	// Output:
	// true
	// false
}

func ExampleParseSyntax() {
	s := property.MustParseSyntax("<length>{1,2} && [ round | square ]?")
	r := property.Standard()
	fmt.Println(r.Match(s, css.ParseComponentValues("round 1px 2em")))
	fmt.Println(r.Match(s, css.ParseComponentValues("1px 2px 3px")))
	// Output:
	// true
	// false
}
