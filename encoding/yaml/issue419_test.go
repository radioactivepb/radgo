package yaml

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/v2/internal/testutil"
)

// issue419Chain is n mappings, each merging the one before it:
//
//	a0: &a0 {x: 1}
//	a1: &a1 {<<: *a0, y1: 1}
//	a2: &a2 {<<: *a1, y2: 1}
func issue419Chain(n int) []byte {
	var b strings.Builder
	b.WriteString("a0: &a0 {x: 1}\n")
	for i := 1; i < n; i++ {
		fmt.Fprintf(&b, "a%d: &a%d {<<: *a%d, y%d: 1}\n", i, i, i-1, i)
	}
	return []byte(b.String())
}

// Issue #419: a merge source was expanded again by every mapping that
// merged it, directly or through another merge, so a chain of n merges
// cost n*n*n/6 steps for n*n/2 pairs of output, and the alias budget saw
// only about n*n of them. Each source is now expanded once per decode.
func TestIssue419MergeChain(t *testing.T) {
	// The result is what it was.
	var v map[string]map[string]int
	if err := Unmarshal(issue419Chain(40), &v); err != nil {
		t.Fatal(err)
	}
	for i := range 40 {
		m := v[fmt.Sprint("a", i)]
		if len(m) != i+1 || m["x"] != 1 || i > 0 && m[fmt.Sprint("y", i)] != 1 {
			t.Fatalf("a%d = %v", i, m)
		}
	}
	// Precedence through a shared source: explicit keys win, then the
	// earlier merge; the shared mapping is not changed by its users.
	src := `
base: &base {k: base, only: base}
l: &l {<<: *base, k: l, lk: l}
r: &r {<<: *base, k: r, rk: r, lk: r}
lr: {<<: [*l, *r]}
rl: {<<: [*r, *l], only: rl}
again: {<<: *l}
`
	var got map[string]map[string]string
	if err := Unmarshal([]byte(src), &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]map[string]string{
		"base":  {"k": "base", "only": "base"},
		"l":     {"k": "l", "lk": "l", "only": "base"},
		"r":     {"k": "r", "rk": "r", "lk": "r", "only": "base"},
		"lr":    {"k": "l", "lk": "l", "rk": "r", "only": "base"},
		"rl":    {"k": "r", "lk": "r", "rk": "r", "only": "rl"},
		"again": {"k": "l", "lk": "l", "only": "base"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}

	// The budget is charged what expanding again would have charged, so
	// the same chain is refused at the same place as before the fix.
	var a any
	err := Unmarshal(issue419Chain(950), &a)
	if err == nil || !strings.Contains(err.Error(), "a825: document expands too much through aliases") {
		t.Errorf("chain of 950: err = %v, want the alias budget error at a825", err)
	}
	// A mapping that merges itself through another is still refused.
	err = Unmarshal([]byte("a: &a {<<: *b}\nb: &b {<<: *a}\nc: {<<: *a}\n"), &a)
	if err == nil {
		t.Error("merge cycle accepted")
	}
}

// The output of a chain is n*n/2 pairs; the work must not grow faster.
func TestIssue419MergeChainGrowth(t *testing.T) {
	for _, tc := range []struct {
		name string
		into func() any
	}{
		{"any", func() any { return new(any) }},
		{"map", func() any { return new(map[string]map[string]int) }},
		{"node", func() any { return new(map[string]Node) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testutil.CheckGrowth(t, 60, 480, 2.5, func(n int) func() {
				data := issue419Chain(n)
				return func() {
					if err := Unmarshal(data, tc.into()); err != nil {
						t.Fatal(err)
					}
				}
			})
		})
	}
}
