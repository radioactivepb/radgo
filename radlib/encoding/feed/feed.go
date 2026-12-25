package feed

import (
	"bytes"
	"fmt"
	"strconv"
	"time"
)

// Format is the syntax a feed was written in.
type Format int

// The formats Parse reads.
const (
	FormatUnknown Format = iota
	FormatRSS            // RSS 0.91, 0.92, 0.93, 0.94 and 2.0 (root <rss>)
	FormatRDF            // RSS 0.90 and 1.0 (root <rdf:RDF>)
	FormatAtom           // Atom 1.0 (and the older Atom 0.3)
	FormatJSON           // JSON Feed 1.0 and 1.1
)

func (f Format) String() string {
	switch f {
	case FormatRSS:
		return "RSS"
	case FormatRDF:
		return "RDF"
	case FormatAtom:
		return "Atom"
	case FormatJSON:
		return "JSON Feed"
	}
	return "Format(" + strconv.Itoa(int(f)) + ")"
}

// Feed is a parsed feed. Fields the document does not give are zero.
type Feed struct {
	Format  Format
	Version string // the version the document claims: "2.0", "1.0", "1.1"; "" if none
	// ID is the Atom feed id; "" for other formats.
	ID          string
	Title       string // plain text
	Description string // plain text: RSS description, Atom subtitle
	// Link is the web site the feed belongs to. It may have any scheme,
	// javascript: included: check it before use.
	Link       string
	FeedURL    string // the feed's own URL, as the feed gives it (rel="self", feed_url)
	NextURL    string // the next page of a paged feed (rel="next", next_url)
	Language   string // as given, e.g. "en-us"
	Copyright  string // plain text
	Generator  string
	Image      *Image // itunes:image, else RSS image, Atom logo or JSON icon
	Icon       string // Atom icon or JSON favicon: a small square image URL
	Published  time.Time
	Updated    time.Time // lastBuildDate, Atom updated
	Authors    []Person
	Categories []string
	Podcast    *Podcast // nil when the feed has no iTunes or Podcasting 2.0 tags
	Items      []*Item
}

// Item is one entry of a feed: an article, post or podcast episode.
type Item struct {
	// ID is the item's guid, Atom id or JSON id; "" when the feed gives
	// none. Key gives a fallback.
	ID    string
	Title string // plain text
	// Link is the item's web page. It comes from the feed and may have any
	// scheme, javascript: included: check it before opening it or putting
	// it in a page.
	Link string
	// Summary is a short HTML description: RSS description (else
	// dc:description), Atom summary, JSON summary (escaped), or a Media
	// RSS or iTunes description.
	Summary string
	// Content is the full HTML content: content:encoded (else
	// xhtml:body), Atom content, JSON content_html or content_text
	// (escaped). Many RSS feeds put
	// the full text in Summary and leave Content empty.
	Content string
	// Base is the absolute URL that relative references in Summary and
	// Content resolve against, or "" when none is known.
	Base       string
	Published  time.Time
	Updated    time.Time
	Authors    []Person
	Categories []string
	Enclosures []Enclosure // RSS enclosures, Atom rel="enclosure" links, JSON attachments, Media RSS content
	// Image is the item's picture: itunes:image, a JSON image or the
	// first Media RSS thumbnail.
	Image *Image
	// Duration is the length of the item's media (itunes:duration, or a
	// JSON attachment's duration); 0 when unknown.
	Duration time.Duration
	Podcast  *Episode // nil when the item has no iTunes or Podcasting 2.0 tags
}

// Key returns a string that identifies the item within its feed, to tell
// new items from ones already seen: ID if set; else Link; else the URL of
// the first enclosure; else Title, a zero byte and Published in UTC as
// RFC 3339. Feeds without IDs may give two items the same Key.
//
// Experimental: the rule may change, and a release that reads more of a
// feed can fill a field that it uses, so a stored key may differ in a
// later release and show an old item as new. The last form holds a zero
// byte, which some databases refuse in text.
func (it *Item) Key() string {
	if it.ID != "" {
		return it.ID
	}
	if it.Link != "" {
		return it.Link
	}
	if len(it.Enclosures) > 0 && it.Enclosures[0].URL != "" {
		return it.Enclosures[0].URL
	}
	return it.Title + "\x00" + it.Published.UTC().Format(time.RFC3339)
}

// Person is an author or owner.
type Person struct {
	Name  string
	Email string
	URL   string
}

// Image is a picture with optional size in pixels.
type Image struct {
	URL    string
	Title  string // alt text, from RSS image
	Link   string // where clicking the image leads, from RSS image
	Width  int    // 0 if unknown
	Height int    // 0 if unknown
}

// Enclosure is a media file attached to an item.
type Enclosure struct {
	URL      string
	Type     string        // MIME type, e.g. "audio/mpeg"; "" if not given
	Length   int64         // in bytes; 0 if unknown
	Title    string        // Atom link title or JSON attachment title
	Duration time.Duration // JSON duration_in_seconds or Media RSS duration; 0 if unknown
}

