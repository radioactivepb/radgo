package feed

import (
	"testing"
	"time"
)

// The cases below are faults found by comparing with Python feedparser
// 6.0.14 and its test documents, gofeed's and feed-rs's saved feeds, and
// their date tables.

func parseString(t *testing.T, doc string) *Feed {
	t.Helper()
	f, err := Parse([]byte(doc), nil)
	if err != nil {
		t.Fatalf("%q: %v", doc, err)
	}
	return f
}

func TestRSSDefaultNamespace(t *testing.T) {
	f := parseString(t, `<rss version="2.0" xmlns="http://backend.userland.com/rss2">
<channel><title>T</title><item><title>one</title><link>http://e/1</link></item></channel></rss>`)
	if f.Title != "T" || len(f.Items) != 1 || f.Items[0].Title != "one" || f.Items[0].Link != "http://e/1" {
		t.Errorf("%+v", f)
	}
}

// A known namespace as the default one is not dropped: atom:link must not
// turn into RSS's link.
func TestRSSAtomDefaultNamespace(t *testing.T) {
	f := parseString(t, `<rss xmlns="http://www.w3.org/2005/Atom" xmlns:r="x"><channel>
<link rel="self" href="http://e/feed"/></channel></rss>`)
	if f.FeedURL != "" && f.Link == f.FeedURL {
		t.Errorf("%+v", f)
	}
}

func TestRSSWithoutChannel(t *testing.T) {
	f := parseString(t, `<rss><item><title>one</title></item></rss>`)
	if len(f.Items) != 1 || f.Items[0].Title != "one" {
		t.Errorf("%+v", f.Items)
	}
}

func TestPersonForms(t *testing.T) {
	for in, want := range map[string]Person{
		"j@e.com (Joe Bloggs)":        {Name: "Joe Bloggs", Email: "j@e.com"},
		"Joe Bloggs (j@e.com)":        {Name: "Joe Bloggs", Email: "j@e.com"},
		"Joe Bloggs (mailto:j@e.com)": {Name: "Joe Bloggs", Email: "j@e.com"},
		"Joe Bloggs <j@e.com>":        {Name: "Joe Bloggs", Email: "j@e.com"},
		"mailto:j@e.com":              {Email: "j@e.com"},
		"Joe (the) Bloggs":            {Name: "Joe (the) Bloggs"},
		"Joe (@joe)":                  {Name: "Joe (@joe)"},
	} {
		if got := parsePerson(in); got != want {
			t.Errorf("%q: got %+v, want %+v", in, got, want)
		}
	}
	f := parseString(t, `<rss xmlns:dc="http://purl.org/dc/elements/1.1/"><channel><author>Ann (a@e.com)</author>
<item><dc:creator>Bo (b@e.com)</dc:creator></item><item><dc:author>Cy</dc:author></item></channel></rss>`)
	if len(f.Authors) != 1 || f.Authors[0].Email != "a@e.com" {
		t.Errorf("channel %+v", f.Authors)
	}
	if a := f.Items[0].Authors; len(a) != 1 || a[0] != (Person{Name: "Bo", Email: "b@e.com"}) {
		t.Errorf("dc:creator %+v", a)
	}
	if a := f.Items[1].Authors; len(a) != 1 || a[0].Name != "Cy" {
		t.Errorf("dc:author %+v", a)
	}
}

func TestDublinCoreFallbacks(t *testing.T) {
	f := parseString(t, `<rss xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:dcterms="http://purl.org/dc/terms/"
 xmlns:x="http://www.w3.org/1999/xhtml" xml:lang="en"><channel><dc:title>T</dc:title><dc:description>D</dc:description>
<dcterms:modified>2004-01-02T00:00:00Z</dcterms:modified>
<item><dc:title>one</dc:title><dc:description>body</dc:description><dcterms:issued>2004-01-01T10:00:00Z</dcterms:issued>
<dcterms:modified>2004-01-03T00:00:00Z</dcterms:modified><x:body><x:p>full</x:p></x:body></item></channel></rss>`)
	if f.Title != "T" || f.Description != "D" || f.Language != "en" || f.Updated.Day() != 2 {
		t.Errorf("feed %q %q %q %v", f.Title, f.Description, f.Language, f.Updated)
	}
	it := f.Items[0]
	if it.Title != "one" || it.Summary != "body" || it.Published.Hour() != 10 || it.Updated.Day() != 3 || it.Content != "<p>full</p>" {
		t.Errorf("item %+v", it)
	}

	rdf := parseString(t, `<rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#" xmlns="http://purl.org/rss/1.0/" xml:lang="de">
<channel><title>T</title></channel></rdf:RDF>`)
	if rdf.Language != "de" {
		t.Errorf("RDF language %q", rdf.Language)
	}
}

