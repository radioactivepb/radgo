package feed_test

import (
	"fmt"
	"os"
	"time"

	"git.radon.win/radon/radgo/radlib/encoding/feed"
)

func ExampleParse() {
	data := []byte(`<?xml version="1.0"?>
<rss version="2.0" xmlns:itunes="http://www.itunes.com/dtds/podcast-1.0.dtd">
  <channel>
    <title>Example Show</title>
    <link>https://show.example.com/</link>
    <item>
      <title>Episode 1</title>
      <guid isPermaLink="false">ep1</guid>
      <pubDate>Mon, 14 Dec 2026 06:00:00 EST</pubDate>
      <enclosure url="/media/ep1.mp3" length="12345678" type="audio/mpeg"/>
      <itunes:duration>45:30</itunes:duration>
      <itunes:episode>1</itunes:episode>
    </item>
  </channel>
</rss>`)
	f, err := feed.Parse(data, &feed.Options{BaseURL: "https://show.example.com/feed.xml"})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(f.Format, f.Title)
	for _, it := range f.Items {
		fmt.Println(it.Published.UTC().Format(time.RFC3339), it.Title, it.Duration)
		fmt.Println(" episode", it.Podcast.Number)
		for _, e := range it.Enclosures {
			fmt.Println(" ", e.Type, e.URL, e.Length)
		}
	}
	// Output:
	// RSS Example Show
	// 2026-12-14T11:00:00Z Episode 1 45m30s
	//  episode 1
	//   audio/mpeg https://show.example.com/media/ep1.mp3 12345678
}

func ExampleParseDate() {
	for _, s := range []string{
		"Tue, 15 Dec 2026 12:00:00 -0500",
		"15 Dec 26 17:00 GMT",
		"2026-12-15T17:00:00Z",
		"2026-12-15",
		"not a date",
	} {
		t, ok := feed.ParseDate(s)
		fmt.Println(t.UTC().Format(time.RFC3339), ok)
	}
	// Output:
	// 2026-12-15T17:00:00Z true
	// 2026-12-15T17:00:00Z true
	// 2026-12-15T17:00:00Z true
	// 2026-12-15T00:00:00Z true
	// 0001-01-01T00:00:00Z false
}

func ExampleOPML_WriteTo() {
	subs := &feed.OPML{
		Title: "My feeds",
		Outlines: []*feed.Outline{
			{Text: "News", Outlines: []*feed.Outline{
				{Title: "Example Blog", Type: "rss", XMLURL: "https://blog.example.org/atom.xml"},
			}},
		},
	}
	subs.WriteTo(os.Stdout)
	// Output:
	// <?xml version="1.0" encoding="UTF-8"?>
	// <opml version="2.0">
	//   <head>
	//     <title>My feeds</title>
	//   </head>
	//   <body>
	//     <outline text="News">
	//       <outline text="Example Blog" title="Example Blog" type="rss" xmlUrl="https://blog.example.org/atom.xml"/>
	//     </outline>
	//   </body>
	// </opml>
}

func ExampleParseOPML() {
	data := []byte(`<opml version="2.0"><body>
  <outline text="Tech">
    <outline text="Go Blog" type="rss" xmlUrl="https://go.dev/blog/feed.atom"/>
  </outline>
  <outline text="Podcast" type="rss" xmlUrl="https://podcast.example.com/feed.xml"/>
</body></opml>`)
	o, err := feed.ParseOPML(data, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, s := range o.Feeds() {
		fmt.Println(s.Text, s.XMLURL)
	}
	// Output:
	// Go Blog https://go.dev/blog/feed.atom
	// Podcast https://podcast.example.com/feed.xml
}
