package property

import (
	"compress/gzip"
	"encoding/json"
	"os"
	"sort"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/web/css"
)

// norm canonicalizes a value for comparison: case-folded keywords,
// numbers by value, url(x) and url("x") alike, single spaces.
func norm(vs []css.Value) string {
	var parts []string
	for _, v := range nonWS(vs) {
		if v.Type == css.Hash || v.Type == css.Function {
			if c, err := css.ParseColor(v); err == nil {
				if col, ok := c.Absolute(); ok {
					parts = append(parts, col.String())
					continue
				}
			}
		}
		switch v.Type {
		case css.Ident:
			parts = append(parts, strings.ToLower(v.Value))
		case css.Number:
			parts = append(parts, css.FormatNumber(v.Num))
		case css.Percentage:
			parts = append(parts, css.FormatNumber(v.Num)+"%")
		case css.Dimension:
			if v.Num == 0 && css.KindOf(strings.ToLower(v.Unit)) == css.LengthUnit {
				parts = append(parts, "0") // 0px is 0
				continue
			}
			parts = append(parts, css.FormatNumber(v.Num)+strings.ToLower(v.Unit))
		case css.URL:
			parts = append(parts, "url("+v.Value+")")
		case css.String:
			parts = append(parts, `"`+v.Value+`"`)
		case css.Function:
			if m, err := css.ParseMath(v); err == nil {
				parts = append(parts, m.Serialize())
				continue
			}
			if strings.EqualFold(v.Value, "url") {
				args := nonWS(v.Children)
				if len(args) == 1 && args[0].Type == css.String {
					parts = append(parts, "url("+args[0].Value+")")
					continue
				}
			}
			parts = append(parts, strings.ToLower(v.Value)+"("+norm(v.Children)+")")
		case css.LeftBracket:
			if len(nonWS(v.Children)) == 0 {
				continue // Chrome drops empty line names
			}
			parts = append(parts, "["+norm(v.Children)+"]")
		case css.LeftParen, css.LeftBrace:
			parts = append(parts, v.Token.String()+norm(v.Children)+v.Token.String())
		default:
			parts = append(parts, v.Token.String())
		}
	}
	return strings.Join(parts, " ")
}

func normString(s string) string { return norm(css.ParseComponentValues(s)) }

// sameLonghand compares one longhand value with Chrome's, treating
// "initial" and the property's initial value as equal, item by item in
// comma-separated lists.
func sameLonghand(r *Registry, longhand string, mine []css.Value, chrome string) bool {
	a := css.SplitCommas(mine)
	b := css.SplitCommas(css.ParseComponentValues(chrome))
	init := "initial"
	if p := r.Lookup(longhand); p != nil {
		init = normString(p.Initial)
	}
	isInit := func(s string) bool { return s == "initial" || s == init }
	if len(a) == 1 && isInit(norm(a[0])) {
		// A single initial stands for initial in every layer.
		for _, y := range b {
			if !isInit(norm(y)) {
				return false
			}
		}
		return true
	}
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		x, y := norm(a[i]), norm(b[i])
		if x == y {
			continue
		}
		if isInit(x) && isInit(y) {
			continue
		}
		if equivalentSerialization(x, y) {
			continue
		}
		return false
	}
	return true
}

