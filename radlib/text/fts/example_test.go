package fts_test

import (
	"bytes"
	"fmt"

	"git.radon.win/radon/radgo/radlib/text/fts"
)

func Example() {
	ix := fts.New(nil)
	ix.Add("pie", fts.Field{Name: "title", Text: "Apple pie"}, fts.Field{Name: "body", Text: "Bake the apple pie for an hour."})
	ix.Add("tart", fts.Field{Name: "title", Text: "Pear tart"}, fts.Field{Name: "body", Text: "A tart with pears and a little apple."})
	ix.Add("list", fts.Field{Name: "title", Text: "Shopping"}, fts.Field{Name: "body", Text: "Apples, pears, flour."})

	for _, h := range ix.Search(fts.ParseQuery("apple*"), &fts.SearchOptions{Weights: map[string]float64{"title": 3}}) {
		fmt.Println(h.ID)
	}
	// Output:
	// pie
	// list
	// tart
}

func ExampleParseQuery() {
	ix := fts.New(nil)
	ix.Add("1", fts.Field{Name: "body", Text: "Meet at the Café at 10:30."})
	ix.Add("2", fts.Field{Name: "body", Text: "Coffee at home."})
	for _, q := range []string{"cafe", `"at the cafe"`, "coffee OR café", "at -home", "cofee~"} {
		fmt.Printf("%-16s %d\n", q, ix.Count(fts.ParseQuery(q)))
	}
	// Output:
	// cafe             1
	// "at the cafe"    1
	// coffee OR café   2
	// at -home         1
	// cofee~           1
}

func ExampleQuery_PrefixLast() {
	ix := fts.New(nil)
	ix.Add("1", fts.Field{Name: "body", Text: "strawberry jam"})
	for _, typed := range []string{"jam straw", "jam straw "} {
		q := fts.ParseQuery(typed).PrefixLast(typed)
		fmt.Printf("%q: %d\n", typed, ix.Count(q))
	}
	// Output:
	// "jam straw": 1
	// "jam straw ": 0
}

func ExampleIndex_Highlight() {
	ix := fts.New(nil)
	text := "Bake the apple pie for an hour, then serve the pie warm."
	ix.Add("pie", fts.Field{Name: "body", Text: text})
	q := fts.ParseQuery(`"apple pie" OR warm`)
	for _, s := range ix.Highlight(q, "body", text) {
		fmt.Printf("%d-%d %s\n", s.Start, s.End, text[s.Start:s.End])
	}
	// Output:
	// 9-18 apple pie
	// 51-55 warm
}

func ExampleSnippet() {
	ix := fts.New(nil)
	text := "Notes from the long meeting about the budget. Many things were said. " +
		"In the end we agreed to buy a new espresso machine for the office kitchen. " +
		"Then everyone went home."
	spans := ix.Highlight(fts.ParseQuery("espresso"), "body", text)
	snip, marks := fts.Snippet(text, spans, 50)
	fmt.Println(snip)
	fmt.Println(snip[marks[0].Start:marks[0].End])
	// Output:
	// …agreed to buy a new espresso machine for the…
	// espresso
}

func ExampleIndex_WriteTo() {
	ix := fts.New(nil)
	ix.Add("1", fts.Field{Name: "body", Text: "saved and loaded"})
	var file bytes.Buffer // an *os.File in an application
	if _, err := ix.WriteTo(&file); err != nil {
		panic(err)
	}
	loaded := fts.New(nil)
	if _, err := loaded.ReadFrom(&file); err != nil {
		panic(err)
	}
	fmt.Println(loaded.Count(fts.ParseQuery("loaded")))
	// Output:
	// 1
}
