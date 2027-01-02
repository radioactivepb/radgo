package media

import (
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/web/css"
)

func TestEnv(t *testing.T) {
	desk := Screen(1280, 800)
	phone := &Env{Width: 390, Height: 844, Resolution: 3, Color: 8, Pointer: "coarse",
		ColorScheme: "dark", ReducedMotion: true}
	paper := &Env{Type: "print", Width: 816, Height: 1056, Color: 8, OverflowBlock: "paged", Update: "none"}
	big := &Env{Width: 1000, Height: 500, FontSize: 20}
	tests := []struct {
		q    string
		env  *Env
		want bool
	}{
		{"(hover: hover) and (pointer: fine)", desk, true},
		{"(hover: hover)", phone, false},
		{"(any-pointer: coarse)", phone, true},
		{"(prefers-color-scheme: dark)", phone, true},
		{"(prefers-reduced-motion)", phone, true},
		{"(prefers-reduced-motion)", desk, false},
		{"(min-resolution: 2dppx)", phone, true},
		{"(orientation: portrait)", phone, true},
		{"screen and (max-width: 600px)", phone, true},
		{"print", paper, true},
		{"screen", paper, false},
		{"not screen", paper, true},
		{"(overflow-block: paged)", paper, true},
		{"(update)", paper, false},
		{"(min-width: 50em)", big, true}, // 50em = 1000px at 20px
		{"(min-width: 50.1em)", big, false},
		{"(width = 100vw)", big, true},
		{"(height < 30rem)", big, true},
		{"not (resolution: -300dpi)", desk, true}, // MQ4: known false, not unknown
		{"(width > -100px)", desk, true},
		{"(400px <= width <= 1280px)", desk, true},
		{"(1280px > width >= 400px)", desk, false},
		{"(aspect-ratio: 16/10)", desk, true},
		{"(min-aspect-ratio: 2)", desk, false},
		{"(foo) or (color)", desk, true},
		{"(foo) and (color)", desk, false},
		{"not (foo)", desk, false},
		{"", desk, true},
		{"(color)", &Env{}, false},
	}
	for _, tt := range tests {
		if got := Parse(tt.q).Match(tt.env); got != tt.want {
			t.Errorf("%q: %v, want %v", tt.q, got, tt.want)
		}
	}
}

func TestCustom(t *testing.T) {
	env := Screen(800, 600)
	env.Custom = func(f *Feature, raw css.Value) (bool, bool) {
		if f == nil && raw.Type == css.LeftParen {
			// (--theme: sepia), an author-defined feature.
			s := css.Serialize(raw.Children)
			return strings.ReplaceAll(s, " ", "") == "--theme:sepia", true
		}
		if f != nil && f.Name == "hover" {
			return false, true // pretend the mouse is gone
		}
		return false, false
	}
	for q, want := range map[string]bool{
		"(--theme: sepia)": true,
		"(--theme: dark)":  false,
		"(hover)":          false,
		"(pointer: fine)":  true,
	} {
		if got := Parse(q).Match(env); got != want {
			t.Errorf("%q: %v, want %v", q, got, want)
		}
	}
}

func TestStructure(t *testing.T) {
	l := Parse("not screen and (min-width: 40em), (400px < width <= 800px) or (hover)")
	if len(l) != 2 {
		t.Fatalf("%d queries", len(l))
	}
	q := l[0]
	if !q.Not || q.Type != "screen" || q.Cond.Kind != FeatureCond {
		t.Errorf("query 0: %+v", q)
	}
	f := q.Cond.Feature
	if f.Form != Plain || f.Prefix != "min" || f.Name != "width" || f.Value.Num != 40 || f.Value.Unit != "em" {
		t.Errorf("feature: %+v %+v", f, f.Value)
	}
	c := l[1].Cond
	if c.Kind != OrCond || len(c.Children) != 2 {
		t.Fatalf("query 1: %+v", c)
	}
	r := c.Children[0].Feature
	if r.Form != Range || r.LeftOp != Lt || r.RightOp != Le || r.Left.Num != 400 || r.Right.Num != 800 {
		t.Errorf("range: %+v", r)
	}
}

func TestDeep(t *testing.T) {
	q := strings.Repeat("(", 10000) + "color" + strings.Repeat(")", 10000)
	if got := Parse(q).String(); got == "" {
		t.Error("empty")
	}
	q = strings.Repeat("not (", 200) + "color" + strings.Repeat(")", 200)
	Parse(q).Match(Screen(1, 1))
}

func FuzzParse(f *testing.F) {
	for _, s := range []string{"screen and (min-width: 40em)", "(400px < width <= 800px)", "not ((color) or (hover))", "(aspect-ratio: 16/9), print", "(width: calc(1em + 2px))"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		l := Parse(s)
		text := l.String()
		// Past css.MaxNesting an opening token stays plain, and the text
		// that is written does not read back the same.
		if again := Parse(text).String(); len(s) <= css.MaxNesting && again != text {
			t.Fatalf("%q: %q reserializes as %q", s, text, again)
		}
		l.Match(Screen(800, 600))
	})
}
