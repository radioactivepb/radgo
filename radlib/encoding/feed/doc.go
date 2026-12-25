// Package feed reads web feeds — RSS 0.9x and 2.0, RSS 1.0 (RDF), Atom 1.0
// and JSON Feed 1.0 and 1.1 — into one Feed and Item model, with the
// podcast extensions apps need, and reads and writes OPML 2.0
// subscription lists.
//
//	f, err := feed.Parse(data, &feed.Options{BaseURL: feedURL})
//	if err != nil {
//		return err
//	}
//	for _, it := range f.Items {
//		fmt.Println(it.Published.Format(time.DateOnly), it.Title, it.Link)
//		for _, enc := range it.Enclosures {
//			fmt.Println("  ", enc.Type, enc.URL, enc.Length)
//		}
//	}
//
// Parse detects the format from the document itself. It also reads the
// iTunes podcast tags and the Podcasting 2.0 namespace (Feed.Podcast and
// Item.Podcast: owner, categories, explicit, season and episode numbers,
// podcast:guid, podcast:locked, podcast:funding, chapters and
// transcripts), itunes:duration (Item.Duration), Media RSS thumbnails,
// content and descriptions (YouTube's Atom feeds), content:encoded,
// xhtml:body, and Dublin Core: creator, date, subject, the issued,
// created and modified dates, and title and description where RSS has
// none. Elements it does not know are skipped.
//
// The parser is lenient, because real feeds are often not well formed:
// HTML entities such as &nbsp; are accepted, unknown entities and bare
// ampersands stay as text, control characters that XML forbids are
// dropped, unclosed HTML void elements are closed, and namespaces are
// recognised by their usual prefix when a feed forgets to declare them.
// Dates are read with ParseDate, which knows RFC 822, RFC 1123, RFC 3339
// and their common misspellings.
//
// Some things other readers do are left out. An Atom or JSON Feed id is
// never taken as a link. A lone Atom entry document, the base64 text of
// Atom 0.3 and chapters written inside a feed (Podlove Simple Chapters)
// are not read. A document that ends before its root element closes is
// an error, not a shorter feed.
//
// # Text and HTML
//
// Title, Description and the other names are plain text. Item.Summary
// and Item.Content are HTML, exactly as the feed gives them (an Atom
// type="text" body and a JSON Feed content_text are escaped to HTML):
// they come from the network and must be sanitized before they are
// shown in anything that runs scripts or loads resources. Relative
// references in them are not rewritten; resolve them against Item.Base.
// Links, enclosure and image URLs are resolved: against xml:base in
// Atom, then Options.BaseURL, then the feed's own self link.
//
// Resolving a URL does not check it. Feed.Link, Item.Link, an OPML
// Outline.XMLURL and the other URL fields can have any scheme, such as
// javascript:, data: or file:. Before one is opened, fetched or made a
// link in a page, parse it and allow only the schemes you expect, usually
// http and https.
//
// # Encodings
//
// An XML feed's encoding comes from, in order: a byte order mark (UTF-8
// or UTF-16), Options.Charset (the charset of an HTTP Content-Type), the
// XML declaration, else UTF-8. Every encoding of text/textenc is read;
// bytes that are not valid in the encoding become U+FFFD. JSON Feeds
// are UTF-8, with an optional byte order mark.
//
// # Untrusted input
//
// Every limit has a DefaultMax constant and an Options field; going over
// one returns an error wrapping ErrTooLarge. DTDs are skipped: no
// external entity, external DTD or internal entity definition is ever
// read or expanded (encoding/xml does not resolve them), so a document
// cannot make the parser fetch anything or grow exponentially. Nesting
// is capped at 10000 levels even when Options.MaxDepth asks for no
// limit. Plan for parsing to allocate, in total, about 20 times the
// size of the input, and up to about 50 times for descriptions full of
// HTML tags; lower MaxSize where that matters. A UTF-16 document
// without a byte order mark or Options.Charset is read as UTF-8 and
// comes out garbled. Parsing
// only: fetching, conditional requests (ETag, Last-Modified) and caching
// are left to net/http and net/httpcache.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"). The promise is about the API: which feeds and
// dates are read may grow, and a field that was empty may be filled. Item.Key,
// Podcast.Explicit and Episode.Explicit are marked Experimental and are
// outside it.
//
// Compared with Python's feedparser 6.0.14 over its own test documents
// (about 1,100) and about 90 feeds saved by the gofeed and feed-rs
// projects, many of them from live sites; the differences left are
// conventions, listed above or in the fields' docs. OPML is compared with
// listparser over its test files, and what WriteTo writes is read the
// same by it. ParseDate is run against the date tables of feedparser and
// gofeed; dates with month names in other languages, slashed dates such
// as 02/01/2006 and an hour of 24 are not read. JSON Feed is checked
// against gofeed's expected results for two feeds only. Not tried on
// feeds fetched live. Pure Go; nothing here is platform specific.
package feed

