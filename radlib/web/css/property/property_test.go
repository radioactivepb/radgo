package property

import (
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"git.radon.win/radon/radgo/radlib/web/css"
)

func TestSyntax(t *testing.T) {
	r := Standard()
	tests := []struct {
		def, val string
		want     bool
	}{
		{"a b c", "a b c", true},
		{"a b c", "a c b", false},
		{"a && b && c", "c a b", true},
		{"a && b", "a", false},
		{"a || b || c", "c a", true},
		{"a || b", "", false},
		{"a | b | c", "b", true},
		{"a | b", "a b", false},
		{"a*", "", true},
		{"a+", "a a a", true},
		{"a?", "a a", false},
		{"a{2}", "a a", true},
		{"a{2,3}", "a a a a", false},
		{"a{2,}", "a a a a", true},
		{"<length>#", "1px, 2px,3px", true},
		{"<length>#", "1px, 2px,", false},
		{"<length>#{2}", "1px, 2px", true},
		{"[ a? b? ]!", "", false},
		{"[ a? b? ]!", "b", true},
		{"a? , b", "b", true},
		{"a? , b", "a, b", true},
		{"a? , b", ", b", false},
		{"a , b? , c", "a, c", true},
		{"a , b?", "a", true},
		{"a , b?", "a,", false},
		{"f( <number>{2} )", "f(1 2)", true},
		{"f( <number>{2} )", "f(1)", false},
		{"f()", "f()", true},
		{"'[' <custom-ident>* ']'", "[a b]", true},
		{"'[' <custom-ident>* ']'", "[]", true},
		{"( <number> )", "(1)", true},
		{"<length [0,∞]>", "-1px", false},
		{"<length [0,∞]>", "calc(-1px)", true}, // clamped later
		{"<length>", "0", true},
		{"<length>", "1", false},
		{"<length-percentage>", "calc(1px + 5%)", true},
		{"<integer>", "1.5", false},
		{"<integer>", "calc(3 / 2)", true},
		{"<angle>", "calc(1turn - 10deg)", true},
		{"<angle>", "10px", false},
		{"<color>", "color-mix(in oklab, red, blue)", true},
		{"<color>", "nope", false},
		{"<custom-ident>", "inherit", false},
		{"<url>", `url("x")`, true},
		{"<url>", "url(x)", true},
		{"<string>+", `"a" "b"`, true},
		{"<declaration-value>", "1 2 (3) {4}", true},
	}
	for _, tt := range tests {
		s, err := ParseSyntax(tt.def)
		if err != nil {
			t.Errorf("ParseSyntax(%q): %v", tt.def, err)
			continue
		}
		if got := r.Match(s, css.ParseComponentValues(tt.val)); got != tt.want {
			t.Errorf("%q against %q: %v, want %v", tt.val, tt.def, got, tt.want)
		}
	}
}

func TestValid(t *testing.T) {
	r := Standard()
	tests := []struct {
		prop, val string
		want      bool
	}{
		{"margin", "1px auto", true},
		{"margin", "1px 2px 3px 4px 5px", false},
		{"margin", "inherit", true},
		{"margin", "var(--x)", true},
		{"margin", "", false},
		{"--anything", "{ whatever }", true},
		{"nope", "1px", false},
		{"border", "1px solid red", true},
		{"border", "solid 1px", true},
		{"border", "solid solid", false},
		{"font", "italic bold 12px/30px Georgia, serif", true},
		{"font", "12px", false},
		{"background", "url(a.png) no-repeat center / cover, linear-gradient(red, blue)", true},
		{"background", "red, url(a.png)", false}, // color only in the final layer
		{"grid-template-columns", "[full-start] minmax(1em, 1fr) [main-start] minmax(0, 40em) [main-end]", true},
		{"transform", "translate(10px, 20%) rotate(45deg) scale(1.5)", true},
		{"transition", "opacity 0.3s ease-in-out, transform 1s", true},
		{"color", "rgb(0 0 0 / 50%)", true},
		{"display", "inline flex", true},
		{"display", "flex flex", false},
	}
	for _, tt := range tests {
		if got := r.Valid(tt.prop, css.ParseComponentValues(tt.val)); got != tt.want {
			t.Errorf("%s: %q valid %v, want %v", tt.prop, tt.val, got, tt.want)
		}
	}
}

func TestRegistry(t *testing.T) {
	r := NewRegistry(Standard())
	if err := r.AddType("spacing", "<length> | tight | loose"); err != nil {
		t.Fatal(err)
	}
	r.Add(NewProperty("-x-gap", "<spacing>{1,2}", "tight", true))
	if !r.Valid("-x-gap", css.ParseComponentValues("tight 2px")) || r.Valid("-x-gap", css.ParseComponentValues("2%")) {
		t.Error("custom property validation")
	}
	if Standard().Lookup("-x-gap") != nil {
		t.Error("NewRegistry changed Standard")
	}
	if p := r.Lookup("MARGIN"); p == nil || !p.IsShorthand() || p.Longhands[0] != "margin-top" || p.Inherited {
		t.Errorf("margin: %+v", p)
	}
	if p := r.Lookup("color"); p == nil || !p.Inherited || p.Initial != "CanvasText" {
		t.Errorf("color: %+v", p)
	}
}

// TestBudget checks that ambiguous grammars against long values stay
// fast.
func TestBudget(t *testing.T) {
	r := Standard()
	s := MustParseSyntax("[ a? b? c? ]* d")
	long := css.ParseComponentValues(strings.Repeat("a b c ", 200) + "e")
	start := time.Now()
	r.Match(s, long)
	if d := time.Since(start); d > testutil.Scale(2*time.Second) {
		t.Errorf("took %v", d)
	}
	start = time.Now()
	r.Valid("grid-template", css.ParseComponentValues(strings.Repeat("[a] 1fr ", 300)))
	if d := time.Since(start); d > testutil.Scale(2*time.Second) {
		t.Errorf("grid-template took %v", d)
	}
}

func FuzzValid(f *testing.F) {
	f.Add("background", "url(a) center / cover, red")
	f.Add("grid", "auto-flow dense / 1fr 2fr")
	f.Add("font", "bold 1em/1.2 serif")
	names := Standard().Names()
	f.Fuzz(func(t *testing.T, prop, val string) {
		if len(val) > 200 {
			return
		}
		r := Standard()
		vs := css.ParseComponentValues(val)
		r.Valid(prop, vs)
		r.Valid(names[len(val)%len(names)], vs)
	})
}

// Browsers take bare numbers for the stroke's lengths, but none below zero.
func TestStrokeNumbers(t *testing.T) {
	for text, want := range map[string]bool{
		"stroke-width: 2": true, "stroke-width: 2px": true, "stroke-width: -1": false, "stroke-width: -1px": false,
		"stroke-dashoffset: -2": true, "stroke-dasharray: 1 2, 3px": true, "stroke-dasharray: 1 -2": false,
	} {
		d := css.ParseDeclarations(text)[0]
		if got := Standard().Valid(d.Name, d.Value); got != want {
			t.Errorf("%s: %v", text, got)
		}
	}
}
