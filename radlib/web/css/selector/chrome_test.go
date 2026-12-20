package selector

import (
	"compress/gzip"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/v2/web/html"
)

// chromeResult is one row of testdata/chrome.json.gz (see chrome.sh).
type chromeResult struct {
	S   string  `json:"s"`
	Err bool    `json:"err"`
	M   []int   `json:"m"`
	T   *string `json:"t"`
}

// knownChromeDiff lists selectors where this package follows the spec
// and Chrome 158 does not.
var knownChromeDiff = map[string]string{
	`:lang("*-CH")`: "Selectors 4 allows string ranges with wildcards; Chrome rejects them",
}

// chromeDiff recognizes whole classes of known differences.
func chromeDiff(sel string) (string, bool) {
	switch {
	case strings.Contains(sel, " s]") || strings.Contains(sel, " S]"):
		return "Chrome lacks the s attribute flag", true
	case strings.HasPrefix(sel, ":lang(") && strings.Contains(sel, ","):
		return "Chrome lacks :lang() lists", true
	case sel == "lineargradient" || sel == "svg lineargradient" || sel == "[gradientunits]":
		return "Chrome matches SVG element and attribute names case-insensitively in HTML documents; the HTML Standard says only HTML elements", true
	}
	return "", false
}

func loadChrome(t *testing.T) map[string][]chromeResult {
	f, err := os.Open("testdata/chrome.json.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string][]chromeResult
	if err := json.NewDecoder(z).Decode(&m); err != nil {
		t.Fatal(err)
	}
	return m
}

// TestChrome compares parsing, querySelectorAll results and selectorText
// serialization with headless Chrome on WPT's selector test document and
// local fixtures.
func TestChrome(t *testing.T) {
	for fixture, rows := range loadChrome(t) {
		src, err := os.ReadFile("testdata/" + fixture)
		if err != nil {
			t.Fatal(err)
		}
		doc := html.ParseString(string(src))
		var all []*html.Node
		doc.Descendants(func(n *html.Node) bool {
			if n.Type == html.ElementNode {
				all = append(all, n)
			}
			return true
		})
		index := map[*html.Node]int{}
		for i, n := range all {
			index[n] = i
		}
		bad := 0
		for _, r := range rows {
			why, ok := knownChromeDiff[r.S]
			if !ok {
				why, ok = chromeDiff(r.S)
			}
			if ok {
				t.Logf("%s: skip %q: %s", fixture, r.S, why)
				continue
			}
			l, err := Parse(r.S, nil)
			if (err != nil) != r.Err {
				t.Errorf("%s: Parse(%q) error %v, Chrome error %v", fixture, r.S, err, r.Err)
				bad++
				continue
			}
			if err != nil {
				continue
			}
			ctx := HTMLContext(doc)
			var got []int
			for _, n := range all {
				if l.Match(HTML(n), ctx) {
					got = append(got, index[n])
				}
			}
			want := r.M
			if !slices.Equal(got, want) && !(len(got) == 0 && len(want) == 0) {
				t.Errorf("%s: %q matches %v, Chrome %v", fixture, r.S, got, want)
				bad++
			}
			// Chrome lowercases type selectors and attribute names in HTML
			// documents; CSSOM keeps them as written.
			if r.T != nil && l.String() != *r.T && lowerOutsideStrings(l.String()) != *r.T {
				t.Errorf("%s: %q serializes as %q, Chrome %q", fixture, r.S, l.String(), *r.T)
				bad++
			}
			if bad > 40 {
				t.Fatal("too many failures")
			}
		}
	}
}

// lowerOutsideStrings ASCII-lowercases s except inside "strings".
func lowerOutsideStrings(s string) string {
	b := []byte(s)
	in := false
	for i := 0; i < len(b); i++ {
		switch c := b[i]; {
		case c == '\\':
			i++
		case c == '"':
			in = !in
		case !in && 'A' <= c && c <= 'Z':
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}
