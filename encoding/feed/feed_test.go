package feed

import (
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

func feedTestParseFile(t *testing.T, name string, opts *Options) *Feed {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	f, err := Parse(b, opts)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return f
}

func feedTestEq[T any](t *testing.T, what string, got, want T) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s = %#v, want %#v", what, got, want)
	}
}

func feedTestDate(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestFeedPodcastRSS(t *testing.T) {
	f := feedTestParseFile(t, "podcast.xml", nil)
	feedTestEq(t, "Format", f.Format, FormatRSS)
	feedTestEq(t, "Version", f.Version, "2.0")
	feedTestEq(t, "Title", f.Title, "Example & Friends")
	feedTestEq(t, "Description", f.Description, "A show about examples.")
	feedTestEq(t, "FeedURL", f.FeedURL, "https://podcast.example.com/feed.xml")
	feedTestEq(t, "Language", f.Language, "en-us")
	feedTestEq(t, "Updated", f.Updated.Equal(feedTestDate("2026-12-18T09:30:00Z")), true)
	feedTestEq(t, "Image", f.Image, &Image{URL: "https://cdn.example.com/cover.jpg"})
	feedTestEq(t, "Authors", f.Authors, []Person{{Name: "Jane Host"}})
	feedTestEq(t, "Podcast", f.Podcast, &Podcast{
		Author: "Jane Host",
		Owner:  Person{Name: "Jane Host", Email: "jane@example.com"},
		Categories: []Category{{Name: "Technology"},
			{Name: "Society & Culture", Sub: []string{"Documentary"}}},
		Type:      "serial",
		GUID:      "917393e3-1b1e-5cef-ace4-edaa54e1f810",
		Locked:    true,
		LockOwner: "jane@example.com",
		Funding:   []Funding{{URL: "https://example.com/donate", Text: "Support the show!"}},
	})
	if len(f.Items) != 2 {
		t.Fatalf("%d items", len(f.Items))
	}
	it := f.Items[0]
	feedTestEq(t, "ID", it.ID, "ep-2")
	// No BaseURL: relative links resolve against the self link.
	feedTestEq(t, "Link", it.Link, "https://podcast.example.com/episodes/2")
	feedTestEq(t, "Base", it.Base, "https://podcast.example.com/episodes/2")
	feedTestEq(t, "Summary", it.Summary, `<p>We dive <a href="/notes/2">deep</a>.</p>`)
	feedTestEq(t, "Content", it.Content, `<p>Full show notes.</p>`)
	feedTestEq(t, "Published", it.Published.Equal(feedTestDate("2026-12-15T17:00:00Z")), true)
	feedTestEq(t, "Duration", it.Duration, time.Hour+2*time.Minute+3*time.Second)
	feedTestEq(t, "Image", it.Image, &Image{URL: "https://cdn.example.com/ep2.jpg"})
	feedTestEq(t, "Enclosures", it.Enclosures, []Enclosure{{URL: "https://cdn.example.com/ep2.mp3", Type: "audio/mpeg", Length: 34216300}})
	feedTestEq(t, "Podcast", it.Podcast, &Episode{
		Season: 1, Number: 2, Type: "full", Explicit: true,
		Chapters: []Chapters{{URL: "https://cdn.example.com/ep2.json", Type: "application/json+chapters"}},
		Transcripts: []Transcript{
			{URL: "https://cdn.example.com/ep2.vtt", Type: "text/vtt", Language: "en", Rel: "captions"},
			{URL: "https://cdn.example.com/ep2.html", Type: "text/html"},
		},
	})
	it = f.Items[1]
	feedTestEq(t, "guid as link", it.Link, "https://podcast.example.com/trailer")
	feedTestEq(t, "Published", it.Published.Equal(feedTestDate("2026-11-01T13:00:00Z")), true)
	feedTestEq(t, "Authors", it.Authors, []Person{{Name: "Jane Host", Email: "jane@example.com"}})
	feedTestEq(t, "Enclosure", it.Enclosures[0].URL, "https://podcast.example.com/trailer.mp3")
	feedTestEq(t, "Duration", it.Duration, 95*time.Second)
	feedTestEq(t, "Type", it.Podcast.Type, "trailer")

	// BaseURL takes precedence over the self link.
	f = feedTestParseFile(t, "podcast.xml", &Options{BaseURL: "https://mirror.example.net/p/feed"})
	feedTestEq(t, "Link with BaseURL", f.Items[0].Link, "https://mirror.example.net/p/episodes/2")
}

func TestFeedAtom(t *testing.T) {
	f := feedTestParseFile(t, "atom.xml", nil)
	feedTestEq(t, "Format", f.Format, FormatAtom)
	feedTestEq(t, "Title", f.Title, "Example Blog")
	feedTestEq(t, "Description", f.Description, "Notes and things")
	feedTestEq(t, "ID", f.ID, "urn:uuid:60a76c80-d399-11d9-b93C-0003939e0af6")
	feedTestEq(t, "Link", f.Link, "https://blog.example.org/")
	feedTestEq(t, "FeedURL", f.FeedURL, "https://blog.example.org/atom.xml")
	feedTestEq(t, "NextURL", f.NextURL, "https://blog.example.org/atom.xml?page=2")
	feedTestEq(t, "Language", f.Language, "en")
	feedTestEq(t, "Icon", f.Icon, "https://blog.example.org/favicon.ico")
	feedTestEq(t, "Image", f.Image, &Image{URL: "https://blog.example.org/logo.png"})
	feedTestEq(t, "Copyright", f.Copyright, "CC BY 4.0")
	feedTestEq(t, "Generator", f.Generator, "Gen")
	feedTestEq(t, "Categories", f.Categories, []string{"Go"})
	feedTestEq(t, "Authors", f.Authors, []Person{{Name: "Ann Writer", Email: "ann@example.org", URL: "https://blog.example.org/about"}})
	feedTestEq(t, "Podcast", f.Podcast, (*Podcast)(nil))
	it := f.Items[0]
	feedTestEq(t, "Link", it.Link, "https://blog.example.org/posts/robots")
	feedTestEq(t, "Enclosures", it.Enclosures, []Enclosure{{URL: "https://blog.example.org/media/robots.mp4", Type: "video/mp4", Length: 1234, Title: "Video"}})
	feedTestEq(t, "Summary", it.Summary, "Some text &amp; more.")
	feedTestEq(t, "Content", it.Content, `<p>Hello <img src="robot.png" alt="r"><br>world &amp; <a href="x">co</a>.</p>`)
	feedTestEq(t, "Base", it.Base, "https://blog.example.org/posts/")
	feedTestEq(t, "Published", it.Published.Equal(feedTestDate("2026-12-16T09:00:00Z")), true)
	feedTestEq(t, "Updated", it.Updated.Equal(feedTestDate("2026-12-17T13:00:00.5Z")), true)
	feedTestEq(t, "inherited Authors", it.Authors, f.Authors)
	feedTestEq(t, "Categories", it.Categories, []string{"robots"})
	it = f.Items[1]
	feedTestEq(t, "Link", it.Link, "https://elsewhere.example.net/2")
	feedTestEq(t, "Content", it.Content, "<p>Escaped <b>HTML</b></p>")
	feedTestEq(t, "Authors", it.Authors, []Person{{Name: "Guest"}})
	feedTestEq(t, "Published", it.Published.IsZero(), true)
}

func TestFeedYouTube(t *testing.T) {
	f := feedTestParseFile(t, "youtube.xml", nil)
	it := f.Items[0]
	feedTestEq(t, "Image", it.Image, &Image{URL: "https://i.ytimg.com/vi/vid1/hqdefault.jpg", Width: 480, Height: 360})
	feedTestEq(t, "Summary", it.Summary, "Line one &amp; two\nLine three")
	feedTestEq(t, "Enclosures", len(it.Enclosures), 1)
	feedTestEq(t, "Podcast", it.Podcast, (*Episode)(nil))
}

func TestFeedRDF(t *testing.T) {
	f := feedTestParseFile(t, "rss1.rdf", nil)
	feedTestEq(t, "Format", f.Format, FormatRDF)
	feedTestEq(t, "Version", f.Version, "1.0")
	feedTestEq(t, "Title", f.Title, "XML.com")
	feedTestEq(t, "Image", f.Image, &Image{URL: "http://xml.com/universal/images/xml_tiny.gif", Title: "XML.com", Link: "http://www.xml.com"})
	feedTestEq(t, "Authors", f.Authors, []Person{{Name: "Edd Dumbill"}})
	it := f.Items[0]
	feedTestEq(t, "ID", it.ID, "http://xml.com/pub/2000/08/09/xslt/xslt.html")
	feedTestEq(t, "Published", it.Published.Equal(feedTestDate("2000-08-09T16:00:00Z")), true)
	feedTestEq(t, "Categories", it.Categories, []string{"XSLT"})
}

func TestFeedJSON(t *testing.T) {
	f := feedTestParseFile(t, "feed.json", nil)
	feedTestEq(t, "Format", f.Format, FormatJSON)
	feedTestEq(t, "Version", f.Version, "1.1")
	feedTestEq(t, "NextURL", f.NextURL, "https://json.example.com/feed.json?page=2")
	feedTestEq(t, "Image", f.Image, &Image{URL: "https://json.example.com/icon-512.png"})
	feedTestEq(t, "Icon", f.Icon, "https://json.example.com/favicon-64.png")
	feedTestEq(t, "Authors", f.Authors, []Person{{Name: "Jo", URL: "mailto:jo@example.com", Email: "jo@example.com"}})
	it := f.Items[0]
	feedTestEq(t, "ID", it.ID, "2")
	feedTestEq(t, "Title", it.Title, "Second <post>")
	feedTestEq(t, "Content", it.Content, "Plain &amp; simple.")
	feedTestEq(t, "Link", it.Link, "https://json.example.com/posts/2")
	feedTestEq(t, "Enclosures", it.Enclosures, []Enclosure{{URL: "https://json.example.com/ep2.m4a", Type: "audio/x-m4a", Length: 89970236, Duration: 6629500 * time.Millisecond}})
	feedTestEq(t, "Duration", it.Duration, 6629500*time.Millisecond)
	feedTestEq(t, "Categories", it.Categories, []string{"a", "b"})
	feedTestEq(t, "Authors", it.Authors, f.Authors)
	it = f.Items[1]
	feedTestEq(t, "Link", it.Link, "https://other.example.net/")
	feedTestEq(t, "Title", it.Title, "")
	feedTestEq(t, "Authors", it.Authors, []Person{{Name: "Guest"}})

	_, err := Parse([]byte(`{"title":"x"}`), nil)
	feedTestEq(t, "not JSON Feed", errors.Is(err, ErrFormat), true)
	_, err = Parse([]byte(`{"version":"https://jsonfeed.org/version/1",`), nil)
	if err == nil || errors.Is(err, ErrFormat) {
		t.Errorf("truncated JSON: %v", err)
	}
}

func TestFeedEncodings(t *testing.T) {
	latin1 := []byte("<?xml version='1.0' encoding='ISO-8859-1'?><rss><channel><title>Caf\xe9</title></channel></rss>")
	f, err := Parse(latin1, nil)
	if err != nil {
		t.Fatal(err)
	}
	feedTestEq(t, "declared latin1", f.Title, "Café")

	// The HTTP charset overrides the declaration.
	f, _ = Parse([]byte("<?xml version='1.0' encoding='UTF-8'?><rss><channel><title>Caf\xe9</title></channel></rss>"), &Options{Charset: "windows-1252"})
	feedTestEq(t, "HTTP charset", f.Title, "Café")

	// A BOM overrides both.
	utf16 := []byte{0xFF, 0xFE}
	for _, r := range "<?xml version='1.0' encoding='ISO-8859-1'?><rss><channel><title>Ωmega</title></channel></rss>" {
		utf16 = append(utf16, byte(r), byte(r>>8))
	}
	f, err = Parse(utf16, &Options{Charset: "iso-8859-1"})
	if err != nil {
		t.Fatal(err)
	}
	feedTestEq(t, "UTF-16 BOM", f.Title, "Ωmega")

	// Invalid UTF-8 without a declaration becomes U+FFFD; control
	// characters are dropped.
	f, err = Parse([]byte("<rss><channel><title>a\xffb\x01c\x0b</title></channel></rss>"), nil)
	if err != nil {
		t.Fatal(err)
	}
	feedTestEq(t, "invalid UTF-8", f.Title, "a\uFFFDbc")
}

func TestFeedLenient(t *testing.T) {
	doc := `<?xml version="1.0"?>
<!DOCTYPE rss PUBLIC "-//Netscape Communications//DTD RSS 0.91//EN" "http://my.netscape.com/publish/formats/rss-0.91.dtd">
<rss version="0.91"><channel>
<title>Fish &nbsp;&amp; Chips &copy; &bogus; R&D</title>
<item><title>One</title><link>http://a.example/?x=1&y=2</link>
<description>Unescaped <p>markup<br> here</p></description>
<itunes:duration>12:34</itunes:duration>
<pubDate>Wednesday, 02-Dec-26 10:00:00 GMT</pubDate></item>
</channel></rss>
<?php warning ?> trailing garbage <`
	f, err := Parse([]byte(doc), nil)
	if err != nil {
		t.Fatal(err)
	}
	feedTestEq(t, "Version", f.Version, "0.91")
	feedTestEq(t, "Title", f.Title, "Fish & Chips © &bogus; R&D")
	it := f.Items[0]
	feedTestEq(t, "Link", it.Link, "http://a.example/?x=1&y=2")
	feedTestEq(t, "Summary", it.Summary, "Unescaped <p>markup<br> here</p>")
	feedTestEq(t, "undeclared itunes prefix", it.Duration, 12*time.Minute+34*time.Second)
	feedTestEq(t, "Published", it.Published.Equal(feedTestDate("2026-12-02T10:00:00Z")), true)
}

func TestFeedEntities(t *testing.T) {
	// Entity definitions in a DTD, internal or external, are never
	// expanded, so neither "billion laughs" nor XXE can do anything.
	for _, doc := range []string{
		`<?xml version="1.0"?><!DOCTYPE r [<!ENTITY a "aaaaaaaaaa"><!ENTITY b "&a;&a;&a;&a;&a;&a;&a;&a;&a;&a;">]><rss><channel><title>&b;</title></channel></rss>`,
		`<?xml version="1.0"?><!DOCTYPE r [<!ENTITY x SYSTEM "file:///etc/passwd">]><rss><channel><title>&x;</title></channel></rss>`,
	} {
		f, err := Parse([]byte(doc), nil)
		if err != nil {
			t.Fatal(err)
		}
		if f.Title != "&b;" && f.Title != "&x;" {
			t.Errorf("entity expanded: %q", f.Title)
		}
	}
}

func TestFeedLimits(t *testing.T) {
	items := "<rss><channel>" + strings.Repeat("<item><title>x</title></item>", 11) + "</channel></rss>"
	if _, err := Parse([]byte(items), &Options{MaxItems: 10}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("MaxItems: %v", err)
	}
	if _, err := Parse([]byte(items), &Options{MaxItems: 11}); err != nil {
		t.Errorf("MaxItems at limit: %v", err)
	}
	if _, err := Parse([]byte(items), &Options{MaxSize: 100}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("MaxSize: %v", err)
	}
	deep := "<rss>" + strings.Repeat("<a>", 100) + strings.Repeat("</a>", 100) + "</rss>"
	if _, err := Parse([]byte(deep), nil); !errors.Is(err, ErrTooLarge) {
		t.Errorf("MaxDepth: %v", err)
	}
	if _, err := Parse([]byte(deep), &Options{MaxDepth: -1}); err != nil {
		t.Errorf("no MaxDepth: %v", err)
	}
	// No limit still stops at maxDepthCap, before the recursive walks
	// of the tree could overflow the stack.
	n := maxDepthCap + 1
	hostile := "<rss><channel><item><description>" + strings.Repeat("<b>", n) + strings.Repeat("</b>", n) +
		"</description></item></channel></rss>"
	if _, err := Parse([]byte(hostile), &Options{MaxDepth: -1}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("MaxDepth -1 over the cap: %v", err)
	}
	if _, err := Parse([]byte(hostile), &Options{MaxDepth: 1 << 30}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("MaxDepth over the cap: %v", err)
	}
	jdeep := `{"version":"https://jsonfeed.org/version/1.1","x":` + strings.Repeat("[", 100) + strings.Repeat("]", 100) + "}"
	if _, err := Parse([]byte(jdeep), nil); !errors.Is(err, ErrTooLarge) {
		t.Errorf("JSON MaxDepth: %v", err)
	}
	jitems := `{"version":"https://jsonfeed.org/version/1.1","items":[` + strings.Repeat(`{"id":"1"},`, 10) + `{}]}`
	if _, err := Parse([]byte(jitems), &Options{MaxItems: 10}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("JSON MaxItems: %v", err)
	}
	if f, err := Parse([]byte(jitems), &Options{MaxItems: 11}); err != nil || len(f.Items) != 11 {
		t.Errorf("JSON MaxItems at limit: %v", err)
	}
}

func TestFeedErrors(t *testing.T) {
	for _, doc := range []string{"", "   ", "<html><body/></html>", "<?xml version='1.0'?>"} {
		if _, err := Parse([]byte(doc), nil); !errors.Is(err, ErrFormat) {
			t.Errorf("%q: %v, want ErrFormat", doc, err)
		}
	}
	if _, err := Parse([]byte("<rss><channel><title>x</channel>"), nil); err == nil || errors.Is(err, ErrFormat) {
		t.Errorf("malformed: %v", err)
	}
}

func TestFeedItemKey(t *testing.T) {
	d := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, c := range []struct {
		it   Item
		want string
	}{
		{Item{ID: "id", Link: "l"}, "id"},
		{Item{Link: "l"}, "l"},
		{Item{Enclosures: []Enclosure{{URL: "e"}}}, "e"},
		{Item{Title: "t", Published: d}, "t\x002026-01-02T03:04:05Z"},
	} {
		feedTestEq(t, "Key", c.it.Key(), c.want)
	}
}

func TestFeedDuration(t *testing.T) {
	for in, want := range map[string]time.Duration{
		"3600": time.Hour, "61.5": 61500 * time.Millisecond, "1:02": 62 * time.Second,
		"01:00:00": time.Hour, "1:2:3": time.Hour + 2*time.Minute + 3*time.Second,
		"": 0, "abc": 0, "1:2:3:4": 0, "-5": 0, "NaN": 0, "1e9": 0, "1:-2": 0,
		"99999999999999999999": 0,
	} {
		feedTestEq(t, "parseDuration("+in+")", parseDuration(in), want)
	}
}
