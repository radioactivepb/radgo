// Package caldav is a CalDAV client (RFC 4791) on net/webdav and
// encoding/ics: it finds a user's calendars, creates them, reads and
// writes events, to-dos and journal entries, queries them by time range
// and text, and keeps a local copy in step with sync-collection.
//
// # Quick start
//
//	c, err := caldav.Discover(ctx, "me@example.com",
//		&webdav.Options{Username: "me@example.com", Password: appPassword}, nil)
//	homes, err := c.HomeSet(ctx)
//	cals, err := c.Calendars(ctx, homes[0])
//	objs, err := c.Query(ctx, cals[0].Path, &caldav.Query{Filter: caldav.CompFilter{
//		Comps: []caldav.CompFilter{{Name: "VEVENT", Start: from, End: to}},
//	}})
//	for _, o := range objs {
//		fmt.Println(o.Path, o.Data.Sub("VEVENT").Get("SUMMARY").Text())
//	}
//
// # Objects
//
// Each calendar object resource holds one VCALENDAR with one kind of
// component (VEVENT, VTODO or VJOURNAL) sharing one UID: a recurring
// event and its overrides, plus the VTIMEZONEs they use. Put refuses
// anything else with ErrInvalidObject (RFC 4791 section 4.1) rather than
// fixing it silently. A Put that returns no ETag is normal: the server
// changed the data (RFC 4791 section 5.3.4), so Get it again.
//
// Recurrences are expanded on the client with ics.Occurrences; the
// server-side expand and limit-recurrence-set options are not used, since
// support for them differs between servers.
//
// # Sync
//
// Sync returns the objects changed since a token, read with
// calendar-multiget in batches of Options.MultigetBatch, and the Paths
// of removed ones. On webdav.ErrSyncTokenInvalid, throw the token away
// and sync from "". On webdav.ErrNotDAV the server has no
// sync-collection: compare Calendar.CTag and the ETags from Query
// instead.
//
// # Not supported
//
// Scheduling (RFC 6638 inbox and outbox, iTIP and iMIP), free-busy
// queries, server-side expansion and ACLs beyond reading whether a
// calendar is read-only.
//
// # Concurrency
//
// A Client is safe for concurrent use.
//
// # Status
//
// Experimental: its objects are encoding/ics types, and that package is not
// Stable yet.
//
// Tried against Radicale 3.1.8 and 3.9.4,
// Xandikos 0.4.11, Cyrus IMAP 3.8.2 and SabreDAV 1.8.12 (which has no
// sync-collection, and fails a whole multiget with 404 when one of its
// paths is missing). Xandikos 0.2.10, as Ubuntu 24.04 ships it, is not
// good enough: it drops a new calendar's description, color and component
// set and answers 500 to some queries and to a bad sync token. Not tried
// against Nextcloud, Baikal, current SabreDAV (4.x), iCloud, Fastmail or
// Google; sync against any SabreDAV server is untested.
package caldav

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/encoding/ics"
	"git.radon.win/radon/radgo/radlib/net/webdav"
	"git.radon.win/radon/radgo/radlib/net/webdav/internal/davsync"
	"git.radon.win/radon/radgo/radlib/net/webdav/internal/davxml"
)

// DefaultMultigetBatch is the default number of hrefs in one
// calendar-multiget.
const DefaultMultigetBatch = 100

// ErrInvalidObject is returned by Put for a calendar that is not a valid
// calendar object resource: not a VCALENDAR, a METHOD property, no
// VEVENT, VTODO or VJOURNAL, more than one kind of them, or more than
// one UID (or none).
var ErrInvalidObject = errors.New("caldav: not a valid calendar object resource")

// Options configures a Client. A nil *Options means all defaults.
type Options struct {
	// ICS limits the parsing of calendar data. Nil means the ics
	// defaults.
	ICS *ics.Options
	// MultigetBatch is the most hrefs in one calendar-multiget. Zero
	// means DefaultMultigetBatch.
	MultigetBatch int
}