import "errors"

// Errors returned by the package. Errors about limits wrap ErrTooLarge.
var (
	// ErrTooLarge means the input went over one of the Options limits.
	ErrTooLarge = errors.New("feed: input too large")
	// ErrFormat means the document is not a feed (or, for ParseOPML, not
	// an OPML document): its root element or JSON version is not one
	// the package knows.
	ErrFormat = errors.New("feed: unknown document format")
)

// Default limits used when an Options field is zero.
const (
	// DefaultMaxSize is the most bytes of input Parse and ParseOPML
	// accept, before decoding to UTF-8.
	DefaultMaxSize = 32 << 20
	// DefaultMaxItems is the most items in a feed, or outlines in an
	// OPML document.
	DefaultMaxItems = 50000
	// DefaultMaxPerItem is the most entries in one list of an item or
	// of the feed: authors, categories, enclosures (Media RSS content
	// included), funding links, chapters and transcripts.
	DefaultMaxPerItem = 1000
	// DefaultMaxDepth is how deeply XML elements, or JSON objects and
	// arrays, may nest.
	DefaultMaxDepth = 64
)

// maxDepthCap bounds MaxDepth even when the caller asks for no limit:
// the tree is walked recursively, and a deeper one could overflow the
// goroutine stack, which is fatal.
const maxDepthCap = 10000

// Options holds the limits and context for Parse and ParseOPML. The zero
// value, and a nil *Options, mean the defaults; a negative limit means
// no limit.
type Options struct {
	// BaseURL is the absolute URL the document was fetched from. Relative
	// links in the feed are resolved against it.
	BaseURL string
	// Charset is the charset parameter of the HTTP Content-Type the
	// document was served with, if any. For an XML document it overrides
	// the XML declaration but not a byte order mark (RFC 7303). Unknown
	// labels are ignored.
	Charset string
	// MaxSize is the most bytes of input. Zero means DefaultMaxSize.
	MaxSize int
	// MaxItems is the most items, or OPML outlines. Zero means
	// DefaultMaxItems.
	MaxItems int
	// MaxPerItem is the most entries in one list of an item (authors,
	// categories, enclosures with Media RSS content, chapters,
	// transcripts) or of the feed (authors, categories, iTunes
	// categories and their subcategories, funding links). MaxItems does
	// not bound them. Zero means DefaultMaxPerItem.
	MaxPerItem int
	// MaxDepth is the deepest nesting of elements, objects or arrays.
	// Zero means DefaultMaxDepth. It is never more than 10000: a
	// negative value (no limit) or a larger one means 10000, because
	// the parsed tree is walked recursively.
	MaxDepth int
}

func (o *Options) limits() Options {
	var l Options
	if o != nil {
		l = *o
	}
	set := func(v *int, def int) {
		switch {
		case *v == 0:
			*v = def
		case *v < 0:
			*v = -1
		}
	}
	set(&l.MaxSize, DefaultMaxSize)
	set(&l.MaxItems, DefaultMaxItems)
	set(&l.MaxPerItem, DefaultMaxPerItem)
	set(&l.MaxDepth, DefaultMaxDepth)
	if l.MaxDepth < 0 || l.MaxDepth > maxDepthCap {
		l.MaxDepth = maxDepthCap
	}
	return l
}

// over reports whether n is over limit (-1 = none).
func over(n, limit int) bool { return limit >= 0 && n > limit }
