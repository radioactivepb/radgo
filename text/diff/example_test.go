package diff_test

import (
	"errors"
	"fmt"
	"os"

	"git.radon.win/radon/radlib-go/text/diff"
)

// The examples have no Output comments while the package is a sketch;
// they compile and show the intended use.

func ExampleSlices() {
	a := []string{"apple", "banana", "cherry"}
	b := []string{"apple", "blueberry", "cherry", "date"}
	s, err := diff.Slices(a, b, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, e := range s.Edits {
		switch e.Op {
		case diff.Delete:
			fmt.Println("-", a[e.AStart:e.AEnd])
		case diff.Insert:
			fmt.Println("+", b[e.BStart:e.BEnd])
		}
	}
	fmt.Println("distance", s.Dist(), "minimal", s.Minimal)
	// Intended output:
	// - [banana]
	// + [blueberry]
	// + [date]
	// distance 3 minimal true
}

func ExampleSplitLines() {
	a := diff.SplitLines("one\ntwo\nthree\n")
	b := diff.SplitLines("one\n2\nthree")
	s, _ := diff.Slices(a, b, &diff.Options{Algorithm: diff.Histogram})
	for _, g := range s.Group(1) {
		fmt.Println(g)
	}
}

func ExampleText() {
	a := []byte("The quick brown fox")
	b := []byte("The quick red fox")
	s, err := diff.Text(a, b, diff.Words, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, e := range s.Edits {
		switch e.Op {
		case diff.Delete:
			fmt.Printf("[-%s-]", a[e.AStart:e.AEnd])
		case diff.Insert:
			fmt.Printf("{+%s+}", b[e.BStart:e.BEnd])
		default:
			fmt.Printf("%s", a[e.AStart:e.AEnd])
		}
	}
	fmt.Println()
	// Intended output:
	// The quick [-brown-]{+red+} fox
}

func ExampleUnified() {
	before := []byte("a\nb\nc\n")
	after := []byte("a\nB\nc")
	fp, err := diff.Unified("a/x.txt", "b/x.txt", before, after, &diff.UnifiedOptions{Git: true})
	if err != nil {
		fmt.Println(err)
		return
	}
	fp.WriteTo(os.Stdout)
	// Intended output:
	// diff --git a/x.txt b/x.txt
	// index de98044..36ef1ba 100644
	// --- a/x.txt
	// +++ b/x.txt
	// @@ -1,3 +1,3 @@
	//  a
	// -b
	// -c
	// +B
	// +c
	// \ No newline at end of file
}

func ExampleParse() {
	patch := []byte(`--- old.txt
+++ new.txt
@@ -1,2 +1,2 @@
 keep
-drop
+add
`)
	p, err := diff.Parse(patch, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, f := range p.Files {
		fmt.Println(f.Path(0), len(f.Hunks), "hunk(s)")
	}
}

func ExampleApply() {
	p, err := diff.Parse([]byte("--- f\n+++ f\n@@ -1,3 +1,3 @@\n a\n-b\n+B\n c\n"), nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	text := []byte("header\na\nb\nc\n") // the hunk now sits one line lower
	res, err := diff.Apply(text, p.Files[0], nil)
	var rej *diff.RejectError
	switch {
	case errors.As(err, &rej):
		fmt.Println(rej)
		res.Rejects(p.Files[0]).WriteTo(os.Stdout) // contents of f.rej
		return
	case err != nil:
		fmt.Println(err)
		return
	}
	fmt.Printf("%s", res.Text)
	fmt.Println("offset", res.Hunks[0].Offset, "fuzz", res.Hunks[0].Fuzz)
	// Intended output:
	// header
	// a
	// B
	// c
	// offset 1 fuzz 0
}

func ExampleMerge() {
	base := []byte("a\nb\nc\n")
	ours := []byte("a\nours\nc\n")
	theirs := []byte("a\ntheirs\nc\n")
	res, err := diff.Merge(base, ours, theirs, &diff.MergeOptions{
		Style:     diff.StyleDiff3,
		OursLabel: "HEAD", BaseLabel: "base", TheirsLabel: "topic",
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Printf("%s", res.Text)
	fmt.Println(res.Conflicts, "conflict(s)")
	// Intended output:
	// a
	// <<<<<<< HEAD
	// ours
	// ||||||| base
	// b
	// =======
	// theirs
	// >>>>>>> topic
	// c
	// 1 conflict(s)
}
