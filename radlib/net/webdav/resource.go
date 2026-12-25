package webdav

import (
	"bytes"
	"encoding/xml"
	"io/fs"
	"net/url"
	"path"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/net/webdav/internal/davxml"
)

// Prop is one WebDAV property, as the server returned it or as a
// PropPatch sets it.
type Prop struct {
	// Name is the property's name, such as {DAV:, getetag}.
	Name xml.Name
	// StatusCode is the HTTP status of the property's DAV:propstat: 200
	// when found, 404 when the server does not have it. Zero in a Prop
	// built for PropPatch, and when the server sent no status.
	StatusCode int
	// Value is the property's content as XML. In a returned Prop it is
	// re-encoded from what the server sent so it stands alone: each
	// element declares its namespace with xmlns, and text is escaped. In
	// a Prop given to PropPatch it is written into the request as it is,
	// so it must be well-formed XML content (use TextProp for text).
	Value []byte
}

// TextProp returns a Prop named name whose value is the text s, escaped.
func TextProp(name xml.Name, s string) Prop {
	return Prop{Name: name, Value: []byte(davxml.EscapeText(s))}
}

// Text returns the character data in Value, with entities decoded and
// nested elements' text included. A nil Prop returns "".
func (p *Prop) Text() string {
	if p == nil {
		return ""
	}
	return charData(p.Value)
}

// Decode unmarshals the property, as the element Name with Value as its
// content, into v with encoding/xml.Unmarshal.
func (p *Prop) Decode(v any) error {
	var b bytes.Buffer
	b.WriteString("<" + p.Name.Local + ` xmlns="` + davxml.EscapeAttr(p.Name.Space) + `">`)
	b.Write(p.Value)
	b.WriteString("</" + p.Name.Local + ">")
	return xml.Unmarshal(b.Bytes(), v)
}

// Resource is one member of a PROPFIND or REPORT answer, or the headers
// of a GET.
type Resource struct {
	// Path is the reference the Client accepts back: the decoded absolute
	// path when the resource is on the endpoint's origin, otherwise the
	// full URL. A collection's Path ends in "/".
	Path string
	// Href is the href as the server sent it.
	Href string
	// StatusCode is the response's own HTTP status when the server gave
	// one instead of per-property statuses, such as 404 for a missing
	// member of a multiget; zero otherwise.
	StatusCode int
	// Collection reports whether DAV:resourcetype holds DAV:collection.
	Collection bool
	// Types are the elements inside DAV:resourcetype, such as
	// {DAV:, collection} and {urn:ietf:params:xml:ns:caldav, calendar}.
	Types []xml.Name
	// Size is DAV:getcontentlength in bytes, or -1 when unknown.
	Size int64
	// Modified is DAV:getlastmodified; zero when unknown.
	Modified time.Time
	// ETag is DAV:getetag as sent, quotes and any W/ prefix kept; empty
	// when unknown.
	ETag string
	// ContentType is DAV:getcontenttype; empty when unknown.
	ContentType string
	// DisplayName is DAV:displayname; empty when unknown.
	DisplayName string
	// Props holds every property returned, found (StatusCode 200) or not.
	Props []Prop

	c    *Client
	base *url.URL // the URL the answer came from, for hrefs in properties
}

// Prop returns the property called name, or nil if the server did not
// return it.
func (r *Resource) Prop(name xml.Name) *Prop {
	for i := range r.Props {
		if r.Props[i].Name == name {
			return &r.Props[i]
		}
	}
	return nil
}

// Hrefs returns the DAV:href values inside the property called name
// (such as {DAV:, current-user-principal}), resolved and in the form of
// Resource.Path. Hrefs on an origin the Client would not send
// credentials to are left out. It returns nil when the property is
// missing or not found.
func (r *Resource) Hrefs(name xml.Name) []string {
	p := r.Prop(name)
	if p == nil || (p.StatusCode != 0 && p.StatusCode != 200) || r.c == nil || r.base == nil {
		return nil
	}
	var out []string
	for _, h := range hrefsIn(p.Value) {
		if u, ok := r.c.resolveHref(r.base, h); ok {
			out = append(out, r.c.refOf(u))
		}
	}
	return out
}

// Info returns r as an fs.FileInfo: Name is the last path segment,
// Size is r.Size (0 when unknown), Mode is fs.ModeDir|0555 for a
// collection and 0444 otherwise, and Sys returns r.
func (r *Resource) Info() fs.FileInfo { return fileInfo{r} }

type fileInfo struct{ r *Resource }

func (fi fileInfo) Name() string {
	p := r2path(fi.r.Path)
	p = strings.TrimSuffix(p, "/")
	if p == "" {
		return "/"
	}
	return path.Base(p)
}

func r2path(p string) string {
	if u, err := url.Parse(p); err == nil && u.IsAbs() {
		return u.Path
	}
	return p
}

func (fi fileInfo) Size() int64 {
	if fi.r.Size < 0 {
		return 0
	}
	return fi.r.Size
}

func (fi fileInfo) Mode() fs.FileMode {
	if fi.r.Collection {
		return fs.ModeDir | 0o555
	}
	return 0o444
}

func (fi fileInfo) ModTime() time.Time { return fi.r.Modified }
func (fi fileInfo) IsDir() bool        { return fi.r.Collection }
func (fi fileInfo) Sys() any           { return fi.r }
