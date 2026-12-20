package markdown

import (
	"errors"
	"math/rand"
	"strings"
	"testing"
)

func renderString(t *testing.T, doc *Node, o *Options) string {
	t.Helper()
	var b strings.Builder
	if err := RenderHTML(&b, doc, o); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// TestParseErr checks that ParseErr reports each way a limit changes the
// tree (radlib-go #211) and returns Parse's tree.
func TestParseErr(t *testing.T) {
	const inlineSrc = "*a* **b** [c](d) e\n\nnext *p*\n"
	for _, c := range []struct {
		name     string
		src      string
		max, pad int
		err      string // "" for no error
	}{
		{"fits", inlineSrc, 0, 0, ""},
		{"no limit", inlineSrc, -1, 0, ""},
		{"block cut", "> a\n> b\n\npara *x*\n\n- c\n- d\n", 9, 0, "more than 9 nodes"},
		{"inline cut", inlineSrc, 8, 0, "more than 8 nodes"},
		{"emphasis cut", "*a* b\n", 4, 0, "more than 4 nodes"},
		// Only the cut flag set when emphasis is taken reports this one.
		{"emphasis cut flag", "**~~* > - *a> [x](y)a**", 15, 0, "more than 15 nodes"},
		{"autolink cut", "www.a.co www.b.co www.c.co\n", 6, 0, "more than 6 nodes"},
		{"padded cells", "|a|b|c|\n|-|-|-|\n|x|\n|y|\n", 0, 2, "more than 2 padded table cells"},
		{"padded cells fit", "|a|b|c|\n|-|-|-|\n|x|\n", 0, 2, ""},
		{"empty", "", 1, 0, ""},
	} {
		o := GFM
		o.MaxNodes, o.MaxPaddedCells = c.max, c.pad
		doc, err := ParseErr([]byte(c.src), &o)
		if doc == nil {
			t.Fatalf("%s: nil tree", c.name)
		}
		switch {
		case c.err == "" && err != nil:
			t.Errorf("%s: error %v, want none", c.name, err)
		case c.err != "" && (!errors.Is(err, ErrTooLarge) || !strings.Contains(err.Error(), c.err) || !strings.HasPrefix(err.Error(), "markdown: ")):
			t.Errorf("%s: error %v, want one wrapping ErrTooLarge with %q", c.name, err, c.err)
		}
		if got, want := renderString(t, doc, &o), renderString(t, Parse([]byte(c.src), &o), &o); got != want {
			t.Errorf("%s: ParseErr renders %q, Parse %q", c.name, got, want)
		}
	}
}

// TestParseErrNoMissedCut checks on random documents and budgets that a
// nil error from ParseErr means the tree renders as a parse without
// limits does.
func TestParseErrNoMissedCut(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	atoms := []string{"\"", "--", "&amp;", "\\*", "www.a.co", "a@b.co", " ", "\n", "\n\n", "- ", "- [ ] ", "*", "_", "~~", "`",
		"[l](u)", "> ", "|a|b|c|\n|-|-|-|\n", "|x|\n", "x", "[^1]", "[^1]: n\n", "<b>", "# h\n", "```\nc\n```\n", "a\n===\n"}
	n := 20000
	if testing.Short() {
		n = 2000
	}
	reported := 0
	for i := 0; i < n; i++ {
		var b strings.Builder
		for j := r.Intn(25); j >= 0; j-- {
			b.WriteString(atoms[r.Intn(len(atoms))])
		}
		src := []byte(b.String())
		o := GFM
		o.Smart = r.Intn(2) == 0
		o.MaxNodes = 3 + r.Intn(40)
		o.MaxPaddedCells = r.Intn(4) - 1
		doc, err := ParseErr(src, &o)
		if err != nil {
			reported++
			continue
		}
		u := o
		u.MaxNodes, u.MaxPaddedCells = -1, -1
		if got, want := renderString(t, doc, &o), renderString(t, Parse(src, &u), &u); got != want {
			t.Fatalf("%q with MaxNodes %d, MaxPaddedCells %d: no error, but renders\n%s\nnot\n%s", src, o.MaxNodes, o.MaxPaddedCells, got, want)
		}
	}
	if reported == 0 || reported == n {
		t.Errorf("%d of %d documents reported a cut; the test does not cover both cases", reported, n)
	}
}