// Client is a CalDAV client. Create it with New or Discover. It is safe
// for concurrent use.
type Client struct {
	dav   *webdav.Client
	ics   *ics.Options
	batch int
}

// New returns a Client that talks through dav, whose endpoint is usually
// the server's DAV root or principal URL.
func New(dav *webdav.Client, opt *Options) *Client {
	c := &Client{dav: dav, batch: DefaultMultigetBatch}
	if opt != nil {
		if opt.ICS != nil {
			o := *opt.ICS
			c.ics = &o
		}
		if opt.MultigetBatch > 0 {
			c.batch = opt.MultigetBatch
		}
	}
	return c
}

// Discover finds the CalDAV server for input (a URL, an email address or
// a domain) with webdav.DiscoverService and returns a Client for it.
// opt configures the webdav.Client and copt this one; both may be nil.
func Discover(ctx context.Context, input string, opt *webdav.Options, copt *Options) (*Client, error) {
	dav, err := webdav.DiscoverService(ctx, "caldav", input, opt)
	if err != nil {
		return nil, err
	}
	return New(dav, copt), nil
}

// WebDAV returns the underlying webdav.Client.
func (c *Client) WebDAV() *webdav.Client { return c.dav }

func calName(local string) xml.Name { return xml.Name{Space: davxml.NSCalDAV, Local: local} }

var (
	nameHomeSet     = calName("calendar-home-set")
	nameDescription = calName("calendar-description")
	nameCompSet     = calName("supported-calendar-component-set")
	nameMaxSize     = calName("max-resource-size")
	nameTimezone    = calName("calendar-timezone")
	nameData        = calName("calendar-data")
	nameColor       = xml.Name{Space: davxml.NSApple, Local: "calendar-color"}
	nameCTag        = xml.Name{Space: davxml.NSCS, Local: "getctag"}
	namePrivs       = davxml.DAV("current-user-privilege-set")
	nameETag        = davxml.DAV("getetag")
)

// HomeSet returns the user's calendar home collections (RFC 4791
// section 6.2.1), found through the current-user-principal. Most
// servers have one. On iCloud it is on another host under the same
// registrable domain, which the webdav credential rule allows.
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
	return nil, fmt.Errorf("caldav: principal %s has no calendar-home-set: %w", principal, webdav.ErrNotFound)
}

// Calendar is one calendar collection.
type Calendar struct {
	// Path is the collection, in the form of webdav.Resource.Path.
	Path string
	// Name is DAV:displayname; Description is calendar-description.
	Name, Description string
	// Color is Apple's calendar-color, usually "#RRGGBB" or "#RRGGBBAA";
	// empty when not set.
	Color string
	// Components are the component types the calendar takes, such as
	// "VEVENT" and "VTODO"; nil when the server does not say (any).
	Components []string
	// CTag is CS:getctag, which changes whenever anything in the
	// calendar does; SyncToken is DAV:sync-token. Either may be empty.
	CTag, SyncToken string
	// ReadOnly reports that current-user-privilege-set grants no write
	// access to the calendar's content.
	ReadOnly bool
	// MaxResourceSize is the largest object the server accepts, in
	// bytes; zero when not stated.
	MaxResourceSize int64
	// TimeZone is the calendar's default VTIMEZONE (calendar-timezone);
	// nil when none.
	TimeZone *ics.Component
}

var calendarProps = []xml.Name{
	davxml.DAV("resourcetype"), davxml.DAV("displayname"), nameDescription, nameColor, nameCompSet,
	nameCTag, davxml.DAV("sync-token"), namePrivs, nameMaxSize, nameTimezone,
}

