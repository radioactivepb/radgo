// Package carddav is a CardDAV client (RFC 6352) on net/webdav and
// encoding/vcard: it finds a user's address books, creates them, reads
// and writes contacts, queries them by property text, and keeps a local
// copy in step with sync-collection.
//
// # Quick start
//
//	c, err := carddav.Discover(ctx, "me@example.com",
//		&webdav.Options{Username: "me@example.com", Password: appPassword}, nil)
//	homes, err := c.HomeSet(ctx)
//	books, err := c.AddressBooks(ctx, homes[0])
//	objs, err := c.Query(ctx, books[0].Path, &carddav.Query{Props: []carddav.PropFilter{{
//		Name: "EMAIL", Matches: []carddav.TextMatch{{Text: "@example.com", MatchType: carddav.EndsWith}},
//	}}})
//	for _, o := range objs {
//		fmt.Println(o.Path, o.Card.FormattedName())
//	}
//
// # Objects
//
// Each address object resource holds one vCard with a UID (RFC 6352
// section 5.1). Put refuses a card without one with ErrInvalidObject
// rather than adding one silently. A Put that returns no ETag is
// normal: the server changed the data, so Get it again.
//
// # Sync
//
// Sync returns the cards changed since a token, read with
// addressbook-multiget in batches of Options.MultigetBatch, and the
// Paths of removed ones. On webdav.ErrSyncTokenInvalid, throw the token
// away and sync from "". On webdav.ErrNotDAV the server has no
// sync-collection: compare AddressBook.CTag and the ETags from Query
// instead.
//
// # Not supported
//
// Directory gateways (RFC 6352 section 7.2.2) beyond what a query
// against a directory address book gives, and ACLs beyond reading
// whether an address book is read-only.
//
// # Concurrency
//
// A Client is safe for concurrent use.
//
// # Status
//
// Experimental: how to ask for a vCard version, and the options of Sync,
// are not settled.
//
// Tried against Radicale 3.1.8 and 3.9.4,
// Xandikos 0.4.11, Cyrus IMAP 3.8.2 and SabreDAV 1.8.12 (which has no
// sync-collection, and fails a whole multiget with 404 when one of its
// paths is missing). Xandikos 0.2.10, as Ubuntu 24.04 ships it, is not
// good enough: it applies query filters wrongly and answers 500 to a bad
// sync token. Not tried against Nextcloud, Baikal, current SabreDAV
// (4.x), iCloud, Fastmail or Google; sync against any SabreDAV server is
// untested.
package carddav

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"

	"git.radon.win/radon/radgo/radlib/encoding/vcard"
	"git.radon.win/radon/radgo/radlib/net/webdav"
	"git.radon.win/radon/radgo/radlib/net/webdav/internal/davsync"
	"git.radon.win/radon/radgo/radlib/net/webdav/internal/davxml"
)

// DefaultMultigetBatch is the default number of hrefs in one
// addressbook-multiget.
const DefaultMultigetBatch = 100

// ErrInvalidObject is returned by Put for a nil card or a card without a
// UID.
var ErrInvalidObject = errors.New("carddav: not a valid address object resource")

// Options configures a Client. A nil *Options means all defaults.
type Options struct {
	// VCard limits the parsing of cards. Nil means the vcard defaults.
	VCard *vcard.Options
	// MultigetBatch is the most hrefs in one addressbook-multiget. Zero
	// means DefaultMultigetBatch.
	MultigetBatch int
}

// Client is a CardDAV client. Create it with New or Discover. It is safe
// for concurrent use.
type Client struct {
	dav   *webdav.Client
	vc    *vcard.Options
	batch int
}

// New returns a Client that talks through dav, whose endpoint is usually
// the server's DAV root or principal URL.
func New(dav *webdav.Client, opt *Options) *Client {
	c := &Client{dav: dav, batch: DefaultMultigetBatch}
	if opt != nil {
		if opt.VCard != nil {
			o := *opt.VCard
			c.vc = &o
		}
		if opt.MultigetBatch > 0 {
			c.batch = opt.MultigetBatch
		}
	}
	return c
}

// Discover finds the CardDAV server for input (a URL, an email address
// or a domain) with webdav.DiscoverService and returns a Client for it.
// opt configures the webdav.Client and copt this one; both may be nil.
func Discover(ctx context.Context, input string, opt *webdav.Options, copt *Options) (*Client, error) {
	dav, err := webdav.DiscoverService(ctx, "carddav", input, opt)
	if err != nil {
		return nil, err
	}
	return New(dav, copt), nil
}