func TestChannelAtomUpdatedAndSubtitle(t *testing.T) {
	f := parseString(t, `<rss xmlns:atom="http://www.w3.org/2005/Atom" xmlns:dc="http://purl.org/dc/elements/1.1/"
 xmlns:itunes="http://www.itunes.com/dtds/podcast-1.0.dtd"><channel><itunes:subtitle>sub</itunes:subtitle>
<dc:date>2026-10-01T00:00:00Z</dc:date><atom:updated>2026-10-20T00:00:00Z</atom:updated></channel></rss>`)
	if f.Updated.Day() != 20 || f.Description != "sub" {
		t.Errorf("%v %q", f.Updated, f.Description)
	}
}

func TestAtomCategoryWithoutTerm(t *testing.T) {
	f := parseString(t, `<feed xmlns="http://www.w3.org/2005/Atom"><entry><category>news</category></entry></feed>`)
	if c := f.Items[0].Categories; len(c) != 1 || c[0] != "news" {
		t.Errorf("%q", c)
	}
}

func TestParseDateForms(t *testing.T) {
	for in, want := range map[string]string{
		"Mon, 02 Aug 50 12:00:00 -0000":       "1950-08-02T12:00:00Z", // RFC 5322 4.3
		"02 Aug 49 12:00 GMT":                 "2049-08-02T12:00:00Z",
		"Mon, 26 January 2004 16:31:00 ET":    "2004-01-26T21:31:00Z",
		"Mon, 26 January 2004 16:31:00 PT":    "2004-01-27T00:31:00Z",
		"Wed, 19 Aug 2009 18:28:00 Etc/GMT":   "2009-08-19T18:28:00Z",
		"Mon, 02 Jan 2006 15:04:05 -0700 UTC": "2006-01-02T22:04:05Z",
		"Mon Jan 2 15:04:05 MST 2006":         "2006-01-02T22:04:05Z",
		"Mon Jan 02 15:04:05 -0700 2006":      "2006-01-02T22:04:05Z",
		"January 2, 2006, 3:04 p.m.":          "2006-01-02T15:04:00Z",
		"Sat, Dec 16 2023 02:02:33 PM":        "2023-12-16T14:02:33Z",
		"Tues, Sept 15, 2006 12:00 AM":        "2006-09-15T00:00:00Z",
		"02.01.2006 15:04:05":                 "2006-01-02T15:04:05Z",
		"2003-12":                             "2003-12-01T00:00:00Z",
		"2003":                                "2003-01-01T00:00:00Z",
	} {
		got, ok := ParseDate(in)
		if !ok || got.UTC().Format(time.RFC3339) != want {
			t.Errorf("%q: got %v %v, want %s", in, got.UTC(), ok, want)
		}
	}
	for _, in := range []string{"02/01/2006", "200", "99999999"} {
		if got, ok := ParseDate(in); ok {
			t.Errorf("%q accepted as %v", in, got)
		}
	}
}

// An empty content:encoded is no content: it neither wipes xhtml:body nor
// hides a later content:encoded.
func TestEmptyContentEncoded(t *testing.T) {
	const empty = `<content:encoded></content:encoded>`
	const blank = `<content:encoded><![CDATA[  ]]></content:encoded>`
	const body = `<body xmlns="http://www.w3.org/1999/xhtml"><p>body</p></body>`
	const full = `<content:encoded>full</content:encoded>`
	for _, tc := range []struct{ item, want string }{
		{body + empty, "<p>body</p>"},
		{empty + body, "<p>body</p>"},
		{body + blank, "<p>body</p>"},
		{empty + full, "full"},
		{full + empty, "full"},
		{body + full, "full"},
		{full + body, "full"},
	} {
		doc := `<rss version="2.0" xmlns:content="http://purl.org/rss/1.0/modules/content/"><channel><item>` +
			tc.item + `</item></channel></rss>`
		f, err := Parse([]byte(doc), nil)
		if err != nil || len(f.Items) != 1 {
			t.Fatalf("%s: %v", tc.item, err)
		}
		if got := f.Items[0].Content; got != tc.want {
			t.Errorf("%s: content %q, want %q", tc.item, got, tc.want)
		}
	}
}