// Calendars lists the calendars in home, sorted by Path. Other members
// of home (inboxes, address books, plain collections) are left out.
func (c *Client) Calendars(ctx context.Context, home string) ([]*Calendar, error) {
	rs, err := c.dav.PropFind(ctx, home, webdav.Depth1, calendarProps)
	if err != nil {
		return nil, err
	}
	var out []*Calendar
	for _, r := range rs {
		if !hasType(r, calName("calendar")) {
			continue
		}
		k := &Calendar{Path: r.Path, Name: r.DisplayName}
		k.Description = text(r, nameDescription)
		k.Color = strings.TrimSpace(text(r, nameColor))
		k.CTag = strings.TrimSpace(text(r, nameCTag))
		k.SyncToken = strings.TrimSpace(text(r, davxml.DAV("sync-token")))
		if p := found(r, nameCompSet); p != nil {
			var v struct {
				Comps []struct {
					Name string `xml:"name,attr"`
				} `xml:"urn:ietf:params:xml:ns:caldav comp"`
			}
			if p.Decode(&v) == nil {
				for _, x := range v.Comps {
					k.Components = append(k.Components, strings.ToUpper(x.Name))
				}
			}
		}
		k.ReadOnly = readOnly(r)
		if n, err := strconv.ParseInt(strings.TrimSpace(text(r, nameMaxSize)), 10, 64); err == nil && n > 0 {
			k.MaxResourceSize = n
		}
		if tz := text(r, nameTimezone); strings.TrimSpace(tz) != "" {
			if cs, err := ics.Parse([]byte(tz), c.ics); err == nil && len(cs) > 0 {
				k.TimeZone = cs[0].Sub("VTIMEZONE")
			}
		}
		out = append(out, k)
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

// found returns the property if the server returned it with a 2xx status.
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
	// Value is self-contained XML, so its elements carry their
	// namespaces; write, write-content and all only occur as privileges.
	d := xml.NewDecoder(bytes.NewReader(p.Value))
	for {
		tok, err := d.Token()
		if err != nil {
			break
		}
		if s, ok := tok.(xml.StartElement); ok && s.Name.Space == davxml.NSDAV {
			switch s.Name.Local {
			case "write", "write-content", "all":
				return false
			}
		}
	}
	return true
}

// CreateCalendar creates calendar collection p with MKCALENDAR, setting
// cal's Name, Description, Color, Components and TimeZone where they are
// not empty; its other fields are ignored, and cal may be nil. It returns
// an error matching webdav.ErrExists when p exists.
//
// Servers may refuse a name (Cyrus 3.8 refuses non-ASCII letters and ".")
// or drop a property without saying so (Xandikos 0.2 keeps only the name):
// read the calendar back with Calendars to see what was kept.
func (c *Client) CreateCalendar(ctx context.Context, p string, cal *Calendar) error {
	var props []webdav.Prop
	if cal != nil {
		if cal.Name != "" {
			props = append(props, webdav.TextProp(davxml.DAV("displayname"), cal.Name))
		}
		if cal.Description != "" {
			props = append(props, webdav.TextProp(nameDescription, cal.Description))
		}
		if cal.Color != "" {
			props = append(props, webdav.TextProp(nameColor, cal.Color))
		}
		if len(cal.Components) > 0 {
			var b strings.Builder
			for _, n := range cal.Components {
				b.WriteString(`<comp xmlns="` + davxml.NSCalDAV + `" name="` + davxml.EscapeAttr(strings.ToUpper(n)) + `"/>`)
			}
			props = append(props, webdav.Prop{Name: nameCompSet, Value: []byte(b.String())})
		}
		if cal.TimeZone != nil {
			vc := ics.New("-//radgo//caldav//EN")
			vc.AddComponent(cal.TimeZone)
			b, err := vc.Bytes()
			if err != nil {
				return fmt.Errorf("caldav: time zone: %w", err)
			}
			props = append(props, webdav.TextProp(nameTimezone, string(b)))
		}
	}
	return c.dav.Mkcol(ctx, p, &webdav.MkcolOptions{Calendar: true, Props: props})
}

// Object is one calendar object resource.
type Object struct {
	// Path is the resource, in the form of webdav.Resource.Path.
	Path string
	// ETag is the resource's ETag; pass it as webdav.Conditions.IfMatch
	// to update safely.
	ETag string
	// Data is the VCALENDAR; nil when Err is set.
	Data *ics.Component
	// Err is set when the server's calendar data could not be parsed, or
	// (from Sync only) when the server did not return it.
	Err error
}

// ErrNoData is wrapped by Object.Err when Sync could not read a changed
// object.
var ErrNoData = errors.New("caldav: server returned no calendar data")

// Get reads the calendar object at p.
func (c *Client) Get(ctx context.Context, p string) (*Object, error) {
	body, res, err := c.dav.Get(ctx, p)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	o := &Object{Path: res.Path, ETag: res.ETag}
	o.Data, o.Err = c.parse(body)
	if o.Err != nil {
		return nil, fmt.Errorf("caldav: %s: %w", p, o.Err)
	}
	return o, nil
}

// parse reads one VCALENDAR, bounded by the ics limits.
func (c *Client) parse(r io.Reader) (*ics.Component, error) {
	d := ics.NewDecoder(r, c.ics)
	comp, err := d.Decode()
	if err != nil {
		if err == io.EOF {
			return nil, errors.New("no calendar data")
		}
		return nil, err
	}
	if comp.Name != "VCALENDAR" {
		return nil, fmt.Errorf("data is a %s, not a VCALENDAR", comp.Name)
	}
	return comp, nil
}

// Check reports whether cal can be stored as one calendar object
// resource, returning an error wrapping ErrInvalidObject if not.
func Check(cal *ics.Component) error {
	if cal == nil || cal.Name != "VCALENDAR" {
		return fmt.Errorf("%w: not a VCALENDAR", ErrInvalidObject)
	}
	if cal.Get("METHOD") != nil {
		return fmt.Errorf("%w: METHOD property (an iTIP message, not a stored object)", ErrInvalidObject)
	}
	kind, uid := "", ""
	for _, s := range cal.Components {
		switch s.Name {
		case "VEVENT", "VTODO", "VJOURNAL":
		default:
			continue
		}
		if kind != "" && s.Name != kind {
			return fmt.Errorf("%w: both %s and %s", ErrInvalidObject, kind, s.Name)
		}
		kind = s.Name
		u := s.Get("UID").Text()
		if u == "" {
			return fmt.Errorf("%w: %s without UID", ErrInvalidObject, s.Name)
		}
		if uid != "" && u != uid {
			return fmt.Errorf("%w: more than one UID", ErrInvalidObject)
		}
		uid = u
	}
	if kind == "" {
		return fmt.Errorf("%w: no VEVENT, VTODO or VJOURNAL", ErrInvalidObject)
	}
	return nil
}

// Put stores cal at p (usually "<calendar>/<UID>.ics") and returns the
// new ETag, or "" when the server sent none (it changed the data; Get it
// again). cond may be nil; use MustNotExist to create and IfMatch to
// update. cal must pass Check.
//
// A UID that another object of the calendar has is refused with a
// *webdav.StatusError whose Condition names it (usually
// {urn:ietf:params:xml:ns:caldav, no-uid-conflict}; the status differs
// between servers). Old Xandikos (0.2) says it in a
// *webdav.MultiStatusError instead. Not every server checks.
func (c *Client) Put(ctx context.Context, p string, cal *ics.Component, cond *webdav.Conditions) (string, error) {
	if err := Check(cal); err != nil {
		return "", err
	}
	b, err := cal.Bytes()
	if err != nil {
		return "", fmt.Errorf("caldav: %w", err)
	}
	o := &webdav.PutOptions{ContentType: "text/calendar; charset=utf-8"}
	if cond != nil {
		o.Cond = *cond
	}
	return c.dav.Put(ctx, p, bytes.NewReader(b), o)
}

// Delete removes the object (or calendar) at p. cond may be nil.
func (c *Client) Delete(ctx context.Context, p string, cond *webdav.Conditions) error {
	return c.dav.Delete(ctx, p, cond)
}

// objects turns REPORT results into Objects; members that are missing
// (404) or carry no calendar data are left out.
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
		o.Data, o.Err = c.parse(strings.NewReader(p.Text()))
		if o.Err != nil {
			o.Data = nil
		}
		out = append(out, o)
	}
	return out
}