// WebDAV returns the underlying webdav.Client.
func (c *Client) WebDAV() *webdav.Client { return c.dav }

func cardName(local string) xml.Name { return xml.Name{Space: davxml.NSCardDAV, Local: local} }

var (
	nameHomeSet     = cardName("addressbook-home-set")
	nameDescription = cardName("addressbook-description")
	nameSupported   = cardName("supported-address-data")
	nameMaxSize     = cardName("max-resource-size")
	nameData        = cardName("address-data")
	nameCTag        = xml.Name{Space: davxml.NSCS, Local: "getctag"}
	namePrivs       = davxml.DAV("current-user-privilege-set")
	nameETag        = davxml.DAV("getetag")
)

// HomeSet returns the user's address book home collections (RFC 6352
// section 7.1.1), found through the current-user-principal.
func (c *Client) HomeSet(ctx context.Context) ([]string, error) {
	principal, err := c.dav.CurrentUserPrincipal(ctx)
	if err != nil {
		return nil, err
	}
	rs, err := c.dav.PropFind(ctx, principal, webdav.Depth0, []xml.Name{nameHomeSet})
	if err != nil {
		return nil, err
	}
	for _, r := range rs {
		if h := r.Hrefs(nameHomeSet); len(h) > 0 {
			return h, nil
		}
	}
	return nil, fmt.Errorf("carddav: principal %s has no addressbook-home-set: %w", principal, webdav.ErrNotFound)
}

// AddressBook is one address book collection.
type AddressBook struct {
	// Path is the collection, in the form of webdav.Resource.Path.
	Path string
	// Name is DAV:displayname; Description is addressbook-description.
	Name, Description string
	// CTag is CS:getctag, which changes whenever anything in the address
	// book does; SyncToken is DAV:sync-token. Either may be empty.
	CTag, SyncToken string
	// ReadOnly reports that current-user-privilege-set grants no write
	// access to the address book's content.
	ReadOnly bool
	// MaxResourceSize is the largest card the server accepts, in bytes;
	// zero when not stated.
	MaxResourceSize int64
	// Versions are the text/vcard versions the server stores, such as
	// "3.0" and "4.0", from supported-address-data (an entry without a
	// version means 3.0); nil when not stated.
	Versions []string
}

var bookProps = []xml.Name{
	davxml.DAV("resourcetype"), davxml.DAV("displayname"), nameDescription, nameCTag,
	davxml.DAV("sync-token"), namePrivs, nameMaxSize, nameSupported,
}

