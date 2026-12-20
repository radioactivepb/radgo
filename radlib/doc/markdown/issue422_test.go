package markdown

import (
	"strings"
	"testing"
)

// Issue #422: every link walked all open brackets to make the "["
// openers inactive, so n unmatched "[" or "![" followed by n links cost
// n*n steps with default options.
func TestIssue422OpenBracketsThenLinksLinear(t *testing.T) {
	for _, tc := range []struct {
		name string
		gen  func(n int) string
	}{
		{"inline", func(n int) string { return strings.Repeat("[", n) + strings.Repeat("[a](b)", n) }},
		{"reference", func(n int) string { return "[a]: /u\n\n" + strings.Repeat("[", n) + strings.Repeat("[a]", n) }},
		{"image-openers", func(n int) string { return strings.Repeat("![", n) + strings.Repeat("[a](b)", n) }},
		{"mixed-openers", func(n int) string { return strings.Repeat("![[", n) + strings.Repeat("[a](b)", n) }},
		{"images", func(n int) string { return strings.Repeat("[", n) + strings.Repeat("![a](b)", n) }},
		{"closers-after", func(n int) string {
			return strings.Repeat("[", n) + strings.Repeat("[a](b)", n) + strings.Repeat("](c)", n)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, opt := range []*Options{nil, &CommonMark} {
				f5Linear(t, opt, tc.gen)
			}
		})
	}
}

// The output is what it was: a link deactivates every "[" opener below
// it, however many links came before, and leaves "![" openers alone.
func TestIssue422LinksInLinks(t *testing.T) {
	for src, want := range map[string]string{
		"[x [a](b) y](c)":                `<p>[x <a href="b">a</a> y](c)</p>`,
		"[[x [a](b) y](c) z](d)":         `<p>[[x <a href="b">a</a> y](c) z](d)</p>`,
		"[x [a](b) [c](d) y](e)":         `<p>[x <a href="b">a</a> <a href="d">c</a> y](e)</p>`,
		"![x [a](b) y](c)":               `<p><img src="c" alt="x a y" /></p>`,
		"[p ![x [a](b) y](c) q](d)":      `<p>[p <img src="c" alt="x a y" /> q](d)</p>`,
		"![p ![x [a](b) y](c) q](d)":     `<p><img src="d" alt="p x a y q" /></p>`,
		"[x ![i](j) y](c)":               `<p><a href="c">x <img src="j" alt="i" /> y</a></p>`,
		"[a](b) [x [c](d) y](e)":         `<p><a href="b">a</a> [x <a href="d">c</a> y](e)</p>`,
		"[x [a](b)](c) [y](d)":           `<p>[x <a href="b">a</a>](c) <a href="d">y</a></p>`,
		"[o [a](b) ![i [c](d) j](k)](e)": `<p>[o <a href="b">a</a> <img src="k" alt="i c j" />](e)</p>`,
	} {
		if got := strings.TrimSpace(string(ToHTML([]byte(src), &CommonMark))); got != want {
			t.Errorf("ToHTML(%q)\n got %s\nwant %s", src, got, want)
		}
	}
}
