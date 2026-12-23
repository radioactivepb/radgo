package diff

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"strings"
	"testing"
	"time"
)

// diffLCS returns the length of a longest common subsequence by the
// O(N*M) table, the reference for minimality.
func diffLCS(a, b []int) int {
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for i := range a {
		for j := range b {
			if a[i] == b[j] {
				cur[j+1] = prev[j] + 1
			} else {
				cur[j+1] = max(cur[j], prev[j+1])
			}
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}

// diffCheckScript checks the Script invariants and that the edits turn
// a into b.
func diffCheckScript[T comparable](t *testing.T, a, b []T, s Script) {
	t.Helper()
	ai, bi := 0, 0
	var out []T
	for k, e := range s.Edits {
		if e.AStart != ai || e.BStart != bi {
			t.Fatalf("edit %d %+v does not start at %d,%d", k, e, ai, bi)
		}
		if e.AEnd < e.AStart || e.BEnd < e.BStart || e.AEnd == e.AStart && e.BEnd == e.BStart {
			t.Fatalf("edit %d %+v is empty or reversed", k, e)
		}
		if k > 0 {
			p := s.Edits[k-1]
			if p.Op == e.Op || p.Op == Insert && e.Op == Delete {
				t.Fatalf("edits %d and %d: %v then %v", k-1, k, p.Op, e.Op)
			}
		}
		switch e.Op {
		case Equal:
			if e.AEnd-e.AStart != e.BEnd-e.BStart {
				t.Fatalf("equal edit %+v with different lengths", e)
			}
			for i := range e.AEnd - e.AStart {
				if a[e.AStart+i] != b[e.BStart+i] {
					t.Fatalf("equal edit %+v covers different elements", e)
				}
			}
			out = append(out, a[e.AStart:e.AEnd]...)
		case Delete:
			if e.BStart != e.BEnd {
				t.Fatalf("delete %+v with a b range", e)
			}
		case Insert:
			if e.AStart != e.AEnd {
				t.Fatalf("insert %+v with an a range", e)
			}
			out = append(out, b[e.BStart:e.BEnd]...)
		}
		ai, bi = e.AEnd, e.BEnd
	}
	if ai != len(a) || bi != len(b) {
		t.Fatalf("script ends at %d,%d, want %d,%d", ai, bi, len(a), len(b))
	}
	if fmt.Sprint(out) != fmt.Sprint(b) {
		t.Fatalf("edits give %v, want %v", out, b)
	}
}

func diffRandInts(r *rand.Rand, n, k int) []int {
	s := make([]int, n)
	for i := range s {
		s[i] = r.IntN(k)
	}
	return s
}

func TestSlicesMinimal(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	big := &Options{MaxCost: 1 << 30}
	for i := range 20000 {
		k := 2 + i%4
		a := diffRandInts(r, r.IntN(13), k)
		b := diffRandInts(r, r.IntN(13), k)
		s, err := Slices(a, b, big)
		if err != nil {
			t.Fatal(err)
		}
		diffCheckScript(t, a, b, s)
		if want := len(a) + len(b) - 2*diffLCS(a, b); s.Dist() != want || !s.Minimal {
			t.Fatalf("a=%v b=%v: Dist %d minimal %v, want %d", a, b, s.Dist(), s.Minimal, want)
		}
		if s.Unchanged() != (fmt.Sprint(a) == fmt.Sprint(b)) {
			t.Fatalf("a=%v b=%v: Unchanged %v", a, b, s.Unchanged())
		}
	}
}

func TestSlicesExhaustiveSmall(t *testing.T) {
	// Every pair of binary sequences up to length 5.
	var seqs [][]int
	for n := 0; n <= 5; n++ {
		for m := 0; m < 1<<n; m++ {
			s := make([]int, n)
			for i := range s {
				s[i] = m >> i & 1
			}
			seqs = append(seqs, s)
		}
	}
	for _, a := range seqs {
		for _, b := range seqs {
			s, err := Slices(a, b, nil)
			if err != nil {
				t.Fatal(err)
			}
			diffCheckScript(t, a, b, s)
			if want := len(a) + len(b) - 2*diffLCS(a, b); s.Dist() != want {
				t.Fatalf("a=%v b=%v: Dist %d, want %d", a, b, s.Dist(), want)
			}
		}
	}
}

func TestSlicesLimitsStayValid(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 8))
	for i := range 3000 {
		a := diffRandInts(r, r.IntN(60), 2+i%5)
		b := diffRandInts(r, r.IntN(60), 2+i%5)
		for _, o := range []*Options{{MaxCost: 1}, {MaxCost: 2}, {MaxWork: 1}, {MaxWork: int64(1 + r.IntN(200))}} {
			s, err := Slices(a, b, o)
			if err != nil {
				t.Fatal(err)
			}
			diffCheckScript(t, a, b, s)
			if s.Minimal && s.Dist() != len(a)+len(b)-2*diffLCS(a, b) {
				t.Fatalf("Minimal set on a non-minimal script")
			}
		}
	}
}