// TestExpandChrome compares shorthand expansion with Chrome's CSSOM on
// WPT's valid shorthand values and testdata/extra.txt
// (testdata/expand.sh).
func TestExpandChrome(t *testing.T) {
	f, err := os.Open("testdata/chrome-expand.json.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var rows [][3]any
	if err := json.NewDecoder(z).Decode(&rows); err != nil {
		t.Fatal(err)
	}
	r := Standard()
	pass, fail, skip := 0, 0, 0
	byProp := map[string]int{}
	for _, row := range rows {
		prop, val := row[0].(string), row[1].(string)
		chrome := row[2].(map[string]any)
		if len(chrome) == 0 {
			skip++ // Chrome rejects or lacks the value
			continue
		}
		p := r.Lookup(prop)
		if !p.IsShorthand() {
			continue // an alias of a longhand (-webkit-transform)
		}
		out, ok := r.Expand(prop, css.ParseComponentValues(val))
		if !ok {
			fail++
			byProp[prop]++
			if testing.Verbose() {
				t.Logf("%s: %q: no expansion", prop, val)
			}
			continue
		}
		good := true
		for i, l := range p.Longhands {
			cv, ok := chrome[l].(string)
			if !ok || r.Lookup(l) == nil {
				continue // a longhand Chrome or the registry lacks
			}
			if !sameLonghand(r, l, out[i], cv) {
				good = false
				if testing.Verbose() {
					t.Logf("%s: %q: %s = %q, Chrome %q", prop, val, l, css.Serialize(out[i]), cv)
				}
			}
		}
		if good {
			pass++
		} else {
			fail++
			byProp[prop]++
		}
	}
	var ps []string
	for p := range byProp {
		ps = append(ps, p)
	}
	sort.Slice(ps, func(i, j int) bool { return byProp[ps[i]] > byProp[ps[j]] })
	for _, p := range ps {
		t.Logf("%4d %s", byProp[p], p)
	}
	t.Logf("pass %d, fail %d, Chrome rejects %d", pass, fail, skip)
	if fail > maxExpandFailures {
		t.Errorf("%d expansions differ from Chrome, more than the %d allowed", fail, maxExpandFailures)
	}
}

// maxExpandFailures counts the known differences: serialization details
// of Chrome's (repeat-x for "repeat no-repeat", path() data normalized,
// calc() simplified, default arguments dropped) and -webkit-border-radius,
// whose legacy two-value form this package treats as border-radius.
const maxExpandFailures = 8

// equivalentSerialization accepts Chrome's canonical forms of the same
// specified value: repeated values collapsed ("space space" is
// "space"), keywords moved to their canonical place ("fill 1" is
// "1 fill"), and default offsets dropped ("entry 0%" is "entry").
func equivalentSerialization(mine, chrome string) bool {
	a, b := strings.Fields(mine), strings.Fields(chrome)
	collapsed := true
	for _, x := range a {
		if x != a[0] {
			collapsed = false
		}
	}
	if collapsed && len(b) == 1 && b[0] == a[0] {
		return true
	}
	sa, sb := append([]string(nil), a...), append([]string(nil), b...)
	sort.Strings(sa)
	sort.Strings(sb)
	if strings.Join(sa, " ") == strings.Join(sb, " ") {
		return true
	}
	if len(a) == 2 && len(b) == 1 && a[0] == b[0] && (a[1] == "0%" || a[1] == "100%") {
		return true
	}
	// "first baseline" is "baseline"; a lone position gets "center".
	if strings.ReplaceAll(mine, "first baseline", "baseline") == chrome || mine+" center" == chrome {
		return true
	}
	return false
}

func TestExpand(t *testing.T) {
	r := Standard()
	tests := []struct {
		prop, val string
		want      []string
	}{
		{"margin", "1px 2px 3px", []string{"1px", "2px", "3px", "2px"}},
		{"margin", "inherit", []string{"inherit", "inherit", "inherit", "inherit"}},
		{"overflow", "hidden", []string{"hidden", "hidden"}},
		{"flex", "2", []string{"2", "1", "0%"}},
		{"flex", "none", []string{"0", "0", "auto"}},
		{"grid-row", "a", []string{"a", "a"}},
		{"grid-row", "2", []string{"2", "auto"}},
		{"border-radius", "1px / 2px", []string{"1px 2px", "1px 2px", "1px 2px", "1px 2px"}},
		{"white-space", "pre", []string{"preserve", "nowrap"}},
		{"page-break-after", "always", []string{"page"}},
		{"grid-template", `"a b" 10px "c d" / 1fr 2fr`, []string{`10px auto`, "1fr 2fr", `"a b" "c d"`}},
	}
	for _, tt := range tests {
		out, ok := r.Expand(tt.prop, css.ParseComponentValues(tt.val))
		if !ok {
			t.Errorf("%s: %q: no expansion", tt.prop, tt.val)
			continue
		}
		var got []string
		for _, v := range out {
			got = append(got, css.Serialize(v))
		}
		if strings.Join(got, "|") != strings.Join(tt.want, "|") {
			t.Errorf("%s: %q: %q, want %q", tt.prop, tt.val, got, tt.want)
		}
	}
	if _, ok := r.Expand("margin", css.ParseComponentValues("1px var(--x)")); ok {
		t.Error("Expand accepted var()")
	}
	if _, ok := r.Expand("color", css.ParseComponentValues("red")); ok {
		t.Error("Expand of a longhand")
	}
}

func TestSplitPosition(t *testing.T) {
	for in, want := range map[string]string{
		"top":                  "center|top",
		"left":                 "left|center",
		"10px":                 "10px|center",
		"bottom left":          "left|bottom",
		"10px 20%":             "10px|20%",
		"right 10px bottom 5%": "right 10px|bottom 5%",
		"top 5px left":         "left|top 5px",
	} {
		x, y := SplitPosition(nonWS(css.ParseComponentValues(in)))
		if got := css.Serialize(join(x)) + "|" + css.Serialize(join(y)); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestSetExpander(t *testing.T) {
	r := NewRegistry(Standard())
	r.SetExpander("margin", func(r *Registry, p *Property, vs []css.Value) ([][]css.Value, bool) {
		return [][]css.Value{vs, nil, nil, nil}, true
	})
	out, ok := r.Expand("margin", css.ParseComponentValues("1px"))
	if !ok || css.Serialize(out[0]) != "1px" || css.Serialize(out[1]) != "initial" {
		t.Errorf("custom expander: %v %v", out, ok)
	}
}