// Multiget reads the objects at paths in calendar cal with
// calendar-multiget, in batches of Options.MultigetBatch. Paths that do
// not exist are left out of the result. A server that cuts the answer
// short gives what came and an error matching webdav.ErrTruncated.
func (c *Client) Multiget(ctx context.Context, cal string, paths []string) ([]*Object, error) {
	out, _, short, err := c.multiget(ctx, cal, paths)
	if err == nil && short {
		err = fmt.Errorf("caldav: multiget %s: %w", cal, webdav.ErrTruncated)
	}
	return out, err
}

// multiget is Multiget that also returns the paths the server answered
// 404 Not Found for, and reports whether an answer was cut short.
func (c *Client) multiget(ctx context.Context, cal string, paths []string) ([]*Object, map[string]bool, bool, error) {
	var out []*Object
	gone := map[string]bool{}
	short := false
	for len(paths) > 0 {
		n := min(c.batch, len(paths))
		batch := paths[:n]
		paths = paths[n:]
		var w davxml.Writer
		w.Start(calName("calendar-multiget"))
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
		rs, err := c.dav.Report(ctx, cal, webdav.Depth1, w.Bytes())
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

// href returns the href to put in a request body for reference p: the
// escaped path on the endpoint's origin, else the full URL.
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

// SyncResult is the outcome of Sync.
type SyncResult struct {
	// Token is the new sync token: keep it for the next Sync.
	Token string
	// Changed are the objects created or changed since the old token.
	Changed []*Object
	// Removed are the Paths of objects removed since the old token.
	Removed []string
}

// Sync returns the changes to calendar cal since token ("" for all
// objects): sync-collection for the changed hrefs, repeated while the
// server truncates, then calendar-multiget for their data. Each Path
// appears once, in Changed or Removed, in its final state. A server that
// truncates more than 1000 times in a row, or reports more than a million
// changes, gets an error wrapping webdav.ErrTooLarge. A changed object
// that the multiget answers 404 Not Found for is in Removed; one it does
// not return, or returns with another error status or without calendar
// data, is in Changed with Err wrapping ErrNoData. See the package doc
// for the other errors to expect.
func (c *Client) Sync(ctx context.Context, cal, token string) (*SyncResult, error) {
	changed, removed, tok, err := davsync.Collect(ctx, c.dav, cal, token)
	if err != nil {
		return nil, fmt.Errorf("caldav: %w", err)
	}
	res := &SyncResult{Token: tok, Removed: removed}
	// A change left out of a cut-short answer is reported with ErrNoData below.
	objs, gone, _, err := c.multiget(ctx, cal, changed)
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
			objs = append(objs, &Object{Path: p, Err: fmt.Errorf("caldav: %s: %w", p, ErrNoData)})
		}
	}
	res.Changed = objs
	return res, nil
}

