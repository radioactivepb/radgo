package fuzzy_test

import (
	"fmt"
	"strings"

	"git.radon.win/radon/radlib-go/internal/sketch/text/fuzzy"
)

// The examples have no Output lines while the package is a sketch; the
// comment at the end of each shows the intended output (scores checked
// against fzf v0.65.0).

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
	// Intended output:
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
	// Intended output (the g of "global" starts a word, which beats the
	// nearer g):
	// 62 [C]on[f]iguración [g]lobal
}

// Extended syntax: "^git" AND ("!push" OR "'pull"). A negated
// alternative that holds satisfies the group with score 0, and the next
// alternative is still tried, so "git pull" also earns the score of
// 'pull (88 + 114) and ranks above "git commit -m wip" (88 + 0).
func ExampleOptions_extended() {
	history := []string{"git commit -m wip", "git push origin main", "go test ./...", "git pull"}
	p, err := fuzzy.Compile("^git !push | 'pull", &fuzzy.Options{Extended: true})
	if err != nil {
		fmt.Println(err)
		return
	}
	hits, err := p.NewMatcher().Rank(history, &fuzzy.RankOptions{Tiebreak: []fuzzy.Tiebreak{fuzzy.ByIndex}})
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, h := range hits {
		fmt.Println(h.Score, history[h.Index])
	}
	// Intended output:
	// 202 git pull
	// 88 git commit -m wip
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
	// Intended output (equal scores, shorter first):
	// alpha
	// alphabet
}

func ExampleWithinDistance() {
	ok, err := fuzzy.WithinDistance("recieve", "receive", 1, true)
	fmt.Println(ok, err)
	// Intended output:
	// true <nil>
}
