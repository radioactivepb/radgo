package cascade

import (
	"testing"

	"git.radon.win/radon/radgo/radlib/web/html"
)

func FuzzCascade(f *testing.F) {
	for _, tc := range readCases(&testing.T{}) {
		f.Add(tc.body)
	}
	f.Add(`x-a { --a: var(--b, var(--c)); --b: var(--a); margin: var(--a) }`)
	f.Add(`@layer a { @layer b { x-a { all: revert-layer } } } x-a { color: revert }`)
	f.Fuzz(func(t *testing.T, src string) {
		doc := html.ParseString(`<!DOCTYPE html><x-p id=p class="a b" style="color: red; --x: 1px"><x-a id=a dir=rtl><x-b></x-b></x-a></x-p>`)
		c := New(nil)
		c.Loader = func(u string) (*Sheet, error) { return NewSheet(src, Author), nil }
		c.Add(NewSheet(src, Author))
		for _, s := range c.StyleDocument(doc) {
			for _, p := range []string{"color", "margin-left", "margin-inline-start", "display", "writing-mode"} {
				s.Value(p)
				s.Declarations(p)
			}
			for _, n := range s.CustomNames() {
				s.Custom(n)
			}
			for _, n := range s.Names() {
				s.Value(n)
			}
		}
		c.AtRules("keyframes")
	})
}