// Query is a calendar-query (RFC 4791 section 7.8). The zero Filter
// matches every object in the calendar.
type Query struct {
	// Filter is the VCALENDAR comp-filter; its Name may be left empty.
	Filter CompFilter
}

// CompFilter matches a component (RFC 4791 section 9.7.1).
type CompFilter struct {
	// Name is the component name, such as "VEVENT".
	Name string
	// IsNotDefined matches when the component is absent.
	IsNotDefined bool
	// Start and End limit the component to those with an instance
	// overlapping [Start, End); a zero time leaves that side open. Both
	// zero means no time range.
	Start, End time.Time
	// Props must all match.
	Props []PropFilter
	// Comps must all match (nested components, such as VALARM).
	Comps []CompFilter
}

// PropFilter matches a property (RFC 4791 section 9.7.2).
type PropFilter struct {
	// Name is the property name, such as "SUMMARY".
	Name string
	// IsNotDefined matches when the property is absent.
	IsNotDefined bool
	// Start and End match a date-time property in [Start, End).
	Start, End time.Time
	// Match, when not nil, matches the property's text.
	Match *TextMatch
	// Params must all match.
	Params []ParamFilter
}

// ParamFilter matches a property parameter (RFC 4791 section 9.7.3).
type ParamFilter struct {
	// Name is the parameter name, such as "PARTSTAT".
	Name string
	// IsNotDefined matches when the parameter is absent.
	IsNotDefined bool
	// Match, when not nil, matches the parameter's value.
	Match *TextMatch
}

