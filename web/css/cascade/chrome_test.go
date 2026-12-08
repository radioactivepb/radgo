package cascade

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/net/dataurl"
	"git.radon.win/radon/radlib-go/web/css"
	"git.radon.win/radon/radlib-go/web/css/selector"
	"git.radon.win/radon/radlib-go/web/html"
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

// chromeCompute approximates the computed values Chrome reports for the
// properties the tests read, for values written in px.
func chromeCompute(s *Style, name string, v []css.Value) []css.Value {
	isColor := name == "color" || strings.HasSuffix(name, "-color")
	if r := s.Cascade().Registered(name); r != nil && r.Syntax == "<color>" {
		isColor = true
	}
	switch {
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
