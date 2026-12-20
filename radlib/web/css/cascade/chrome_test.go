package cascade

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/v2/net/dataurl"
	"git.radon.win/radon/radlib-go/v2/web/css"
	"git.radon.win/radon/radlib-go/v2/web/css/selector"
	"git.radon.win/radon/radlib-go/v2/web/html"
)

// knownDiffs lists case/element/property results that differ from
// Chrome on purpose, with the reason.
var knownDiffs = map[string]string{
	// An important revert-layer in the layer that ranks highest rolls
	// back to the next layer (here the green !important in layer b), as
	// css-cascade-5 says; Chrome 158 rolls back to the user agent
	// origin, as revert would.
	"revert-layer important/b/color":             "chrome revert-layer !important",
	"revert-layer important/b/border-top-color":  "chrome revert-layer !important",
	"revert-layer important/b/border-left-color": "chrome revert-layer !important",
	// Chrome sizes the monospace generic family at 13px when the font
	// size comes from a keyword (also when inherited); the test's
	// compute function does not model that.
	"html defaults [ua]/code/font-size":    "monospace size",
	"html defaults [ua]/pre/font-size":     "monospace size",
	"html defaults [ua]/pre/margin-top":    "monospace size",
	"html defaults [ua]/pre/margin-bottom": "monospace size",
	// getComputedStyle() reports used margins, which need layout.
	"html defaults [ua]/hr/margin-left":            "used value",
	"html defaults [ua]/hr/margin-right":           "used value",
	"html defaults [ua]/hr/margin-inline-start":    "used value",
	"html defaults [ua]/table/margin-left":         "used value",
	"html defaults [ua]/table/margin-right":        "used value",
	"html defaults [ua]/table/margin-inline-start": "used value",
	// The HTML Standard centers th text with a rule it describes in
	// prose only (it applies when the parent's text-align is initial).
	"html defaults [ua]/th/text-align": "prose-only UA rule",
}

// testCase is one case of testdata/cases.txt.
type testCase struct{ name, body string }

func readCases(t *testing.T) []testCase {
	b, err := os.ReadFile("testdata/cases.txt")
	if err != nil {
		t.Fatal(err)
	}
	var out []testCase
	for _, chunk := range strings.Split(string(b), "=== ")[1:] {
		name, body, _ := strings.Cut(chunk, "\n")
		out = append(out, testCase{strings.TrimSpace(name), body})
	}
	return out
}

// dataLoader loads data: URLs, for @import tests.
func dataLoader(u string) (*Sheet, error) {
	d, err := dataurl.Parse(u)
	if err != nil {
		return nil, err
	}
	if d == nil {
		return nil, errors.New("no data")
	}
	return NewSheet(string(d.Body), Author), nil
}

var fontWidths = map[string]string{
	"ultra-condensed": "50%", "extra-condensed": "62.5%", "condensed": "75%",
	"semi-condensed": "87.5%", "normal": "100%", "semi-expanded": "112.5%",
	"expanded": "125%", "extra-expanded": "150%", "ultra-expanded": "200%",
}

var fontSizes = map[string]float64{
	"xx-small": 9, "x-small": 10, "small": 13, "medium": 16, "large": 18,
	"x-large": 24, "xx-large": 32, "xxx-large": 48,
}

// px returns a computed font-size in px.
func px(v []css.Value) float64 {
	if v = trim(v); len(v) == 1 && v[0].Type == css.Dimension && v[0].Unit == "px" {
		return v[0].Num
	}
	return 16
}

func pxValue(f float64) []css.Value {
	return css.ParseComponentValues(css.FormatNumber(float64(int64(f*10000+0.5))/10000) + "px")
}

// absolutize turns em lengths into px for the element's font size.
func absolutize(s *Style, v []css.Value) []css.Value {
	out := make([]css.Value, len(v))
	copy(out, v)
	for i, x := range out {
		if x.Type == css.Dimension && strings.EqualFold(x.Unit, "em") {
			out[i] = pxValue(x.Num * px(s.Value("font-size")))[0]
		}
	}
	return out
}

