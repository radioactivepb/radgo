package fuzzy_test

import (
	"fmt"
	"strings"

	"git.radon.win/radon/radlib-go/text/fuzzy"
)

// The examples have no Output lines while the package is a sketch; the
// comments show the intended output.

func Example() {
	files := []string{"src/foo_bar.go", "fuzzy/fuzzy.go", "FooBar.go", "readme.md"}
	p, err := fuzzy.Compile("fbr", &fuzzy.Options{Scheme: fuzzy.SchemePath})
	if err != nil {
		fmt.Println(err)
		return
	}
	m := p.NewMatcher()
	for _, h := range m.Rank(files, &fuzzy.RankOptions{Limit: 10}) {
		fmt.Println(h.Score, files[h.Index])
	}
	// FooBar.go and src/foo_bar.go match; the others do not.
}

func ExampleMatcher_MatchPositions() {
	p, err := fuzzy.Compile("cfg", nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	m := p.NewMatcher()
	s := "Configuración global"
	_, pos, ok := m.MatchPositions(s, nil)
	if !ok {
		return
	}
	// Bracket the matched characters for a terminal picker.
	var b strings.Builder
	last := 0
	for _, sp := range fuzzy.AppendSpans(nil, s, pos) {
		b.WriteString(s[last:sp.Start])
		b.WriteString("[" + s[sp.Start:sp.End] + "]")
		last = sp.End
	}
	b.WriteString(s[last:])
	fmt.Println(b.String())
	// Intended: [C]on[f]i[g]uración global
}

func ExampleOptions_extended() {
	history := []string{"git commit -m wip", "git push origin main", "go test ./...", "git pull"}
	p, err := fuzzy.Compile("^git !push | 'pull", &fuzzy.Options{Extended: true})
	if err != nil {
		fmt.Println(err)
		return
	}
	m := p.NewMatcher()
	for _, h := range m.Rank(history, &fuzzy.RankOptions{Tiebreak: []fuzzy.Tiebreak{}}) {
		fmt.Println(history[h.Index])
	}
	// Intended:
	// git commit -m wip
	// git pull
}

func ExamplePattern_Refines() {
	names := []string{"alpha", "alphabet", "beta", "gamma"}
	prev, _ := fuzzy.Compile("al", nil)
	next, _ := fuzzy.Compile("alp", nil)
	if prev == nil || next == nil {
		return
	}
	hits := prev.NewMatcher().Rank(names, nil)
	if next.Refines(prev) {
		// Narrow the previous result instead of re-scanning names.
		hits = next.NewMatcher().RankFunc(len(hits), func(i int) string { return names[hits[i].Index] }, nil)
	}
	fmt.Println(len(hits))
	// Intended: 2 (indexes into the previous hits)
}

func ExampleWithinDistance() {
	fmt.Println(fuzzy.WithinDistance("recieve", "receive", 1, true))
	// Intended: true
}