func TestSlicesErrors(t *testing.T) {
	if _, err := Slices([]int{1, 2, 3}, nil, &Options{MaxElements: 2}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("MaxElements: %v", err)
	}
	var le *LimitError
	if _, err := Slices(nil, []int{1, 2, 3}, &Options{MaxElements: 2}); !errors.As(err, &le) || le.Limit != "Options.MaxElements" || le.Max != 2 {
		t.Errorf("LimitError: %v", err)
	}
	if _, err := Slices([]int{1}, nil, &Options{Algorithm: 7}); !errors.Is(err, ErrInvalid) {
		t.Errorf("Algorithm: %v", err)
	}
	if _, err := Text(nil, nil, Unit(9), nil); !errors.Is(err, ErrInvalid) {
		t.Errorf("Unit: %v", err)
	}
	if _, err := Text(nil, nil, Lines, &Options{Space: 9}); !errors.Is(err, ErrInvalid) {
		t.Errorf("Space: %v", err)
	}
	if _, err := Text([]byte("abc"), nil, Bytes, &Options{MaxElements: 2}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("Text bytes: %v", err)
	}
	if _, err := Unified("a", "b", []byte("1\n2\n3\n"), nil, &UnifiedOptions{Options: Options{MaxElements: 2}}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("Unified: %v", err)
	}
	if !errors.Is(ErrUnsupported, errors.ErrUnsupported) {
		t.Error("ErrUnsupported does not match errors.ErrUnsupported")
	}
}