// AddressBooks lists the address books in home, sorted by Path. Other
// members of home are left out.
func (c *Client) AddressBooks(ctx context.Context, home string) ([]*AddressBook, error) {
	rs, err := c.dav.PropFind(ctx, home, webdav.Depth1, bookProps)
	if err != nil {
		return nil, err
	}
	var out []*AddressBook
	for _, r := range rs {
		if !hasType(r, cardName("addressbook")) {
			continue
		}
		b := &AddressBook{Path: r.Path, Name: r.DisplayName}
		b.Description = text(r, nameDescription)
		b.CTag = strings.TrimSpace(text(r, nameCTag))
		b.SyncToken = strings.TrimSpace(text(r, davxml.DAV("sync-token")))
		b.ReadOnly = readOnly(r)
		if n, err := strconv.ParseInt(strings.TrimSpace(text(r, nameMaxSize)), 10, 64); err == nil && n > 0 {
			b.MaxResourceSize = n
		}
		if p := found(r, nameSupported); p != nil {
			var v struct {
				Types []struct {
					ContentType string `xml:"content-type,attr"`
					Version     string `xml:"version,attr"`
				} `xml:"urn:ietf:params:xml:ns:carddav address-data-type"`
			}
			if p.Decode(&v) == nil {
				for _, t := range v.Types {
					// RFC 6352 section 10.3.1: the defaults are
					// text/vcard and version 3.0.
					ct, ver := strings.TrimSpace(t.ContentType), strings.TrimSpace(t.Version)
					if ct == "" {
						ct = "text/vcard"
					}
					if ver == "" {
						ver = "3.0"
					}
					if strings.EqualFold(ct, "text/vcard") && !slices.Contains(b.Versions, ver) {
						b.Versions = append(b.Versions, ver)
					}
				}
			}
		}
		out = append(out, b)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

func hasType(r *webdav.Resource, t xml.Name) bool {
	for _, x := range r.Types {
		if x == t {
			return true
		}
	}
	return false
}

func found(r *webdav.Resource, name xml.Name) *webdav.Prop {
	p := r.Prop(name)
	if p == nil || (p.StatusCode != 0 && p.StatusCode/100 != 2) {
		return nil
	}
	return p
}

func text(r *webdav.Resource, name xml.Name) string {
	if p := found(r, name); p != nil {
		return p.Text()
	}
	return ""
}

// readOnly reports whether a current-user-privilege-set lacks every
// privilege that includes DAV:write-content.
func readOnly(r *webdav.Resource) bool {
	p := found(r, namePrivs)
	if p == nil {
		return false
	}
	d := xml.NewDecoder(bytes.NewReader(p.Value))
	for {
		tok, err := d.Token()
		if err != nil {
			return true
		}
		if s, ok := tok.(xml.StartElement); ok && s.Name.Space == davxml.NSDAV {
			switch s.Name.Local {
			case "write", "write-content", "all":
				return false
			}
		}
	}
}

// CreateAddressBook creates address book p with an extended MKCOL (RFC
// 5689), setting b's Name and Description where they are not empty. b
// may be nil. It returns an error matching webdav.ErrExists when p
// exists.
func (c *Client) CreateAddressBook(ctx context.Context, p string, b *AddressBook) error {
	props := []webdav.Prop{{
		Name:  davxml.DAV("resourcetype"),
		Value: []byte(`<collection xmlns="DAV:"/><addressbook xmlns="` + davxml.NSCardDAV + `"/>`),
	}}
	if b != nil {
		if b.Name != "" {
			props = append(props, webdav.TextProp(davxml.DAV("displayname"), b.Name))
		}
		if b.Description != "" {
			props = append(props, webdav.TextProp(nameDescription, b.Description))
		}
	}
	return c.dav.Mkcol(ctx, p, &webdav.MkcolOptions{Props: props})
}

// Object is one address object resource.
type Object struct {
	// Path is the resource, in the form of webdav.Resource.Path.
	Path string
	// ETag is the resource's ETag; pass it as webdav.Conditions.IfMatch
	// to update safely.
	ETag string
	// Card is the vCard; nil when Err is set.
	Card *vcard.Card
	// Err is set when the server's card data could not be parsed, or
	// (from Sync only) when the server did not return it.
	Err error
}

// ErrNoData is wrapped by Object.Err when Sync could not read a changed
// card.
var ErrNoData = errors.New("carddav: server returned no card data")

func (c *Client) parse(r io.Reader) (*vcard.Card, error) {
	card, err := vcard.NewDecoder(r, c.vc).Decode()
	if err == io.EOF {
		return nil, errors.New("no card data")
	}
	return card, err
}

// Get reads the card at p.
func (c *Client) Get(ctx context.Context, p string) (*Object, error) {
	body, res, err := c.dav.Get(ctx, p)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	card, err := c.parse(body)
	if err != nil {
		return nil, fmt.Errorf("carddav: %s: %w", p, err)
	}
	return &Object{Path: res.Path, ETag: res.ETag, Card: card}, nil
}

// Put stores card at p (usually "<address book>/<UID>.vcf") and returns
// the new ETag, or "" when the server sent none (it changed the data;
// Get it again). cond may be nil; use MustNotExist to create and IfMatch
// to update. A card without UID returns ErrInvalidObject. The card is
// sent in the version it has; check AddressBook.Versions first.
func (c *Client) Put(ctx context.Context, p string, card *vcard.Card, cond *webdav.Conditions) (string, error) {
	if card == nil || strings.TrimSpace(card.Text("UID")) == "" {
		return "", fmt.Errorf("%w: no UID", ErrInvalidObject)
	}
	b, err := card.Bytes()
	if err != nil {
		return "", fmt.Errorf("carddav: %w", err)
	}
	o := &webdav.PutOptions{ContentType: "text/vcard; charset=utf-8"}
	if cond != nil {
		o.Cond = *cond
	}
	return c.dav.Put(ctx, p, bytes.NewReader(b), o)
}

// Delete removes the card (or address book) at p. cond may be nil.
func (c *Client) Delete(ctx context.Context, p string, cond *webdav.Conditions) error {
	return c.dav.Delete(ctx, p, cond)
}

func (c *Client) objects(rs []*webdav.Resource) []*Object {
	var out []*Object
	for _, r := range rs {
		if r.Collection || (r.StatusCode != 0 && r.StatusCode/100 != 2) {
			continue
		}
		p := found(r, nameData)
		if p == nil {
			continue
		}
		o := &Object{Path: r.Path, ETag: r.ETag}
		o.Card, o.Err = c.parse(strings.NewReader(p.Text()))
		if o.Err != nil {
			o.Card = nil
		}
		out = append(out, o)
	}
	return out
}

// href returns the href to put in a request body for reference p.
func (c *Client) href(p string) (string, error) {
	u, err := c.dav.URL(p)
	if err != nil {
		return "", err
	}
	e := c.dav.Endpoint()
	if strings.EqualFold(u.Scheme, e.Scheme) && strings.EqualFold(u.Host, e.Host) {
		return u.EscapedPath(), nil
	}
	v := url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path, RawPath: u.RawPath}
	return v.String(), nil
}

// Multiget reads the cards at paths in address book book with
// addressbook-multiget, in batches of Options.MultigetBatch. Paths that
// do not exist are left out of the result. A server that cuts the answer
// short gives what came and an error matching webdav.ErrTruncated.
func (c *Client) Multiget(ctx context.Context, book string, paths []string) ([]*Object, error) {
	out, _, short, err := c.multiget(ctx, book, paths)
	if err == nil && short {
		err = fmt.Errorf("carddav: multiget %s: %w", book, webdav.ErrTruncated)
	}
	return out, err
}

// multiget is Multiget that also returns the paths the server answered
// 404 Not Found for, and reports whether an answer was cut short.
func (c *Client) multiget(ctx context.Context, book string, paths []string) ([]*Object, map[string]bool, bool, error) {
	var out []*Object
	gone := map[string]bool{}
	short := false
	for len(paths) > 0 {
		n := min(c.batch, len(paths))
		batch := paths[:n]
		paths = paths[n:]
		var w davxml.Writer
		w.Start(cardName("addressbook-multiget"))
		w.Start(davxml.DAV("prop"))
		w.Empty(nameETag)
		w.Empty(nameData)
		w.End()
		for _, p := range batch {
			h, err := c.href(p)
			if err != nil {
				return nil, nil, false, err
			}
			w.Elem(davxml.DAV("href"), h)
		}
		w.End()
		rs, err := c.dav.Report(ctx, book, webdav.Depth1, w.Bytes())
		if err != nil {
			return nil, nil, false, err
		}
		out = append(out, c.objects(rs)...)
		short = short || cutShort(rs)
		for _, r := range rs {
			if r.StatusCode == 404 {
				gone[r.Path] = true
			}
		}
	}
	return out, gone, short, nil
}

// cutShort reports whether an answer holds the 507 by which a server says
// that it left results out.
func cutShort(rs []*webdav.Resource) bool {
	for _, r := range rs {
		if r.StatusCode == 507 {
			return true
		}
	}
	return false
}

// SyncResult is the outcome of Sync.
type SyncResult struct {
	// Token is the new sync token: keep it for the next Sync.
	Token string
	// Changed are the cards created or changed since the old token.
	Changed []*Object
	// Removed are the Paths of cards removed since the old token.
	Removed []string
}

// Sync returns the changes to address book book since token ("" for all
// cards): sync-collection for the changed hrefs, repeated while the
// server truncates, then addressbook-multiget for their data. Each Path
// appears once, in Changed or Removed, in its final state. A server that
// truncates more than 1000 times in a row, or reports more than a million
// changes, gets an error wrapping webdav.ErrTooLarge. A changed card that
// the multiget answers 404 Not Found for is in Removed; one it does not
// return, or returns with another error status or without card data, is
// in Changed with Err wrapping ErrNoData. See the package doc for the
// other errors to expect.
//
// Experimental: it may take options, such as to read only hrefs and ETags.
func (c *Client) Sync(ctx context.Context, book, token string) (*SyncResult, error) {
	changed, removed, tok, err := davsync.Collect(ctx, c.dav, book, token)
	if err != nil {
		return nil, fmt.Errorf("carddav: %w", err)
	}
	res := &SyncResult{Token: tok, Removed: removed}
	// A change left out of a cut-short answer is reported with ErrNoData below.
	objs, gone, _, err := c.multiget(ctx, book, changed)
	if err != nil {
		return nil, err
	}
	got := map[string]bool{}
	for _, o := range objs {
		got[o.Path] = true
	}
	for _, p := range changed {
		switch {
		case got[p]:
		case gone[p]:
			res.Removed = append(res.Removed, p) // deleted since the sync answer
		default:
			// Not readable now: report it as changed, with an error, so
			// the caller can fetch it with Get instead of losing it.
			objs = append(objs, &Object{Path: p, Err: fmt.Errorf("carddav: %s: %w", p, ErrNoData)})
		}
	}
	res.Changed = objs
	return res, nil
}

// Test says how filters combine: AnyOf (the zero value) or AllOf.
type Test int

// Test values.
const (
	AnyOf Test = iota
	AllOf
)

func (t Test) attr() string {
	if t == AllOf {
		return "allof"
	}
	return "anyof"
}

// MatchType is how a TextMatch compares: Contains (the zero value),
// Equals, StartsWith or EndsWith.
type MatchType int

// MatchType values.
const (
	Contains MatchType = iota
	Equals
	StartsWith
	EndsWith
)

func (m MatchType) attr() string {
	switch m {
	case Equals:
		return "equals"
	case StartsWith:
		return "starts-with"
	case EndsWith:
		return "ends-with"
	}
	return "contains"
}

// Query is an addressbook-query (RFC 6352 section 8.6). A Query with no
// Props matches every card.
type Query struct {
	// Test combines Props: AnyOf (the zero value) or AllOf.
	Test Test
	// Props are the property filters.
	Props []PropFilter
	// Limit asks the server for at most this many cards (CR:limit). Zero
	// means no limit. Some servers ignore it and return every match
	// (Radicale 3.9, Cyrus 3.8).
	Limit int
}

// PropFilter matches a vCard property (RFC 6352 section 10.5.1).
type PropFilter struct {
	// Name is the property name, such as "EMAIL" or "FN".
	Name string
	// Test combines Matches and Params: AnyOf (the zero value) or AllOf.
	Test Test
	// IsNotDefined matches when the property is absent.
	IsNotDefined bool
	// Matches match the property's value.
	Matches []TextMatch
	// Params match its parameters.
	Params []ParamFilter
}

// ParamFilter matches a property parameter (RFC 6352 section 10.5.2).
type ParamFilter struct {
	// Name is the parameter name, such as "TYPE".
	Name string
	// IsNotDefined matches when the parameter is absent.
	IsNotDefined bool
	// Match, when not nil, matches the parameter's value.
	Match *TextMatch
}

// TextMatch compares text (RFC 6352 section 10.5.4).
type TextMatch struct {
	// Text is the text to compare with.
	Text string
	// Collation is "i;unicode-casemap", "i;ascii-casemap" or "i;octet".
	// Empty means the server's default, i;unicode-casemap.
	Collation string
	// MatchType is how to compare; the zero value is Contains.
	MatchType MatchType
	// Negate matches when the comparison fails.
	Negate bool
}

func writeTextMatch(w *davxml.Writer, m *TextMatch) {
	var attrs []string
	if m.Collation != "" {
		attrs = append(attrs, "collation", m.Collation)
	}
	if m.Negate {
		attrs = append(attrs, "negate-condition", "yes")
	}
	attrs = append(attrs, "match-type", m.MatchType.attr())
	w.Start(cardName("text-match"), attrs...)
	w.Text(m.Text)
	w.End()
}

func queryBody(q *Query) []byte {
	var f Query
	if q != nil {
		f = *q
	}
	var w davxml.Writer
	w.Start(cardName("addressbook-query"))
	w.Start(davxml.DAV("prop"))
	w.Empty(nameETag)
	w.Empty(nameData)
	w.End()
	w.Start(cardName("filter"), "test", f.Test.attr())
	for i := range f.Props {
		p := &f.Props[i]
		w.Start(cardName("prop-filter"), "name", strings.ToUpper(p.Name), "test", p.Test.attr())
		if p.IsNotDefined {
			w.Empty(cardName("is-not-defined"))
		} else {
			for j := range p.Matches {
				writeTextMatch(&w, &p.Matches[j])
			}
			for j := range p.Params {
				q := &p.Params[j]
				w.Start(cardName("param-filter"), "name", strings.ToUpper(q.Name))
				if q.IsNotDefined {
					w.Empty(cardName("is-not-defined"))
				} else if q.Match != nil {
					writeTextMatch(&w, q.Match)
				}
				w.End()
			}
		}
		w.End()
	}
	w.End()
	if f.Limit > 0 {
		w.Start(cardName("limit"))
		w.Elem(cardName("nresults"), strconv.Itoa(f.Limit))
		w.End()
	}
	w.End()
	return w.Bytes()
}

// Query returns the cards in address book book that match q, with their
// data. q may be nil for every card. When q has no Limit and the server
// cuts the answer short, it returns what came and an error matching
// webdav.ErrTruncated.
func (c *Client) Query(ctx context.Context, book string, q *Query) ([]*Object, error) {
	rs, err := c.dav.Report(ctx, book, webdav.Depth1, queryBody(q))
	if err != nil {
		return nil, err
	}
	if cutShort(rs) && (q == nil || q.Limit <= 0) {
		return c.objects(rs), fmt.Errorf("carddav: query %s: %w", book, webdav.ErrTruncated)
	}
	return c.objects(rs), nil
}
