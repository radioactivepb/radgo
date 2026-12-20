package cascade

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"git.radon.win/radon/radgo/radlib/web/css"
	"git.radon.win/radon/radgo/radlib/web/html"
)

// styleAll styles every element of a document and returns the time and
// the bytes allocated.
func styleAll(t *testing.T, sheet, doc string) (time.Duration, uint64) {
	t.Helper()
	var m0, m1 runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m0)
	t0 := time.Now()
	d := html.ParseString(doc)
	c := New(nil)
	c.Add(NewSheet(sheet, Author))
	c.StyleDocument(d)
	el := time.Since(t0)
	runtime.ReadMemStats(&m1)
	return el, m1.TotalAlloc - m0.TotalAlloc
}

func TestHostileVar(t *testing.T) {
	doubling := func(levels int) string {
		var b strings.Builder
		b.WriteString("p{--a0:x;")
		for i := 1; i <= levels; i++ {
			fmt.Fprintf(&b, "--a%d:var(--a%d) var(--a%d);", i, i-1, i-1)
		}
		fmt.Fprintf(&b, "width:var(--a%d)}", levels)
		return b.String()
	}
	var wide, chain, ring strings.Builder
	wide.WriteString("p{--big:" + strings.Repeat("x ", 30000) + ";")
	for i := 0; i < 2000; i++ {
		fmt.Fprintf(&wide, "--b%d:var(--big) var(--big);", i)
	}
	wide.WriteString("}")
	chain.WriteString("p{--a0:1;")
	for i := 1; i <= 20000; i++ {
		fmt.Fprintf(&chain, "--a%d:var(--a%d);", i, i-1)
	}
	chain.WriteString("width:var(--a20000)}")
	ring.WriteString("p{")
	for i := 0; i < 20000; i++ {
		fmt.Fprintf(&ring, "--a%d:var(--a%d);", i, (i+1)%20000)
	}
	ring.WriteString("width:var(--a0)}")
	for _, tc := range []struct {
		name, sheet, doc string
		alloc            uint64 // limit, bytes
	}{
		{"billion laughs", doubling(40), "<p>x", 64 << 20},
		// 2,000 declarations of 60,000 values each: 15 GB without a
		// per-element budget.
		{"wide", wide.String(), "<p>x", 256 << 20},
		// The same bomb on every element of a document.
		{"laughs on many elements", doubling(30), strings.Repeat("<p>x</p>", 3000), 512 << 20},
		{"long chain", chain.String(), "<p>x", 256 << 20},
		{"cycle of 20,000", ring.String(), "<p>x", 256 << 20},
	} {
		t.Run(tc.name, func(t *testing.T) {
			el, alloc := styleAll(t, tc.sheet, tc.doc)
			if limit := testutil.Scale(5 * time.Second); el > limit {
				t.Errorf("took %v, want at most %v", el, limit)
			}
			if alloc > tc.alloc {
				t.Errorf("allocated %d MB (limit %d MB)", alloc>>20, tc.alloc>>20)
			}
		})
	}
}

// Substitutions are shared between elements only when everything they
// read is the same.
func TestSubstitutionMemoKeys(t *testing.T) {
	c := New(nil)
	d := html.ParseString(`<style>
div { --pair: var(--v) var(--v); width: var(--v) }
.a { --v: 1px } .b { --v: 2px } .c { --v: var(--missing, 3px) }
</style><div class=a id=a></div><div class=b id=b></div><div class=c id=c></div><div id=d></div>`)
	c.Add(DocumentSheets(d, "", nil)...)
	styles := c.StyleDocument(d)
	want := map[string]string{"a": "1px 1px", "b": "2px 2px", "c": "3px 3px", "d": ""}
	d.Descendants(func(n *html.Node) bool {
		id, _ := n.Attrib("id")
		if w, ok := want[id]; ok {
			v, _ := styles[n].Custom("--pair")
			got := css.Serialize(v)
			if got != w {
				t.Errorf("%s: --pair = %q, want %q", id, got, w)
			}
		}
		return true
	})
}

// TestHostileNestedVar is the regression test for #242: var() nested in
// a function doubles a shared tree at each level, so the substitution
// bound must count nested component values, not just the top level.
func TestHostileNestedVar(t *testing.T) {
	const levels = 40
	var b strings.Builder
	b.WriteString("p{--a0:x;")
	for i := 1; i <= levels; i++ {
		fmt.Fprintf(&b, "--a%d:f(var(--a%d) var(--a%d));", i, i-1, i-1)
	}
	fmt.Fprintf(&b, "width:var(--a%d)}", levels)
	b.WriteString("b{--a0:x;--a1:f(var(--a0) var(--a0));--a2:f(var(--a1) var(--a1));--ok:calc(var(--a2) + 1px)}")
	c := New(nil)
	c.Add(NewSheet(b.String(), Author))
	for n, s := range c.StyleDocument(html.ParseString("<p>x<b>y</b>")) {
		if n.Data == "b" {
			// Small nested values still substitute.
			if v, ok := s.Custom("--ok"); !ok || css.Serialize(v) != "calc(f(f(x x) f(x x)) + 1px)" {
				t.Errorf("--ok = %q, %v", css.Serialize(v), ok)
			}
			continue
		}
		if n.Data != "p" {
			continue
		}
		for _, name := range s.CustomNames() {
			v, _ := s.Custom(name)
			if got := countValues(v, maxSubstituted); got > maxSubstituted {
				t.Fatalf("%s has more than %d component values", name, maxSubstituted)
			}
		}
		if v, ok := s.Custom(fmt.Sprintf("--a%d", levels)); ok {
			t.Errorf("--a%d = %d values, want guaranteed-invalid", levels, countValues(v, maxSubstituted))
		}
		s.Value("width")
	}
}
