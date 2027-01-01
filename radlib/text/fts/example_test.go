package fts_test

import (
	"bytes"
	"fmt"
	"strings"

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

// A search over an API, where someone who types a whole name wants that
// name first. The ranking alone does not promise it: a short entry such as
// "CodeEditor.Undo" can score higher than the long one of CodeEditor, and
// a field weight raises both. So the exact match is moved to the front, and
// the other hits stay in the order of their scores. Taking a page comes
// last, as the exact match may rank below the first page: ask Search for
// all hits, without Limit and Offset.
func ExampleIndex_Search_exactName() {
	ix := fts.New(nil)
	for _, e := range []struct{ name, doc string }{
		{"CodeEditor.Undo", "Undo undoes the last edit."},
		{"CodeEditor.Redo", "Redo redoes the last undone edit."},
		{"CodeEditor", "CodeEditor is a text editor for source code, with line numbers, syntax colours, undo, a gutter and folding."},
		{"TextArea", "TextArea edits plain text. For source code, see CodeEditor."},
	} {
		ix.Add(e.name, fts.Field{Name: "name", Text: e.name}, fts.Field{Name: "doc", Text: e.doc})
	}
	search := func(typed string, offset, limit int) []fts.Hit {
		hits := ix.Search(fts.ParseQuery(typed).PrefixLast(typed), &fts.SearchOptions{
			Weights: map[string]float64{"name": 5},
		})
		name := strings.TrimSpace(typed)
		for i, h := range hits {
			if strings.EqualFold(h.ID, name) {
				copy(hits[1:i+1], hits[:i])
				hits[0] = h
				break
			}
		}
		offset = min(offset, len(hits))
		return hits[offset:min(offset+limit, len(hits))]
	}
	fmt.Println("ranked first:", ix.Search(fts.ParseQuery("codeeditor"), nil)[0].ID)
	for page := range 2 {
		for _, h := range search("codeeditor", page*2, 2) {
			fmt.Println(page+1, h.ID)
		}
	}
	// Output:
	// ranked first: CodeEditor.Undo
	// 1 CodeEditor
	// 1 CodeEditor.Undo
	// 2 CodeEditor.Redo
	// 2 TextArea
}
