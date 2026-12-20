package fts

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"math"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

func terms(s string) []string {
	var out []string
	DefaultTokenizer(s, func(t Token) {
		if s[t.Start:t.End] == "" {
			panic("empty token")
		}
		out = append(out, t.Term)
	})
	return out
}

func TestTokenizer(t *testing.T) {
	cases := map[string]string{
		"Hello, World!":       "hello world",
		"don't snake_case":    "don t snake case",
		"Café crème NAÏVE":    "cafe creme naive",
		"Straße ΣΊΣΥΦΟΣ":      "strasse σισυφοσ",
		"ﬁne Ｆｕｌｌ":            "fine full",
		"東京タワー 서울":            "東 京 タ ワ ー 서 울",
		"v1.2.3 3.14 x86_64":  "v1 2 3 3 14 x86 64",
		"emoji 🎉 & symbols ±": "emoji symbols",
		"Ångström":            "angstrom",
		"Москва́ й":           "москва и",
		"हिन्दी":              "हिन्दी",
		"":                    "",
		"   \t\n":             "",
		"\xff\xfeok":          "ok",
		"a\u0301":             "a",
	}
	for in, want := range cases {
		if got := strings.Join(terms(in), " "); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
	var accent []string
	AccentTokenizer("Café", func(t Token) { accent = append(accent, t.Term) })
	if !reflect.DeepEqual(accent, []string{"café"}) {
		t.Errorf("AccentTokenizer: %q", accent)
	}
	// Offsets point at the original text.
	var spans []string
	text := "Ｆｕｌｌ-width, Café"
	DefaultTokenizer(text, func(tk Token) { spans = append(spans, text[tk.Start:tk.End]) })
	if !reflect.DeepEqual(spans, []string{"Ｆｕｌｌ", "width", "Café"}) {
		t.Errorf("spans %q", spans)
	}
}

func TestParseQuery(t *testing.T) {
	cases := map[string]string{
		"apple pie":           `"apple" "pie"`,
		"apple OR pear":       `"apple" OR "pear"`,
		`"apple pie"`:         `"apple pie"`,
		"-pie apple":          `-"pie" "apple"`,
		"NOT pie":             `-"pie"`,
		"(apple OR pear) pie": `("apple" OR "pear") "pie"`,
		"app* aple~ aple~2":   `"app"* "aple"~1 "aple"~2`,
		`"apple pi"*`:         `"apple pi"*`,
		"title:apple":         `title:"apple"`,
		`title:"apple pie"`:   `title:"apple pie"`,
		"a AND b":             `"a" "b"`,
		"-(a b)":              `-("a" "b")`,
		`"unclosed phrase`:    `"unclosed phrase"`,
		"((a":                 `"a"`,
		"a ) b":               `"a" "b"`,
		"OR":                  ``,
		"a OR":                `"a"`,
		"- a":                 `"-" "a"`,
		"10:30":               `10:"30"`,
		"x-ray":               `"x-ray"`,
		"":                    ``,
	}
	for in, want := range cases {
		if got := ParseQuery(in).String(); got != want {
			t.Errorf("%q: got %s, want %s", in, got, want)
		}
	}
	if got := ParseQuery("apple pi").PrefixLast("apple pi").String(); got != `"apple" "pi"*` {
		t.Errorf("PrefixLast: %s", got)
	}
	if got := ParseQuery("apple pi ").PrefixLast("apple pi ").String(); got != `"apple" "pi"` {
		t.Errorf("PrefixLast after space: %s", got)
	}
}

func notes() *Index {
	ix := New(nil)
	ix.Add("1", Field{"title", "Apple pie"}, Field{"body", "Bake the apple pie for an hour. Serve warm."})
	ix.Add("2", Field{"title", "Pear tart"}, Field{"body", "A tart with pears, not apples."})
	ix.Add("3", Field{"title", "Shopping"}, Field{"body", "apples, pears, flour, butter; pie dish"})
	ix.Add("4", Field{"title", "Café notes"}, Field{"body", "Meet at the café at 10:30. Don't be late."})
	return ix
}

func ids(hits []Hit) string {
	var s []string
	for _, h := range hits {
		s = append(s, h.ID)
	}
	return strings.Join(s, ",")
}

func TestSearch(t *testing.T) {
	ix := notes()
	cases := map[string]string{
		"apple":               "1",
		"apple*":              "1,2,3",
		"pie":                 "1,3",
		`"apple pie"`:         "1",
		`"pie apple"`:         "",
		"pear OR pie":         "1,2,3",
		"pie -shopping":       "1",
		"-pie":                "2,4",
		"title:pie":           "1",
		"title:apples":        "",
		"body:apples":         "2,3",
		"cafe":                "4",
		"CAFÉ":                "4",
		"don't":               "4",
		"10:30":               "4",
		"aple~":               "1",
		"apels~2":             "1,2,3",
		"tart pear*":          "2",
		"(pie OR tart) pears": "2,3",
		"nosuchword":          "",
		"!!!":                 "",
		"":                    "",
		"nosuchfield:cafe":    "",
	}
	for q, want := range cases {
		got := ids(ix.Search(ParseQuery(q), nil))
		// Order is by score; compare as sets.
		if sorted(got) != want {
			t.Errorf("%q: got %s, want %s", q, got, want)
		}
		if n := ix.Count(ParseQuery(q)); n != len(strings.Split(want, ",")) && !(want == "" && n == 0) {
			t.Errorf("%q: Count %d", q, n)
		}
	}
	// Title weight puts the title match first.
	hits := ix.Search(ParseQuery("pie"), &SearchOptions{Weights: map[string]float64{"title": 5}})
	if ids(hits) != "1,3" {
		t.Errorf("weighted: %v", hits)
	}
	if h := ix.Search(ParseQuery("apple*"), &SearchOptions{Offset: 1, Limit: 1}); len(h) != 1 {
		t.Errorf("paging: %v", h)
	}
	// Replace and remove.
	ix.Add("1", Field{"title", "Plum cake"})
	if got := ids(ix.Search(ParseQuery("apple"), nil)); got != "" {
		t.Errorf("after replace: %s", got)
	}
	if !ix.Remove("2") || ix.Remove("2") || ix.Len() != 3 || ix.Has("2") {
		t.Errorf("Remove")
	}
	if got := sorted(ids(ix.Search(ParseQuery("pears OR plum"), nil))); got != "1,3" {
		t.Errorf("after remove: %s", got)
	}
}

func sorted(s string) string {
	if s == "" {
		return s
	}
	p := strings.Split(s, ",")
	for i := range p {
		for j := i + 1; j < len(p); j++ {
			if p[j] < p[i] {
				p[i], p[j] = p[j], p[i]
			}
		}
	}
	return strings.Join(p, ",")
}

// TestFTS5 compares scores with SQLite FTS5's bm25() (unicode61 tokenizer
// with remove_diacritics 2) on a generated corpus; testdata/gen_fts5.py
// makes the data.
func TestFTS5(t *testing.T) {
	b, err := os.ReadFile("testdata/fts5.json")
	if err != nil {
		t.Fatal(err)
	}
	var data struct {
		Docs    []struct{ ID, Title, Body string }
		Queries []struct {
			Query   string
			Weights map[string]float64
			Hits    map[string]float64
		}
	}
	if err := json.Unmarshal(b, &data); err != nil {
		t.Fatal(err)
	}
	ix := New(nil)
	for _, d := range data.Docs {
		ix.Add(d.ID, Field{"title", d.Title}, Field{"body", d.Body})
	}
	// Removing and re-adding documents must not change anything.
	for _, d := range data.Docs[:40] {
		ix.Remove(d.ID)
	}
	for _, d := range data.Docs[:40] {
		ix.Add(d.ID, Field{"title", d.Title}, Field{"body", d.Body})
	}
	check := func(ix *Index, label string) {
		for _, q := range data.Queries {
			hits := ix.Search(ParseQuery(q.Query), &SearchOptions{Weights: q.Weights})
			if len(hits) != len(q.Hits) {
				t.Errorf("%s %q: %d hits, want %d", label, q.Query, len(hits), len(q.Hits))
				continue
			}
			for _, h := range hits {
				want, ok := q.Hits[h.ID]
				if !ok || math.Abs(h.Score-want) > 1e-9*math.Max(1, math.Abs(want)) {
					t.Errorf("%s %q: %s scored %v, want %v (present %v)", label, q.Query, h.ID, h.Score, want, ok)
					break
				}
			}
		}
	}
	check(ix, "built")
	var buf bytes.Buffer
	if _, err := ix.WriteTo(&buf); err != nil {
		t.Fatal(err)
	}
	ix2 := New(nil)
	if _, err := ix2.ReadFrom(bytes.NewReader(buf.Bytes())); err != nil {
		t.Fatal(err)
	}
	check(ix2, "loaded")
	t.Logf("%d documents, saved in %d bytes", ix2.Len(), buf.Len())
}

func TestHighlightSnippet(t *testing.T) {
	ix := notes()
	text := "Bake the apple pie for an hour. Serve warm with apple sauce."
	q := ParseQuery(`"apple pie" OR warm* -sauce`)
	spans := ix.Highlight(q, "body", text)
	var got []string
	for _, s := range spans {
		got = append(got, text[s.Start:s.End])
	}
	if strings.Join(got, "|") != "apple pie|warm" {
		t.Errorf("Highlight: %q", got)
	}
	if s := ix.Highlight(ParseQuery("title:apple"), "body", text); s != nil {
		t.Errorf("field-restricted highlight in another field: %v", s)
	}
	long := strings.Repeat("filler words here. ", 20) + "the apple pie\nrecipe" + strings.Repeat(" more filler text", 20)
	spans = ix.Highlight(ParseQuery("apple pie"), "body", long)
	snip, sspans := Snippet(long, spans, 60)
	if !strings.HasPrefix(snip, "…") || !strings.HasSuffix(snip, "…") || len(snip) > 60+2*len("…") || strings.Contains(snip, "\n") {
		t.Errorf("Snippet %q", snip)
	}
	var marked []string
	for _, s := range sspans {
		marked = append(marked, snip[s.Start:s.End])
	}
	if strings.Join(marked, "|") != "apple|pie" {
		t.Errorf("snippet spans %q in %q", marked, snip)
	}
	if s, sp := Snippet("short", nil, 60); s != "short" || sp != nil {
		t.Errorf("short snippet %q %v", s, sp)
	}
}

func TestReadFromErrors(t *testing.T) {
	ix := notes()
	var buf bytes.Buffer
	ix.WriteTo(&buf)
	good := buf.Bytes()
	for i := 0; i < len(good); i += 7 {
		bad := bytes.Clone(good)
		bad[i] ^= 0x41
		if _, err := New(nil).ReadFrom(bytes.NewReader(bad)); err == nil {
			t.Errorf("corruption at %d not detected", i)
		}
	}
	if _, err := New(nil).ReadFrom(bytes.NewReader(good[:len(good)-1])); err == nil {
		t.Error("truncation not detected")
	}
}

func FuzzQuery(f *testing.F) {
	for _, s := range []string{"a b", `"a b"* -c`, "(a OR (b c)) d~2", "title:x y:\"z\"", "-(-a)", "東京 don't"} {
		f.Add(s)
	}
	ix := notes()
	f.Fuzz(func(t *testing.T, s string) {
		q := ParseQuery(s)
		ix.Search(q, nil)
		ix.Search(q.PrefixLast(s), &SearchOptions{Limit: 2})
		text := "Bake the apple pie " + s
		for _, sp := range ix.Highlight(q, "body", text) {
			if sp.Start < 0 || sp.End > len(text) || sp.Start >= sp.End {
				t.Fatalf("bad span %v", sp)
			}
		}
		ParseQuery(q.String())
	})
}

func FuzzReadFrom(f *testing.F) {
	var buf bytes.Buffer
	notes().WriteTo(&buf)
	f.Add(buf.Bytes()[:buf.Len()-4])
	f.Fuzz(func(t *testing.T, b []byte) {
		// Append a valid checksum so the fuzzer reaches the decoder.
		b = binary.LittleEndian.AppendUint32(bytes.Clone(b), crc32.ChecksumIEEE(b))
		ix := New(nil)
		if _, err := ix.ReadFrom(bytes.NewReader(b)); err != nil {
			return
		}
		ix.Search(ParseQuery("apple* OR \"apple pie\" OR aple~"), nil)
		ix.Add("new", Field{"body", "apple"})
	})
}

// A very long fuzzy word (a paste into a search box) must not be
// converted once per indexed term.
func TestLongFuzzyWord(t *testing.T) {
	ix := New(nil)
	for i := 0; i < 20000; i++ {
		ix.Add(strconv.Itoa(i), Field{Name: "body", Text: "w" + strconv.Itoa(i)})
	}
	q := ParseQuery(strings.Repeat("x", 200000) + "~")
	start := time.Now()
	if hits := ix.Search(q, nil); len(hits) != 0 {
		t.Fatalf("%d hits", len(hits))
	}
	if d := time.Since(start); d > testutil.Scale(2*time.Second) {
		t.Fatalf("took %v", d)
	}
	if hits := ix.Search(ParseQuery("w1234~"), &SearchOptions{Limit: 100}); len(hits) < 10 {
		t.Fatalf("fuzzy search found %d", len(hits))
	}
}

// TestRepeatedQueryWords checks that a query repeating a word is
// evaluated quickly (each distinct word once) and that repeats still
// count in the score, as FTS5 counts each phrase of the query.
func TestRepeatedQueryWords(t *testing.T) {
	ix := New(nil)
	for i := 0; i < 2000; i++ {
		text := "common filler"
		if i%10 == 0 {
			text += " rare"
		}
		ix.Add(strconv.Itoa(i), Field{"body", text})
	}
	one := ix.Search(ParseQuery("common"), nil)
	many := ix.Search(ParseQuery(strings.Repeat("common ", 500)), nil)
	if len(one) != len(many) || len(many) != 2000 {
		t.Fatalf("hits: one %d, many %d", len(one), len(many))
	}
	if ix.Count(ParseQuery(strings.Repeat("common ", 500))) != 2000 {
		t.Error("Count differs")
	}
	// Two occurrences score twice one (same idf, same frequency).
	s1 := ix.Search(ParseQuery("rare"), nil)[0].Score
	s2 := ix.Search(ParseQuery("rare rare"), nil)[0].Score
	if math.Abs(s2-2*s1) > 1e-9 {
		t.Errorf("score of repeated word %v, want %v", s2, 2*s1)
	}
	start := time.Now()
	for i := 0; i < 20; i++ {
		ix.Search(ParseQuery(strings.Repeat("common rare~ ", 250)), nil)
	}
	if el := time.Since(start); el > testutil.Scale(5*time.Second) {
		t.Errorf("repeated words took %v", el)
	}
}