// Podcast holds a feed's iTunes and Podcasting 2.0 channel tags.
type Podcast struct {
	Author     string     // itunes:author
	Owner      Person     // itunes:owner
	Categories []Category // itunes:category
	// Explicit reports that itunes:explicit is "true", "yes" or
	// "explicit".
	//
	// Experimental: false also means that the feed does not say, and a
	// later release may tell the two apart.
	Explicit   bool
	Type       string    // itunes:type: "episodic" or "serial"; "" if not given
	Block      bool      // itunes:block is "yes": hide from directories
	Complete   bool      // itunes:complete is "yes": no more episodes
	NewFeedURL string    // itunes:new-feed-url: the podcast has moved
	GUID       string    // podcast:guid
	Locked     bool      // podcast:locked is "yes"
	LockOwner  string    // podcast:locked owner attribute
	Medium     string    // podcast:medium, e.g. "podcast", "music"
	Funding    []Funding // podcast:funding
}

// Category is an iTunes category with its subcategories, e.g. "Arts"
// with "Books".
type Category struct {
	Name string
	Sub  []string
}

// Funding is a podcast:funding link: where listeners can support the
// show.
type Funding struct {
	URL  string
	Text string
}

// Episode holds an item's iTunes and Podcasting 2.0 tags.
type Episode struct {
	Title  string // itunes:title: the episode title without number or show name
	Season int    // itunes:season or podcast:season; 0 if not given
	Number int    // itunes:episode or podcast:episode (whole part); 0 if not given
	Type   string // itunes:episodeType: "full", "trailer" or "bonus"; "" if not given
	// Explicit is the item's own itunes:explicit, read as
	// Podcast.Explicit is.
	//
	// Experimental: false also means that the item does not say, and a
	// later release may tell the two apart.
	Explicit    bool
	Block       bool
	Chapters    []Chapters   // podcast:chapters
	Transcripts []Transcript // podcast:transcript
}

// Chapters points at a chapters file (podcast:chapters).
type Chapters struct {
	URL  string
	Type string // MIME type, usually "application/json+chapters"
}

// Transcript points at a transcript file (podcast:transcript).
type Transcript struct {
	URL      string
	Type     string // MIME type: "text/vtt", "application/x-subrip", "text/html", ...
	Language string // "" if not given
	Rel      string // "captions" when the file is closed captions
}

// Parse reads a feed. It detects the format: a document starting with
// '{' is a JSON Feed, otherwise an XML document with an <rss>,
// <rdf:RDF> or Atom <feed> root. Other documents give ErrFormat.
func Parse(data []byte, opts *Options) (*Feed, error) {
	l := opts.limits()
	if over(len(data), l.MaxSize) {
		return nil, fmt.Errorf("%w: %d bytes (limit %d)", ErrTooLarge, len(data), l.MaxSize)
	}
	var f *Feed
	var err error
	if isJSON(data) {
		f, err = parseJSON(data, &l)
	} else {
		f, err = parseFeedXML(data, &l)
	}
	if err != nil {
		return nil, err
	}
	if err := checkLists(f, &l); err != nil {
		return nil, err
	}
	return f, nil
}

// parseFeedXML parses an RSS, RDF or Atom document.
func parseFeedXML(data []byte, l *Options) (*Feed, error) {
	root, err := parseXML(data, l)
	if err != nil {
		return nil, err
	}
	switch {
	case root.local == "rss": // whatever its namespace
		return parseRSS(root, l)
	case root.is(nsRDF, "RDF"):
		return parseRDF(root, l)
	case root.is(nsAtom, "feed") || root.is(nsAtom03, "feed") || root.is(nsNone, "feed"):
		return parseAtom(root, l)
	}
	return nil, fmt.Errorf("%w: root element <%s>", ErrFormat, root.local)
}

// checkLists returns an ErrTooLarge error when a list of f or of one of
// its items is over l.MaxPerItem (#552). The lists are built in linear
// time, so checking once at the end is enough.
func checkLists(f *Feed, l *Options) error {
	var err error
	check := func(what string, n int) {
		if err == nil && over(n, l.MaxPerItem) {
			err = fmt.Errorf("%w: more than %d %s", ErrTooLarge, l.MaxPerItem, what)
		}
	}
	check("feed authors", len(f.Authors))
	check("feed categories", len(f.Categories))
	if p := f.Podcast; p != nil {
		check("iTunes categories", len(p.Categories))
		check("funding links", len(p.Funding))
		for _, c := range p.Categories {
			check("iTunes subcategories", len(c.Sub))
		}
	}
	for _, it := range f.Items {
		check("authors in an item", len(it.Authors))
		check("categories in an item", len(it.Categories))
		check("enclosures in an item", len(it.Enclosures))
		if e := it.Podcast; e != nil {
			check("chapters in an item", len(e.Chapters))
			check("transcripts in an item", len(e.Transcripts))
		}
	}
	return err
}

func isJSON(data []byte) bool {
	data = bytes.TrimPrefix(data, []byte("\xEF\xBB\xBF"))
	data = bytes.TrimLeft(data, " \t\r\n")
	return len(data) > 0 && data[0] == '{'
}

func checkItems(n int, l *Options) error {
	if over(n, l.MaxItems) {
		return fmt.Errorf("%w: more than %d items", ErrTooLarge, l.MaxItems)
	}
	return nil
}