// TextMatch is a substring match (RFC 4791 section 9.7.5).
type TextMatch struct {
	// Text is the substring to look for.
	Text string
	// Collation is "i;ascii-casemap" (case-insensitive ASCII) or
	// "i;octet" (exact). Empty means the server's default,
	// i;ascii-casemap.
	Collation string
	// Negate matches when the text does not occur.
	Negate bool
}

func writeTimeRange(w *davxml.Writer, start, end time.Time) {
	if start.IsZero() && end.IsZero() {
		return
	}
	var attrs []string
	if !start.IsZero() {
		attrs = append(attrs, "start", ics.FormatDateTime(start))
	}
	if !end.IsZero() {
		attrs = append(attrs, "end", ics.FormatDateTime(end))
	}
	w.Empty(calName("time-range"), attrs...)
}

func writeTextMatch(w *davxml.Writer, m *TextMatch) {
	var attrs []string
	if m.Collation != "" {
		attrs = append(attrs, "collation", m.Collation)
	}
	if m.Negate {
		attrs = append(attrs, "negate-condition", "yes")
	}
	w.Start(calName("text-match"), attrs...)
	w.Text(m.Text)
	w.End()
}

func writeComp(w *davxml.Writer, f *CompFilter) {
	name := strings.ToUpper(f.Name)
	w.Start(calName("comp-filter"), "name", name)
	if f.IsNotDefined {
		w.Empty(calName("is-not-defined"))
		w.End()
		return
	}
	writeTimeRange(w, f.Start, f.End)
	for i := range f.Props {
		p := &f.Props[i]
		w.Start(calName("prop-filter"), "name", strings.ToUpper(p.Name))
		if p.IsNotDefined {
			w.Empty(calName("is-not-defined"))
		} else {
			writeTimeRange(w, p.Start, p.End)
			if p.Match != nil {
				writeTextMatch(w, p.Match)
			}
			for j := range p.Params {
				q := &p.Params[j]
				w.Start(calName("param-filter"), "name", strings.ToUpper(q.Name))
				if q.IsNotDefined {
					w.Empty(calName("is-not-defined"))
				} else if q.Match != nil {
					writeTextMatch(w, q.Match)
				}
				w.End()
			}
		}
		w.End()
	}
	for i := range f.Comps {
		writeComp(w, &f.Comps[i])
	}
	w.End()
}

// queryBody builds the calendar-query document.
func queryBody(q *Query) []byte {
	f := Query{}
	if q != nil {
		f = *q
	}
	if f.Filter.Name == "" {
		f.Filter.Name = "VCALENDAR"
	}
	var w davxml.Writer
	w.Start(calName("calendar-query"))
	w.Start(davxml.DAV("prop"))
	w.Empty(nameETag)
	w.Empty(nameData)
	w.End()
	w.Start(calName("filter"))
	writeComp(&w, &f.Filter)
	w.End()
	w.End()
	return w.Bytes()
}

// Query returns the objects in calendar cal that match q, with their
// data. q may be nil for every object. A server that cuts the answer short
// gives what came and an error matching webdav.ErrTruncated.
func (c *Client) Query(ctx context.Context, cal string, q *Query) ([]*Object, error) {
	rs, err := c.dav.Report(ctx, cal, webdav.Depth1, queryBody(q))
	if err != nil {
		return nil, err
	}
	if cutShort(rs) {
		return c.objects(rs), fmt.Errorf("caldav: query %s: %w", cal, webdav.ErrTruncated)
	}
	return c.objects(rs), nil
}
