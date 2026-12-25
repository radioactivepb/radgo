package fuzzy_test

import (
	"fmt"
	"strings"

	"git.radon.win/radon/radgo/radlib/text/fuzzy"
)

func Example() {
	names := []string{"src/foo_bar.go", "FooBar.go", "readme.md"}
	p, err := fuzzy.Compile("fbr", nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	m := p.NewMatcher()
	hits, err := m.Rank(names, &fuzzy.RankOptions{Limit: 20})
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, h := range hits {
		name := names[h.Index]
		_, pos, _ := m.MatchPositions(name, nil)
		fmt.Println(h.Score, name, fuzzy.AppendSpans(nil, name, pos))
	}
	// Output:
	// 68 FooBar.go [{0 1} {3 4} {5 6}]
	// 66 src/foo_bar.go [{4 5} {8 9} {10 11}]
}

// Highlighting: wrap each matched span in brackets.
func ExampleAppendSpans() {
	p, err := fuzzy.Compile("cfg", nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	s := "Configuración global"
	r, pos, ok := p.NewMatcher().MatchPositions(s, nil)
	if !ok {
		return
	}
	var b strings.Builder
	last := 0
	for _, sp := range fuzzy.AppendSpans(nil, s, pos) {
		b.WriteString(s[last:sp.Start])
		b.WriteString("[" + s[sp.Start:sp.End] + "]")
		last = sp.End
	}
	b.WriteString(s[last:])
	fmt.Println(r.Score, b.String())
	// The g of "global" starts a word, which beats the nearer g.

	// Output:
	// 62 [C]on[f]iguración [g]lobal
}

// Search as you type: when the new pattern refines the previous one,
// rank only the previous hits. RankFunc's Index is an index into the
// previous hits, so map it back to the candidate list.
func ExamplePattern_Refines() {
	names := []string{"alpha", "beta", "alphabet", "gamma"}
	prev, err := fuzzy.Compile("al", nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	m := prev.NewMatcher()
	hits, _ := m.Rank(names, nil)

	next, err := fuzzy.Compile("alp", nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	m.Reset(next)
	if next.Refines(prev) {
		sub, _ := m.RankFunc(len(hits), func(i int) string { return names[hits[i].Index] }, nil)
		for i := range sub {
			sub[i].Index = hits[sub[i].Index].Index
		}
		hits = sub
	} else {
		hits, _ = m.Rank(names, nil)
	}
	for _, h := range hits {
		fmt.Println(names[h.Index])
	}
	// Equal scores, shorter first.
	// Output:
	// alpha
	// alphabet
}

// A search box that takes several words and fzf's operators: paths that
// start with "src", end in ".go" and are no tests.
func ExampleOptions_extended() {
	p, err := fuzzy.Compile("^src .go$ !test", &fuzzy.Options{Extended: true, Scheme: fuzzy.SchemePath})
	if err != nil {
		fmt.Println(err)
		return
	}
	paths := []string{"src/main.go", "src/main_test.go", "docs/src.go", "src/app/menu.go", "src/go.mod"}
	hits, err := p.NewMatcher().Rank(paths, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, h := range hits {
		fmt.Println(paths[h.Index])
	}
	// Output:
	// src/main.go
	// src/app/menu.go
}