// TestSlicesWorkBound checks that adversarial inputs finish fast with a
// small budget and that the result is still a valid script.
func TestSlicesWorkBound(t *testing.T) {
	n := 20000
	a := make([]int, n)
	b := make([]int, n)
	for i := range a {
		a[i] = i
		b[i] = n - 1 - i // reversed: no common subsequence longer than 1
	}
	start := time.Now()
	s, err := Slices(a, b, &Options{MaxWork: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	diffCheckScript(t, a, b, s)
	if s.Minimal {
		t.Error("Minimal on a cut-short search")
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("took %v", d)
	}
	// Alternating input with the default budget.
	for i := range a {
		a[i] = i % 2
		b[i] = (i / 3) % 2
	}
	s, err = Slices(a, b, nil)
	if err != nil {
		t.Fatal(err)
	}
	diffCheckScript(t, a, b, s)
}

func TestSlicesSlideDown(t *testing.T) {
	// diff and git put a block that can slide as late as it can.
	for _, c := range []struct{ a, b, want string }{
		{"x", "xx", "equal 0 1 0 1|insert 1 1 1 2"},
		{"abc", "abcbc", "equal 0 3 0 3|insert 3 3 3 5"},
		{"xx", "x", "equal 0 1 0 1|delete 1 2 1 1"},
	} {
		s, err := Slices(strings.Split(c.a, ""), strings.Split(c.b, ""), nil)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, e := range s.Edits {
			got = append(got, fmt.Sprint(e.Op, " ", e.AStart, " ", e.AEnd, " ", e.BStart, " ", e.BEnd))
		}
		if g := strings.Join(got, "|"); g != c.want {
			t.Errorf("%q -> %q: %s, want %s", c.a, c.b, g, c.want)
		}
	}
}

func TestSplit(t *testing.T) {
	r := rand.New(rand.NewPCG(9, 10))
	parts := []string{"a", "b", " ", "\n", "\r\n", "é", "👍🏽", "\xff", ".", "word", "\t"}
	for range 2000 {
		var sb strings.Builder
		for range r.IntN(20) {
			sb.WriteString(parts[r.IntN(len(parts))])
		}
		s := sb.String()
		for name, toks := range map[string][]string{
			"lines": SplitLines(s), "words": SplitWords(s), "graphemes": SplitGraphemes(s),
			"runes": splitRunes(s), "bytes": splitBytes(s),
		} {
			if strings.Join(toks, "") != s {
				t.Fatalf("%s of %q do not join back", name, s)
			}
			for _, tok := range toks {
				if tok == "" {
					t.Fatalf("%s of %q has an empty token", name, s)
				}
			}
		}
		for _, l := range SplitLines(s)[:max(0, len(SplitLines(s))-1)] {
			if !strings.HasSuffix(l, "\n") || strings.Count(l, "\n") != 1 {
				t.Fatalf("line %q of %q", l, s)
			}
		}
	}
	if SplitLines("") != nil {
		t.Error("SplitLines of empty")
	}
}

func TestTextUnits(t *testing.T) {
	r := rand.New(rand.NewPCG(11, 12))
	parts := []string{"a", "b", " ", "  ", "\n", "\r\n", "é", "E", "e", "\xff", "word"}
	gen := func() []byte {
		var sb strings.Builder
		for range r.IntN(15) {
			sb.WriteString(parts[r.IntN(len(parts))])
		}
		return []byte(sb.String())
	}
	for range 3000 {
		a, b := gen(), gen()
		for u := Lines; u <= Bytes; u++ {
			s, err := Text(a, b, u, nil)
			if err != nil {
				t.Fatal(err)
			}
			// Byte offsets rebuild b from a.
			var out []byte
			pa, pb := 0, 0
			for _, e := range s.Edits {
				if e.AStart != pa || e.BStart != pb {
					t.Fatalf("unit %v: gap at %+v", u, e)
				}
				switch e.Op {
				case Equal:
					if !bytes.Equal(a[e.AStart:e.AEnd], b[e.BStart:e.BEnd]) {
						t.Fatalf("unit %v: equal edit differs", u)
					}
					out = append(out, a[e.AStart:e.AEnd]...)
				case Insert:
					out = append(out, b[e.BStart:e.BEnd]...)
				}
				pa, pb = e.AEnd, e.BEnd
			}
			if !bytes.Equal(out, b) || pa != len(a) {
				t.Fatalf("unit %v: %q -> %q rebuilt as %q", u, a, b, out)
			}
			// Loose options still cover both texts.
			ls, err := Text(a, b, u, &Options{IgnoreCase: true, Space: SpaceAll, StripCR: true})
			if err != nil {
				t.Fatal(err)
			}
			if n := len(ls.Edits); n > 0 && (ls.Edits[n-1].AEnd != len(a) || ls.Edits[n-1].BEnd != len(b)) {
				t.Fatalf("unit %v: loose script does not cover the texts", u)
			}
		}
	}
}

func TestTextIgnore(t *testing.T) {
	for _, c := range []struct {
		a, b string
		o    Options
		same bool
	}{
		{"Hello\n", "hELLO\n", Options{IgnoreCase: true}, true},
		{"Straße\n", "STRASSE\n", Options{IgnoreCase: true}, false}, // simple folding only
		{"x  \n", "x\n", Options{Space: SpaceAtEOL}, true},
		{" x\n", "x\n", Options{Space: SpaceAtEOL}, false},
		{"a  b\n", "a\tb \n", Options{Space: SpaceChange}, true},
		{"ab\n", "a b\n", Options{Space: SpaceChange}, false},
		{"ab\n", "a b\n", Options{Space: SpaceAll}, true},
		{"x\r\n", "x\n", Options{StripCR: true}, true},
		{"x\r\n", "x\n", Options{}, false},
		{"x", "x\n", Options{Space: SpaceAll}, false}, // the final newline still counts
	} {
		s, err := Text([]byte(c.a), []byte(c.b), Lines, &c.o)
		if err != nil {
			t.Fatal(err)
		}
		if s.Unchanged() != c.same {
			t.Errorf("%q vs %q with %+v: unchanged %v", c.a, c.b, c.o, s.Unchanged())
		}
	}
}

func TestGroup(t *testing.T) {
	r := rand.New(rand.NewPCG(13, 14))
	for range 5000 {
		a := diffRandInts(r, r.IntN(40), 3)
		b := diffRandInts(r, r.IntN(40), 3)
		s, _ := Slices(a, b, nil)
		ctx := r.IntN(4)
		groups := s.Group(ctx)
		// Every change is in exactly one group, in order.
		var changes, grouped []Edit
		for _, e := range s.Edits {
			if e.Op != Equal {
				changes = append(changes, e)
			}
		}
		prevEnd := -1
		for _, g := range groups {
			if len(g) == 0 || g[0].AStart <= prevEnd && prevEnd >= 0 && ctx > 0 && g[0].AStart < prevEnd {
				t.Fatalf("bad group %v", g)
			}
			for i, e := range g {
				if e.Op != Equal {
					grouped = append(grouped, e)
				} else if (i == 0 || i == len(g)-1) && e.AEnd-e.AStart > ctx {
					t.Fatalf("context %d: end edit %+v too long", ctx, e)
				} else if i > 0 && i < len(g)-1 && e.AEnd-e.AStart > 2*ctx {
					t.Fatalf("context %d: inner edit %+v should split", ctx, e)
				}
				if e.AStart == e.AEnd && e.BStart == e.BEnd {
					t.Fatalf("empty edit in group")
				}
			}
			prevEnd = g[len(g)-1].AEnd
		}
		if fmt.Sprint(changes) != fmt.Sprint(grouped) {
			t.Fatalf("groups lose changes")
		}
	}
	if Script(Script{}).Group(3) != nil {
		t.Error("groups of an empty script")
	}
	s, _ := Slices([]int{1, 2, 3, 4, 5, 6, 7, 8}, []int{1, 9, 3, 4, 5, 6, 7, 9}, nil)
	if g := s.Group(math.MaxInt); len(g) != 1 || len(g[0]) != len(s.Edits) {
		t.Errorf("huge context: %v", g)
	}
}

// diffRoundTrip checks Unified -> String -> Parse -> Apply both ways.
func diffRoundTrip(t *testing.T, a, b []byte, uo *UnifiedOptions) {
	t.Helper()
	fp, err := Unified("a/x", "b/x", a, b, uo)
	if err != nil {
		t.Fatal(err)
	}
	text := fp.String()
	p, err := Parse([]byte(text), nil)
	if err != nil {
		t.Fatalf("Parse: %v\n%s", err, text)
	}
	if len(fp.Hunks) == 0 {
		if len(p.Files) > 0 && !fp.Git {
			t.Fatalf("equal inputs gave a file")
		}
		return
	}
	if len(p.Files) != 1 {
		t.Fatalf("Parse gave %d files\n%s", len(p.Files), text)
	}
	if p.String() != text {
		t.Fatalf("Parse/String round trip:\n%s\nvs\n%s", p.String(), text)
	}
	strict := &ApplyOptions{NoFuzz: true, NoOffset: true}
	res, err := Apply(a, p.Files[0], strict)
	if err != nil || !bytes.Equal(res.Text, b) {
		t.Fatalf("Apply: %v\na=%q\nb=%q\ngot=%q\n%s", err, a, b, res.Text, text)
	}
	res, err = Apply(b, p.Files[0].Reverse(), strict)
	if err != nil || !bytes.Equal(res.Text, a) {
		t.Fatalf("Apply reversed: %v\n%s", err, text)
	}
	res, err = Apply(b, p.Files[0], &ApplyOptions{Reverse: true})
	if err != nil || !bytes.Equal(res.Text, a) {
		t.Fatalf("Apply Reverse option: %v\n%s", err, text)
	}
}

func TestUnifiedRoundTrip(t *testing.T) {
	r := rand.New(rand.NewPCG(15, 16))
	for i := range 5000 {
		a := diffRandomText(r, r.IntN(30), 2+i%4)
		b := diffMutate(r, a, 2+i%4)
		if i%3 == 0 {
			b = diffRandomText(r, r.IntN(30), 2+i%4)
		}
		if i%5 == 1 && len(a) > 0 {
			a = a[:len(a)-1]
		}
		if i%7 == 2 && len(b) > 0 {
			b = b[:len(b)-1]
		}
		if i%11 == 3 {
			a = bytes.ReplaceAll(a, []byte("\n"), []byte("\r\n"))
		}
		uo := &UnifiedOptions{Context: r.IntN(5), NoContext: i%9 == 0, Git: i%2 == 0, Section: FuncLine}
		diffRoundTrip(t, a, b, uo)
	}
}

func TestUnifiedFormat(t *testing.T) {
	cases := []struct {
		name string
		a, b string
		o    *UnifiedOptions
		want string
	}{
		{"insert after first", "x\n", "x\nx\n", &UnifiedOptions{NoContext: true}, "--- a\n+++ b\n@@ -1,0 +2 @@\n+x\n"},
		{"delete first", "x\ny\n", "y\n", &UnifiedOptions{NoContext: true}, "--- a\n+++ b\n@@ -1 +0,0 @@\n-x\n"},
		{"equal", "x\n", "x\n", nil, ""},
		{"stamps", "x\n", "y\n", &UnifiedOptions{OldStamp: "S1", NewStamp: "S2"}, "--- a\tS1\n+++ b\tS2\n@@ -1 +1 @@\n-x\n+y\n"},
		{"no newline", "x\n", "x", nil, "--- a\n+++ b\n@@ -1 +1 @@\n-x\n+x\n\\ No newline at end of file\n"},
		{"git new empty", "", "", &UnifiedOptions{Git: true}, ""},
	}
	for _, c := range cases {
		fp, err := Unified("a", "b", []byte(c.a), []byte(c.b), c.o)
		if err != nil {
			t.Fatal(err)
		}
		if got := fp.String(); got != c.want {
			t.Errorf("%s: got\n%s\nwant\n%s", c.name, got, c.want)
		}
	}
}

func TestUnifiedGitHeaders(t *testing.T) {
	cases := []struct {
		old, new string
		a, b     string
		o        UnifiedOptions
		want     string
	}{
		{"/dev/null", "b/t", "", "b\n", UnifiedOptions{},
			"diff --git a/t b/t\nnew file mode 100644\nindex 0000000..6178079\n--- /dev/null\n+++ b/t\n@@ -0,0 +1 @@\n+b\n"},
		{"a/t", "/dev/null", "b\n", "", UnifiedOptions{},
			"diff --git a/t b/t\ndeleted file mode 100644\nindex 6178079..0000000\n--- a/t\n+++ /dev/null\n@@ -1 +0,0 @@\n-b\n"},
		{"/dev/null", "b/e", "", "", UnifiedOptions{},
			"diff --git a/e b/e\nnew file mode 100644\nindex 0000000..e69de29\n"},
		{"a/x", "b/x", "b\n", "b\n", UnifiedOptions{NewMode: 0o100755},
			"diff --git a/x b/x\nold mode 100644\nnew mode 100755\n"},
		{"a/s p", "b/t", "a\n", "b\n", UnifiedOptions{},
			"diff --git a/s p b/t\nindex 7898192..6178079 100644\n--- a/s p\t\n+++ b/t\n@@ -1 +1 @@\n-a\n+b\n"},
		{"a/\xc3\xa9", "b/q\"", "a\n", "b\n", UnifiedOptions{OldHash: "1234567890", NewHash: "abcdef0123", Abbrev: 4},
			"diff --git \"a/\\303\\251\" \"b/q\\\"\"\nindex 1234..abcd 100644\n--- \"a/\\303\\251\"\n+++ \"b/q\\\"\"\n@@ -1 +1 @@\n-a\n+b\n"},
	}
	for _, c := range cases {
		c.o.Git = true
		fp, err := Unified(c.old, c.new, []byte(c.a), []byte(c.b), &c.o)
		if err != nil {
			t.Fatal(err)
		}
		if got := fp.String(); got != c.want {
			t.Errorf("%s -> %s: got\n%s\nwant\n%s", c.old, c.new, got, c.want)
		}
		p, err := Parse([]byte(c.want), nil)
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if p.String() != c.want {
			t.Errorf("round trip:\n%s", p.String())
		}
	}
}

func TestUnifiedSection(t *testing.T) {
	a := "int main(void)   \n{\n1\n2\n3\n4\n5\n6\n7\n}\n"
	b := strings.Replace(a, "5\n", "five\n", 1)
	fp, err := Unified("a", "b", []byte(a), []byte(b), &UnifiedOptions{Section: FuncLine})
	if err != nil {
		t.Fatal(err)
	}
	if fp.Hunks[0].Section != "int main(void)" {
		t.Errorf("section %q", fp.Hunks[0].Section)
	}
	long := "func averyveryveryveryverylongfunctionnamethatgoesonandonandonforever(x int) {\n1\n2\n3\n4\n5\n"
	lb := strings.Replace(long, "5\n", "F\n", 1)
	fp, _ = Unified("a", "b", []byte(long), []byte(lb), &UnifiedOptions{Section: FuncLine})
	if got := fp.Hunks[0].Section; got != "func averyveryveryveryverylongfunctionna" {
		t.Errorf("diff section %q", got)
	}
	fp, _ = Unified("a", "b", []byte(long), []byte(lb), &UnifiedOptions{Git: true})
	if got := fp.Hunks[0].Section; got != strings.TrimSuffix(strings.SplitN(long, "\n", 2)[0], "") {
		t.Errorf("git section %q", got)
	}
	fp, _ = Unified("a", "b", []byte(long), []byte(lb), &UnifiedOptions{Git: true, NoSection: true})
	if got := fp.Hunks[0].Section; got != "" {
		t.Errorf("NoSection %q", got)
	}
}

func TestParse(t *testing.T) {
	gitLog := "From 1234 Mon Sep 17 00:00:00 2001\nSubject: [PATCH] x\n\n---\n x | 2 +-\n\n" +
		"diff --git a/x b/x\nindex 1111111..2222222 100644\n--- a/x\n+++ b/x\n@@ -1,2 +1,2 @@ func f\n a\n-b\n+c\n" +
		"diff --git a/old b/new\nsimilarity index 90%\nrename from old\nrename to new\n" +
		"diff --git a/bin b/bin\nindex 3333333..4444444\nGIT binary patch\nliteral 5\nMcmZ?b00001\n\nliteral 0\nKcmV+b0001\n\n" +
		"diff --git a/m b/m\nold mode 100644\nnew mode 100755\n" +
		"-- \n2.43.0\n"
	p, err := Parse([]byte(gitLog), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Files) != 4 {
		t.Fatalf("%d files", len(p.Files))
	}
	if !strings.HasPrefix(p.Preamble, "From 1234") || p.Trailer != "-- \n2.43.0\n" {
		t.Errorf("preamble %q trailer %q", p.Preamble, p.Trailer)
	}
	f := p.Files[0]
	if f.OldHash != "1111111" || f.OldMode != 0o100644 || f.NewMode != 0o100644 || f.Hunks[0].Section != "func f" || f.Path(1) != "x" {
		t.Errorf("file 0: %+v", f)
	}
	if f := p.Files[1]; !f.Renamed || f.Similarity != 90 || f.OldName != "a/old" || f.NewName != "b/new" {
		t.Errorf("file 1: %+v", f)
	}
	if f := p.Files[2]; !f.Binary {
		t.Errorf("file 2: %+v", f)
	}
	if f := p.Files[3]; f.OldMode != 0o100644 || f.NewMode != 0o100755 {
		t.Errorf("file 3: %+v", f)
	}
	if _, err := Apply(nil, p.Files[2], nil); !errors.Is(err, ErrUnsupported) {
		t.Errorf("Apply binary: %v", err)
	}
	q, err := Parse([]byte(p.String()), nil)
	if err != nil || q.String() != p.String() {
		t.Errorf("round trip: %v\n%s", err, q)
	}

	// diff -ruN with a missing file and timestamps.
	ruN := "diff -ruN a/new b/new\n--- a/new\t1970-01-01 00:00:00.000000000 +0000\n+++ b/new\t2026-12-09 10:00:00.000000000 -0600\n@@ -0,0 +1 @@\n+x\n" +
		"Only in a: z\n" +
		"diff -ruN a/gone b/gone\n--- a/gone\t2026-12-09 10:00:00.000000000 -0600\n+++ b/gone\t1969-12-31 18:00:00.000000000 -0600\n@@ -1 +0,0 @@\n-y\n"
	p, err = Parse([]byte(ruN), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !p.Files[0].Created || p.Files[0].Deleted || !p.Files[1].Deleted || p.Preamble != "diff -ruN a/new b/new\n" ||
		p.Files[1].Before != "Only in a: z\ndiff -ruN a/gone b/gone\n" {
		t.Errorf("diff -ruN: %+v %+v %q", p.Files[0], p.Files[1], p.Preamble)
	}
	if p.String() != ruN {
		t.Errorf("round trip:\n%s", p)
	}

	// Indented, CRLF, a context line without its space.
	ind := "   --- a\r\n   +++ b\r\n   @@ -1,3 +1,3 @@\r\n    x\r\n   -y\r\n   +z\r\n   \r\n"
	p, err = Parse([]byte(ind), nil)
	if err != nil {
		t.Fatal(err)
	}
	h := p.Files[0].Hunks[0]
	if fmt.Sprint(h.Lines) != fmt.Sprint([]Line{{Equal, "x\n"}, {Delete, "y\n"}, {Insert, "z\n"}, {Equal, "\n"}}) {
		t.Errorf("indented CRLF: %q", h.Lines)
	}
	p, err = Parse([]byte(ind), &ParseOptions{KeepCR: true})
	if err != nil || p.Files[0].Hunks[0].Lines[0].Text != "x\r\n" {
		t.Errorf("KeepCR: %v %q", err, p.Files[0].Hunks[0].Lines)
	}

	for _, bad := range []string{
		"--- a\n+++ b\n@@ -1,2 +1,2 @@\n x\n",                                           // ends inside
		"--- a\n+++ b\n@@ -1 +1 @@\n x\n y\n",                                           // hmm: extra line is trailer, fine
		"--- a\n+++ b\n@@ -99999999999999999999,1 +1 @@\n-x\n+y\n",                      // overflow
		"--- a\n+++ b\n@@ -1 +1 @@\n?x\n",                                               // bad line
		"--- a\n+++ b\n@@ -1,2 +1,2 @@\n-x\n\\ No newline at end of file\n-y\n+z\n+w\n", // marker in the middle
		"--- a\n+++ b\n@@ -5 +5 @@\n-x\n+y\n@@ -1 +1 @@\n-x\n+y\n",                      // out of order
	} {
		_, err := Parse([]byte(bad), nil)
		var se *SyntaxError
		if bad == "--- a\n+++ b\n@@ -1 +1 @@\n x\n y\n" {
			if err != nil {
				t.Errorf("trailing text: %v", err)
			}
			continue
		}
		if !errors.As(err, &se) {
			t.Errorf("%q: %v, want *SyntaxError", bad, err)
		}
	}
	if _, err := Parse([]byte("*** a\n--- b\n***************\n"), nil); !errors.Is(err, ErrUnsupported) {
		t.Errorf("context diff: %v", err)
	}
	if _, err := Parse([]byte("2c2\n< a\n---\n> b\n"), nil); !errors.Is(err, ErrUnsupported) {
		t.Errorf("normal diff: %v", err)
	}
	if _, err := Parse([]byte("12345"), &ParseOptions{MaxSize: 4}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("MaxSize: %v", err)
	}
	if p, err := Parse(nil, nil); err != nil || len(p.Files) != 0 {
		t.Errorf("empty: %v", err)
	}
}

func TestTimestamp(t *testing.T) {
	loc := time.FixedZone("CST", -6*3600)
	tm := time.Date(2026, 12, 9, 10, 0, 0, 123, loc)
	s := FormatTimestamp(tm)
	if s != "2026-12-09 10:00:00.000000123 -0600" {
		t.Errorf("format %q", s)
	}
	for _, in := range []string{s, "2026-12-09 10:00:00 -0600", "Wed Dec  9 16:00:00 2026"} {
		got, err := ParseTimestamp(in)
		if err != nil || got.Unix() != tm.Unix() {
			t.Errorf("parse %q: %v %v", in, got, err)
		}
	}
	if _, err := ParseTimestamp("yesterday"); !errors.Is(err, ErrInvalid) {
		t.Errorf("bad stamp: %v", err)
	}
}

func TestPath(t *testing.T) {
	f := &FilePatch{OldName: "a/x/y", NewName: "/dev/null"}
	for strip, want := range []string{"a/x/y", "x/y", "y", ""} {
		if got := f.Path(strip); got != want {
			t.Errorf("Path(%d) = %q, want %q", strip, got, want)
		}
	}
	f.NewName = "b//c/d"
	if got := f.Path(1); got != "c/d" {
		t.Errorf("runs of slashes: %q", got)
	}
	defer func() {
		if recover() == nil {
			t.Error("negative strip did not panic")
		}
	}()
	f.Path(-1)
}

func TestWriteToInvalid(t *testing.T) {
	ok := func() *FilePatch {
		return &FilePatch{OldName: "a", NewName: "b", Hunks: []*Hunk{{OldStart: 1, OldLines: 1, NewStart: 1, NewLines: 1,
			Lines: []Line{{Delete, "x\n"}, {Insert, "y\n"}}}}}
	}
	if _, err := ok().WriteTo(new(bytes.Buffer)); err != nil {
		t.Fatal(err)
	}
	for name, mod := range map[string]func(f *FilePatch){
		"count":      func(f *FilePatch) { f.Hunks[0].OldLines = 2 },
		"op":         func(f *FilePatch) { f.Hunks[0].Lines[0].Op = 7 },
		"empty text": func(f *FilePatch) { f.Hunks[0].Lines[0].Text = "" },
		"inner nl":   func(f *FilePatch) { f.Hunks[0].Lines[0].Text = "a\nb\n" },
		"zero hunk":  func(f *FilePatch) { f.Hunks[0] = &Hunk{} },
		"overlap": func(f *FilePatch) {
			h := *f.Hunks[0]
			f.Hunks = append(f.Hunks, &h)
		},
		"open line not last": func(f *FilePatch) {
			f.Hunks[0].Lines = []Line{{Delete, "x"}, {Delete, "z\n"}, {Insert, "y\n"}}
			f.Hunks[0].OldLines = 2
		},
		"section nl": func(f *FilePatch) { f.Hunks[0].Section = "a\nb" },
	} {
		f := ok()
		mod(f)
		var buf bytes.Buffer
		if _, err := f.WriteTo(&buf); !errors.Is(err, ErrInvalid) || buf.Len() != 0 {
			t.Errorf("%s: %v, wrote %d bytes", name, err, buf.Len())
		}
		if !strings.HasPrefix(f.String(), "diff: ") {
			t.Errorf("%s: String %q", name, f.String())
		}
		if _, err := Apply(nil, f, nil); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: Apply %v", name, err)
		}
	}
	if (&FilePatch{}).String() != "" {
		t.Error("zero FilePatch writes something")
	}
}

func TestApplyRules(t *testing.T) {
	parse := func(s string) *FilePatch {
		p, err := Parse([]byte(s), nil)
		if err != nil {
			t.Fatal(err)
		}
		return p.Files[0]
	}
	// Offset and the printed line.
	f := parse("--- f\n+++ f\n@@ -1,3 +1,3 @@\n a\n-b\n+B\n c\n")
	res, err := Apply([]byte("h\na\nb\nc\n"), f, nil)
	if err != nil || string(res.Text) != "h\na\nB\nc\n" || res.Hunks[0] != (HunkResult{Applied: true, Line: 2, Offset: 1}) {
		t.Errorf("offset: %v %q %+v", err, res.Text, res.Hunks)
	}
	// A hunk that fits as well 2 lines later as 2 lines earlier goes
	// later: GNU patch tries +d before -d.
	tie := parse("--- f\n+++ f\n@@ -4,3 +4,3 @@\n a\n-b\n+B\n c\n")
	res, err = Apply([]byte("q\na\nb\nc\nr\na\nb\nc\n"), tie, nil)
	if err != nil || string(res.Text) != "q\na\nb\nc\nr\na\nB\nc\n" || res.Hunks[0] != (HunkResult{Applied: true, Line: 6, Offset: 2}) {
		t.Errorf("offset tie: %v %q %+v", err, res.Text, res.Hunks)
	}
	if _, err := Apply([]byte("h\na\nb\nc\n"), f, &ApplyOptions{NoOffset: true}); !errors.Is(err, ErrRejected) {
		t.Errorf("NoOffset: %v", err)
	}
	// Fuzz.
	res, err = Apply([]byte("Z\nb\nc\n"), f, nil)
	if err != nil || res.Hunks[0].Fuzz != 1 || string(res.Text) != "Z\nB\nc\n" {
		t.Errorf("fuzz: %v %+v", err, res)
	}
	if _, err := Apply([]byte("Z\nb\nc\n"), f, &ApplyOptions{NoFuzz: true}); !errors.Is(err, ErrRejected) {
		t.Errorf("NoFuzz: %v", err)
	}
	// Already applied.
	res, err = Apply([]byte("a\nB\nc\n"), f, nil)
	var rej *RejectError
	if !errors.As(err, &rej) || !res.Hunks[0].Reversed || rej.Reason != "patch appears to be already applied" || string(res.Text) != "a\nB\nc\n" {
		t.Errorf("reversed: %v %+v", err, res)
	}
	// Creating an existing file.
	cf := parse("--- /dev/null\n+++ b/n\n@@ -0,0 +1 @@\n+n\n")
	res, err = Apply([]byte("n\n"), cf, nil)
	if !errors.As(err, &rej) || rej.Reason != "file to be created already exists" || !res.Hunks[0].Reversed {
		t.Errorf("create existing: %v %+v", err, res)
	}
	res, err = Apply([]byte("other\n"), cf, nil)
	if !errors.As(err, &rej) || res.Hunks[0].Reversed {
		t.Errorf("create over other text: %v %+v", err, res)
	}
	if res, err := Apply(nil, cf, nil); err != nil || string(res.Text) != "n\n" {
		t.Errorf("create: %v", err)
	}
	// Line ends must match.
	if _, err := Apply([]byte("a\r\nb\r\nc\r\n"), f, nil); !errors.Is(err, ErrRejected) {
		t.Errorf("CRLF text: %v", err)
	}
	// IgnoreBlanks (patch -l).
	bf := parse("--- f\n+++ f\n@@ -1,3 +1,3 @@\n a b\n-f\n+X\n d\n")
	for text, ok := range map[string]bool{
		"a  b\nf\nd\n": true, "a\tb\nf \nd\n": true, "a b\nF\nd\n": false, " a b\nf\nd\n": false,
	} {
		res, err := Apply([]byte(text), bf, &ApplyOptions{IgnoreBlanks: true, NoFuzz: true})
		if (err == nil) != ok {
			t.Errorf("IgnoreBlanks %q: %v", text, err)
		}
		if ok && !strings.HasPrefix(string(res.Text), strings.SplitN(text, "\n", 2)[0]+"\nX\n") {
			t.Errorf("IgnoreBlanks %q: context not kept: %q", text, res.Text)
		}
	}
	// Limits.
	if _, err := Apply([]byte("1\n2\n3\n"), f, &ApplyOptions{MaxElements: 2}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("MaxElements: %v", err)
	}
	long := bytes.Repeat([]byte("q\n"), 5000)
	if _, err := Apply(long, f, &ApplyOptions{MaxWork: 100}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("MaxWork: %v", err)
	}
	// Rejects.
	two := parse("--- f\n+++ f\n@@ -1,3 +1,4 @@\n a\n+n\n b\n c\n@@ -10,3 +11,3 @@\n x\n-y\n+Y\n z\n")
	res, err = Apply([]byte("a\nb\nc\n"), two, nil)
	if !errors.As(err, &rej) || fmt.Sprint(rej.Hunks) != "[2]" || rej.Total != 2 {
		t.Fatalf("partial: %v", err)
	}
	r := res.Rejects(two)
	if len(r.Hunks) != 1 || r.Hunks[0].OldStart != 11 || r.Hunks[0].NewStart != 12 {
		t.Errorf("rejects: %s", r)
	}
	if res.Rejects(two).String() != r.String() {
		t.Error("Rejects not repeatable")
	}
}

func TestReverse(t *testing.T) {
	f := &FilePatch{OldName: "a", NewName: "b", Created: true, NewMode: 0o100644, Hunks: []*Hunk{{
		OldStart: 1, OldLines: 2, NewStart: 1, NewLines: 2,
		Lines: []Line{{Delete, "x\n"}, {Insert, "y\n"}, {Equal, "z\n"}},
	}}}
	r := f.Reverse()
	if r.OldName != "b" || !r.Deleted || r.Created || r.OldMode != 0o100644 {
		t.Errorf("header: %+v", r)
	}
	if fmt.Sprint(r.Hunks[0].Lines) != fmt.Sprint([]Line{{Delete, "y\n"}, {Insert, "x\n"}, {Equal, "z\n"}}) {
		t.Errorf("lines %v", r.Hunks[0].Lines)
	}
	r.Hunks[0].Lines[0].Text = "changed"
	if f.Hunks[0].Lines[1].Text != "y\n" {
		t.Error("Reverse shares memory")
	}
}

func TestViews(t *testing.T) {
	fp, err := Unified("a", "b", []byte("1\n2\n3\n4\n5\n"), []byte("1\nTWO\n3\nnew\n4\n5\n"), &UnifiedOptions{Context: 1})
	if err != nil {
		t.Fatal(err)
	}
	h := fp.Hunks[0]
	var got []string
	for _, l := range h.Numbered() {
		got = append(got, fmt.Sprintf("%d,%d%c%s", l.OldLine, l.NewLine, " -+"[l.Op], strings.TrimSuffix(l.Text, "\n")))
	}
	want := "1,1 1|2,0-2|0,2+TWO|3,3 3|0,4+new|4,5 4"
	if g := strings.Join(got, "|"); g != want {
		t.Errorf("Numbered: %s\nwant      %s", g, want)
	}
	got = nil
	for _, r := range h.SideBySide() {
		got = append(got, fmt.Sprintf("%v:%d%q|%d%q", r.Changed, r.OldLine, r.Old, r.NewLine, r.New))
	}
	want = `false:1"1\n"|1"1\n" true:2"2\n"|2"TWO\n" false:3"3\n"|3"3\n" true:0""|4"new\n" false:4"4\n"|5"4\n"`
	if g := strings.Join(got, " "); g != want {
		t.Errorf("SideBySide: %s\nwant        %s", g, want)
	}
	// A whole-file view: one hunk covering everything.
	fp, _ = Unified("a", "b", []byte("1\n2\n3\n4\n5\n6\n7\n8\n9\n"), []byte("1\n2\n3\n4\nX\n6\n7\n8\n9\n"), &UnifiedOptions{Context: 1 << 30})
	if len(fp.Hunks) != 1 || len(fp.Hunks[0].SideBySide()) != 9 {
		t.Errorf("whole file: %d hunks", len(fp.Hunks))
	}
}
