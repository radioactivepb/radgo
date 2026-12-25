package cascade

import (
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/web/css"
)

// A Compute function can ask for the element's font size and color for a
// registered custom property, as ComputeFunc says, also if these are given by
// custom properties.
func TestComputeRegistered(t *testing.T) {
	c := New(nil)
	c.Compute = func(s *Style, name string, v []css.Value) []css.Value {
		if len(v) == 1 && v[0].Type == css.Dimension && v[0].Unit == "em" {
			from := s
			if name == "font-size" {
				from = s.Parent()
			}
			return from.Value("font-size") // it is always 1em here
		}
		if name == "--c" && v[0].IsIdent("currentcolor") {
			return s.Value("color")
		}
		return v
	}
	c.Add(NewSheet(`
		@property --l { syntax: "<length>"; inherits: true; initial-value: 0px }
		@property --c { syntax: "<color>"; inherits: true; initial-value: red }
	`, Author))
	style := func(parent *Style, text string) *Style {
		return c.Style(nil, Options{Parent: parent, Inline: css.ParseDeclarations(text)})
	}
	root := style(nil, "font-size: 10px")
	for text, want := range map[string]string{
		"font-size: 20px; --l: 1em":                                  "20px 20px",
		"--l: 1em; --size: 20px; font-size: var(--size)":             "20px 20px",
		"--l: 1em; --size: var(--z); --z: 20px; font: var(--size) x": "20px 20px",
		"--l: 1em": "10px 10px",
		// They depend on each other: neither has a value.
		"--l: 1em; font-size: var(--l)": "0px 10px",
	} {
		s := style(root, text)
		if got := css.Serialize(s.Value("--l")) + " " + css.Serialize(s.Value("font-size")); got != want {
			t.Errorf("%s: %s, want %s", text, got, want)
		}
		if got := css.Serialize(style(s, "font-size: 1px").Value("--l")); got != want[:strings.Index(want, " ")] {
			t.Errorf("%s: %s is inherited", text, got)
		}
	}
	if got := css.Serialize(style(root, "--c: currentcolor; --blue: blue; color: var(--blue)").Value("--c")); got != "blue" {
		t.Errorf("the color is %s, want blue", got)
	}
}