// chromeCompute approximates the computed values Chrome reports for the
// properties the tests read, for values written in px.
func chromeCompute(s *Style, name string, v []css.Value) []css.Value {
	isColor := name == "color" || strings.HasSuffix(name, "-color")
	if r := s.Cascade().Registered(name); r != nil && r.Syntax == "<color>" {
		isColor = true
	}
	switch {
	case name == "font-size":
		parent := 16.0
		if p := s.Parent(); p != nil {
			parent = px(p.Value("font-size"))
		}
		x := trim(v)
		if len(x) == 1 {
			switch {
			case x[0].Type == css.Ident:
				if f, ok := fontSizes[strings.ToLower(x[0].Value)]; ok {
					return pxValue(f)
				}
				switch strings.ToLower(x[0].Value) {
				case "larger":
					return pxValue(parent * 1.2)
				case "smaller":
					return pxValue(parent / 1.2)
				}
			case x[0].Type == css.Dimension && strings.EqualFold(x[0].Unit, "em"):
				return pxValue(parent * x[0].Num)
			case x[0].Type == css.Percentage:
				return pxValue(parent * x[0].Num / 100)
			}
		}
		return v
	case name == "font-weight":
		parent := 400.0
		if p := s.Parent(); p != nil {
			if pv := trim(p.Value("font-weight")); len(pv) == 1 && pv[0].Type == css.Number {
				parent = pv[0].Num
			}
		}
		switch identOf(v, "") {
		case "normal":
			return css.ParseComponentValues("400")
		case "bold":
			return css.ParseComponentValues("700")
		case "bolder":
			w := 900.0
			switch {
			case parent < 350:
				w = 400
			case parent < 550:
				w = 700
			}
			return css.ParseComponentValues(css.FormatNumber(w))
		}
		return v
	case name == "font-family":
		// Chrome reports its default serif font for the generic family.
		if identOf(v, "") == "serif" {
			return css.ParseComponentValues(`"Times New Roman"`)
		}
	case name == "text-align":
		if identOf(v, "") == "match-parent" {
			if p := s.Parent(); p != nil {
				return p.Value("text-align")
			}
			return css.ParseComponentValues("start")
		}
	case strings.HasPrefix(name, "margin-") || strings.HasPrefix(name, "padding-"):
		return absolutize(s, v)
	case isColor:
		cur := css.Color{}
		if name == "color" {
			if p := s.Parent(); p != nil {
				cur = colorOf(p.Value("color"))
			}
		} else {
			cur = colorOf(s.Value("color"))
		}
		if len(trim(v)) == 1 {
			if cv, err := css.ParseColor(trim(v)[0]); err == nil {
				return css.ParseComponentValues(cv.Resolve(&css.ColorContext{CurrentColor: cur}).String())
			}
		}
	case strings.HasPrefix(name, "border-") && strings.HasSuffix(name, "-width"):
		st := identOf(s.Value(strings.TrimSuffix(name, "-width")+"-style"), "none")
		if st == "none" || st == "hidden" {
			return css.ParseComponentValues("0px")
		}
		if identOf(v, "") == "medium" {
			return css.ParseComponentValues("3px")
		}
	case name == "font-width":
		if w, ok := fontWidths[identOf(v, "")]; ok {
			return css.ParseComponentValues(w)
		}
	case name == "display":
		// An inline box with a writing mode orthogonal to its parent's
		// becomes inline-block (css-writing-modes-4 3.1).
		if p := s.Parent(); p != nil && identOf(v, "") == "inline" && identOf(s.Value("writing-mode"), "") != identOf(p.Value("writing-mode"), "") {
			return css.ParseComponentValues("inline-block")
		}
	case name == "content":
		if s.PseudoElement() != "" && identOf(v, "") == "normal" {
			return css.ParseComponentValues("none")
		}
	}
	return v
}

func colorOf(v []css.Value) css.Color {
	if len(trim(v)) == 1 {
		if cv, err := css.ParseColor(trim(v)[0]); err == nil {
			return cv.Resolve(&css.ColorContext{})
		}
	}
	return css.Color{}
}

var wsRun = regexp.MustCompile(`\s+`)

// normalize serializes a value for comparison with Chrome's.
func normalize(v []css.Value) string {
	var b strings.Builder
	for i, x := range trim(v) {
		if x.Type == css.Dimension && x.Num == 0 && css.KindOf(strings.ToLower(x.Unit)) == css.LengthUnit {
			b.WriteString("0px")
			continue
		}
		if x.Type == css.Number && x.Num == 0 && i == 0 && len(trim(v)) == 1 {
			b.WriteString("0px")
			continue
		}
		b.WriteString(css.Serialize([]css.Value{x}))
	}
	return strings.TrimSpace(wsRun.ReplaceAllString(b.String(), " "))
}

func TestChrome(t *testing.T) {
	f, err := os.Open("testdata/chrome.json.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var want map[string]map[string]map[string]string
	if err := json.NewDecoder(zr).Decode(&want); err != nil {
		t.Fatal(err)
	}
	pass, fail := 0, 0
	for _, tc := range readCases(t) {
		exp := want[tc.name]
		if exp == nil {
			t.Errorf("%s: no Chrome results; run testdata/chrome.sh", tc.name)
			continue
		}
		doc := html.ParseString("<!DOCTYPE html><html><body>" + tc.body + "</body></html>")
		c := New(nil)
		c.Loader = dataLoader
		c.Compute = chromeCompute
		if strings.HasSuffix(tc.name, " [ua]") {
			c.Add(UserAgentSheets(false)...)
		}
		c.Add(DocumentSheets(doc, "", nil)...)
		styles := c.StyleDocument(doc)
		byID := map[string]*Style{}
		for n, s := range styles {
			if id, ok := n.Attrib("id"); ok {
				byID[id] = s
				for _, pe := range []string{"::before", "::after"} {
					byID[id+pe] = c.Style(selector.HTML(n), Options{PseudoElement: pe, Parent: s, Context: &selector.Context{HTML: true}})
				}
			}
		}
		for id, props := range exp {
			s := byID[id]
			if s == nil {
				t.Errorf("%s: no element %s", tc.name, id)
				continue
			}
			for p, w := range props {
				got := normalize(s.Value(p))
				w = strings.TrimSpace(wsRun.ReplaceAllString(w, " "))
				key := tc.name + "/" + id + "/" + p
				if got == w {
					pass++
					if _, ok := knownDiffs[key]; ok {
						t.Errorf("%s: now matches Chrome; remove it from knownDiffs", key)
					}
					continue
				}
				if _, ok := knownDiffs[key]; ok {
					continue
				}
				fail++
				t.Errorf("%s: got %q, Chrome %q", key, got, w)
			}
		}
	}
	t.Logf("pass %d, fail %d, known %d", pass, fail, len(knownDiffs))
}
