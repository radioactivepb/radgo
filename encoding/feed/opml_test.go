package feed

import (
	"bytes"
	"encoding/xml"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func TestFeedOPML(t *testing.T) {
	b, err := os.ReadFile("testdata/subscriptions.opml")
	if err != nil {
		t.Fatal(err)
	}
	o, err := ParseOPML(b, &Options{BaseURL: "https://sync.example.com/u/list.opml"})
	if err != nil {
		t.Fatal(err)
	}
	feedTestEq(t, "Title", o.Title, "My subscriptions")
	feedTestEq(t, "OwnerName", o.OwnerName, "Café Owner")
	feedTestEq(t, "DateCreated", o.DateCreated.Equal(time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)), true)
	feeds := o.Feeds()
	if len(feeds) != 3 {
		t.Fatalf("%d feeds", len(feeds))
	}
	feedTestEq(t, "folder", o.Outlines[0].Text, "News")
	feedTestEq(t, "XMLURL", feeds[0].XMLURL, "https://blog.example.org/atom.xml")
	feedTestEq(t, "HTMLURL", feeds[0].HTMLURL, "https://blog.example.org/")
	feedTestEq(t, "Text", feeds[1].Text, "Café Radio")
	feedTestEq(t, "lowercase xmlurl, resolved", feeds[1].XMLURL, "https://sync.example.com/radio.xml")
	feedTestEq(t, "Attrs", feeds[1].Attrs, []xml.Attr{{Name: xml.Name{Local: "category"}, Value: "/Music"}})
	feedTestEq(t, "Title", feeds[2].Title, "Example & Friends")

	// Round trip.
	var buf bytes.Buffer
	n, err := o.WriteTo(&buf)
	if err != nil || n != int64(buf.Len()) {
		t.Fatalf("WriteTo = %d, %v (wrote %d)", n, err, buf.Len())
	}
	o2, err := ParseOPML(buf.Bytes(), nil)
	if err != nil {
		t.Fatal(err)
	}
	feedTestEq(t, "round trip", o2, o)
	if !strings.Contains(buf.String(), `<outline text="Podcast" title="Example &amp; Friends" type="rss" xmlUrl="https://podcast.example.com/feed.xml"/>`) {
		t.Errorf("unexpected output:\n%s", buf.String())
	}
}

func TestFeedOPMLWrite(t *testing.T) {
	o := &OPML{Title: "Subs", Outlines: []*Outline{
		{Title: "T\"<\n>", Type: "rss", XMLURL: "https://a.example/f?a=1&b=2"},
		{XMLURL: "https://b.example/"},
		{Text: "F", Outlines: []*Outline{{Text: "x", Attrs: []xml.Attr{{Name: xml.Name{Local: "bad name"}, Value: "v"}, {Name: xml.Name{Local: "ok"}, Value: "v"}}}}},
	}}
	var buf bytes.Buffer
	if _, err := o.WriteTo(&buf); err != nil {
		t.Fatal(err)
	}
	o2, err := ParseOPML(buf.Bytes(), nil)
	if err != nil {
		t.Fatalf("%v\n%s", err, buf.String())
	}
	feedTestEq(t, "Text from Title", o2.Outlines[0].Text, "T\"<\n>")
	feedTestEq(t, "Title", o2.Outlines[0].Title, "T\"<\n>")
	feedTestEq(t, "XMLURL", o2.Outlines[0].XMLURL, "https://a.example/f?a=1&b=2")
	feedTestEq(t, "Text from XMLURL", o2.Outlines[1].Text, "https://b.example/")
	feedTestEq(t, "Attrs", o2.Outlines[2].Outlines[0].Attrs, []xml.Attr{{Name: xml.Name{Local: "ok"}, Value: "v"}})
}

func TestFeedOPMLErrors(t *testing.T) {
	if _, err := ParseOPML([]byte(`<rss/>`), nil); !errors.Is(err, ErrFormat) {
		t.Errorf("not OPML: %v", err)
	}
	many := "<opml><body>" + strings.Repeat(`<outline text="a"/>`, 6) + "</body></opml>"
	if _, err := ParseOPML([]byte(many), &Options{MaxItems: 5}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("MaxItems: %v", err)
	}
	deep := "<opml><body>" + strings.Repeat(`<outline text="a">`, 70) + strings.Repeat(`</outline>`, 70) + "</body></opml>"
	if _, err := ParseOPML([]byte(deep), nil); !errors.Is(err, ErrTooLarge) {
		t.Errorf("MaxDepth: %v", err)
	}
	o, err := ParseOPML([]byte(`<opml version="1.0"><head/></opml>`), nil)
	if err != nil || len(o.Outlines) != 0 {
		t.Errorf("empty: %v %v", o, err)
	}
}
