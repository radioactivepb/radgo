package webdav

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"git.radon.win/radon/radgo/radlib/net/webdav/internal/davxml"
)

// Depth is the Depth header of PROPFIND, REPORT, COPY and LOCK.
type Depth int

// Depth values. PropFind accepts only Depth0 and Depth1; Report sends any.
const (
	Depth0        Depth = 0
	Depth1        Depth = 1
	DepthInfinity Depth = -1
)

func (d Depth) header() string {
	switch d {
	case Depth0:
		return "0"
	case Depth1:
		return "1"
	}
	return "infinity"
}

// Conditions are the preconditions of a write. The zero value means
// none.
//
// The server enforces them, and not every server does: nginx's dav module
// (1.24) ignores IfMatch and IfNoneMatch.
type Conditions struct {
	// IfMatch is an ETag, as Resource.ETag or Put returned it (quotes
	// kept): the write happens only if the resource still has it. A weak
	// ETag (W/"...") never matches (RFC 9110 If-Match uses strong
	// comparison). Apache gives one for about a second after a write; Stat
	// again later for the strong one.
	IfMatch string
	// IfNoneMatch makes the write happen only if nothing exists at the
	// path yet (If-None-Match: *), so a create never overwrites.
	//
	// Experimental: it may be renamed MustNotExist, as a conditional GET
	// wants IfNoneMatch to be an ETag.
	IfNoneMatch bool
	// LockToken is a token from Lock, sent in an If header so a locked
	// resource can be written.
	LockToken string
	// LockPath is the Lock.Path of LockToken, needed when the lock is on
	// another resource than the request's: a member of a locked collection
	// (Apache refuses a new one without), or the destination of Copy or
	// Move. Empty means the request's own resource.
	LockPath string
}

// setConditions adds the header fields of cond, which may be nil, to h.
func (c *Client) setConditions(h http.Header, cond *Conditions) error {
	if cond == nil {
		return nil
	}
	if cond.IfMatch != "" {
		h.Set("If-Match", cond.IfMatch)
	}
	if cond.IfNoneMatch {
		h.Set("If-None-Match", "*")
	}
	if cond.LockToken != "" {
		t := cond.LockToken
		if !strings.HasPrefix(t, "<") {
			t = "<" + t + ">"
		}
		list := "(" + t + ")"
		if cond.LockPath != "" {
			u, err := c.url(cond.LockPath)
			if err != nil {
				return err
			}
			list = "<" + u.String() + "> " + list
		}
		h.Set("If", list)
	}
	return nil
}

// stdProps are the properties Stat, List and the FS ask for.
var stdProps = []xml.Name{
	davxml.DAV("resourcetype"), davxml.DAV("getcontentlength"), davxml.DAV("getlastmodified"),
	davxml.DAV("getetag"), davxml.DAV("getcontenttype"), davxml.DAV("displayname"),
}

const xmlContentType = `application/xml; charset="utf-8"`

// request builds a request for ref with an optional XML body.
func (c *Client) request(ctx context.Context, method, ref string, body []byte) (*http.Request, error) {
	u, err := c.url(ref)
	if err != nil {
		return nil, err
	}
	var r io.Reader
	if body != nil {
		r = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), r)
	if err != nil {
		return nil, fmt.Errorf("webdav: %s %s: %w", method, ref, err)
	}
	req.URL = u // keep RawPath exactly
	if body != nil {
		req.Header.Set("Content-Type", xmlContentType)
	}
	return req, nil
}

// statusError reads up to 64 KiB of resp's body for a DAV:error
// condition, closes it and returns the *StatusError.
func statusError(resp *http.Response, method, ref string) *StatusError {
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	resp.Body.Close()
	return newStatusError(resp.StatusCode, b, method, ref)
}

// newStatusError is the *StatusError for status code with the body b.
func newStatusError(code int, b []byte, method, ref string) *StatusError {
	e := &StatusError{Method: method, Path: ref, StatusCode: code}
	if len(b) > 0 {
		e.Condition = parseErrorBody(b)
		if len(b) > 1024 {
			b = b[:1024]
		}
		e.Body = strings.ToValidUTF8(string(b), "\uFFFD")
	}
	return e
}

// multi sends an XML request that should answer 207 and parses it.
// base is the URL the answer came from (after redirects); it is also
// set when the error is a *StatusError.
func (c *Client) multi(ctx context.Context, method, ref string, depth string, body []byte, hdr http.Header) (*multistatus, *url.URL, error) {
	req, err := c.request(ctx, method, ref, body)
	if err != nil {
		return nil, nil, err
	}
	if depth != "" {
		req.Header.Set("Depth", depth)
	}
	for k, v := range hdr {
		req.Header[k] = v
	}
	resp, err := c.send(ctx, req)
	if err != nil {
		return nil, nil, err
	}
	if resp.StatusCode != http.StatusMultiStatus {
		if resp.StatusCode/100 == 2 {
			drain(resp)
			return nil, nil, fmt.Errorf("webdav: %s %s: %w (status %d, not 207)", method, ref, ErrNotDAV, resp.StatusCode)
		}
		return nil, resp.Request.URL, statusError(resp, method, ref)
	}
	defer resp.Body.Close()
	ms, err := parseMultistatus(resp.Body, &c.lim)
	if err != nil {
		return nil, nil, fmt.Errorf("webdav: %s %s: %w", method, ref, err)
	}
	return ms, resp.Request.URL, nil
}

// resources turns a multistatus into Resources, dropping members on
// origins the Client does not trust. It returns ErrBadResponse when the
// answer had members and none could be used.
func (c *Client) resources(ms *multistatus, base *url.URL) ([]*Resource, error) {
	out := make([]*Resource, 0, len(ms.responses))
	for _, resp := range ms.responses {
		std := Resource{StatusCode: resp.status, Size: -1, Props: resp.props, c: c, base: base}
		fillStd(&std) // once per response, however many hrefs it has
		for _, href := range resp.hrefs {
			u, ok := c.resolveHref(base, href)
			if !ok {
				continue
			}
			r := new(Resource)
			*r = std
			r.Href = href
			r.Path = c.refOf(u)
			if r.Collection && !strings.HasSuffix(r.Path, "/") {
				r.Path += "/"
			}
			out = append(out, r)
		}
	}
	if len(out) == 0 && len(ms.responses) > 0 {
		return nil, fmt.Errorf("webdav: %w: no usable href in the answer", ErrBadResponse)
	}
	return out, nil
}

func fillStd(r *Resource) {
	for i := range r.Props {
		p := &r.Props[i]
		if p.Name.Space != NS || (p.StatusCode != 0 && p.StatusCode/100 != 2) {
			continue
		}
		switch p.Name.Local {
		case "resourcetype":
			r.Types = childNames(p.Value)
			for _, t := range r.Types {
				if isDAV(t, "collection") {
					r.Collection = true
				}
			}
		case "getcontentlength":
			if n, err := strconv.ParseInt(strings.TrimSpace(p.Text()), 10, 64); err == nil && n >= 0 {
				r.Size = n
			}
		case "getlastmodified":
			if t, err := http.ParseTime(strings.TrimSpace(p.Text())); err == nil {
				r.Modified = t
			}
		case "getetag":
			r.ETag = strings.TrimSpace(p.Text())
		case "getcontenttype":
			r.ContentType = strings.TrimSpace(p.Text())
		case "displayname":
			r.DisplayName = p.Text()
		}
	}
}

func propfindBody(props []xml.Name) []byte {
	var w davxml.Writer
	w.Start(davxml.DAV("propfind"))
	if props == nil {
		w.Empty(davxml.DAV("allprop"))
	} else {
		w.Start(davxml.DAV("prop"))
		for _, p := range props {
			w.Empty(p)
		}
		w.End()
	}
	w.End()
	return w.Bytes()
}

func trimSlash(p string) string { return strings.TrimSuffix(p, "/") }

// Stat returns the resource at p with the standard properties
// (resourcetype, getcontentlength, getlastmodified, getetag,
// getcontenttype, displayname), using PROPFIND with Depth 0.
func (c *Client) Stat(ctx context.Context, p string) (*Resource, error) {
	ms, base, err := c.multi(ctx, "PROPFIND", p, "0", propfindBody(stdProps), nil)
	if err != nil {
		return nil, err
	}
	rs, err := c.resources(ms, base)
	if err != nil {
		return nil, err
	}
	self := trimSlash(c.refOf(base))
	var found *Resource
	for _, r := range rs {
		if trimSlash(r.Path) == self {
			found = r
			break
		}
	}
	if found == nil && len(rs) == 1 {
		// A lone entry under another spelling of the same path is the
		// resource; one on another origin is not.
		if u, err := c.url(rs[0].Path); err == nil && sameOrigin(u, base) {
			found = rs[0]
		}
	}
	if found != nil {
		if found.StatusCode != 0 && found.StatusCode/100 != 2 {
			return nil, &StatusError{Method: "PROPFIND", Path: p, StatusCode: found.StatusCode}
		}
		return found, nil
	}
	return nil, fmt.Errorf("webdav: PROPFIND %s: %w: no entry for the resource itself", p, ErrBadResponse)
}

// List returns the members of the collection p with the standard
// properties (as Stat), using PROPFIND with Depth 1. The collection
// itself is left out, whatever form of its href the server used, and so
// are members whose own status is not 2xx. The result is sorted by Path.
func (c *Client) List(ctx context.Context, p string) ([]*Resource, error) {
	ms, base, err := c.multi(ctx, "PROPFIND", p, "1", propfindBody(stdProps), nil)
	if err != nil {
		return nil, err
	}
	rs, err := c.resources(ms, base)
	if err != nil {
		return nil, err
	}
	if err := c.selfError(rs, base, p); err != nil {
		return nil, err
	}
	self := trimSlash(c.refOf(base))
	out := rs[:0]
	for _, r := range rs {
		if trimSlash(r.Path) != self && (r.StatusCode == 0 || r.StatusCode/100 == 2) {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

// PropFind sends PROPFIND with depth d (Depth0 or Depth1) for the
// properties props, or for all properties (DAV:allprop) when props is
// nil. Each Resource has the standard fields filled from whatever
// standard properties came back. The answer may include p itself; when p
// is missing the error matches ErrNotFound.
func (c *Client) PropFind(ctx context.Context, p string, d Depth, props []xml.Name) ([]*Resource, error) {
	if d != Depth0 && d != Depth1 {
		return nil, errors.New("webdav: PropFind depth must be Depth0 or Depth1")
	}
	ms, base, err := c.multi(ctx, "PROPFIND", p, d.header(), propfindBody(props), nil)
	if err != nil {
		return nil, err
	}
	rs, err := c.resources(ms, base)
	if err != nil {
		return nil, err
	}
	if err := c.selfError(rs, base, p); err != nil {
		return nil, err
	}
	return rs, nil
}

// selfError returns an error when the answer to a PROPFIND of p gives p
// itself a status that is not 2xx: Cyrus answers a missing resource with
// 207 and a 404 inside.
func (c *Client) selfError(rs []*Resource, base *url.URL, p string) error {
	self := trimSlash(c.refOf(base))
	for _, r := range rs {
		if trimSlash(r.Path) == self && r.StatusCode != 0 && r.StatusCode/100 != 2 {
			return &StatusError{Method: "PROPFIND", Path: p, StatusCode: r.StatusCode}
		}
	}
	return nil
}

// PropPatch sets the properties in set and removes those named in
// remove, in one PROPPATCH. The server applies all or none. When it
// refuses any, the error is a *MultiStatusError naming each property and
// its status (424 Failed Dependency for the ones that would have
// worked). cond may be nil; it holds the lock token of a locked p.
func (c *Client) PropPatch(ctx context.Context, p string, set []Prop, remove []xml.Name, cond *Conditions) error {
	var w davxml.Writer
	w.Start(davxml.DAV("propertyupdate"))
	if len(set) > 0 {
		w.Start(davxml.DAV("set"))
		w.Start(davxml.DAV("prop"))
		for _, pr := range set {
			w.Start(pr.Name)
			w.Raw(pr.Value)
			w.End()
		}
		w.End()
		w.End()
	}
	if len(remove) > 0 {
		w.Start(davxml.DAV("remove"))
		w.Start(davxml.DAV("prop"))
		for _, n := range remove {
			w.Empty(n)
		}
		w.End()
		w.End()
	}
	w.End()
	hdr := http.Header{}
	if err := c.setConditions(hdr, cond); err != nil {
		return err
	}
	return c.writeMulti(ctx, "PROPPATCH", p, "", w.Bytes(), hdr, []int{200, 204})
}

// writeMulti sends a request whose success is one of ok or a 207 in
// which every entry is 2xx; a 207 with failures becomes a
// *MultiStatusError.
func (c *Client) writeMulti(ctx context.Context, method, ref, depth string, body []byte, hdr http.Header, ok []int) error {
	req, err := c.request(ctx, method, ref, body)
	if err != nil {
		return err
	}
	if depth != "" {
		req.Header.Set("Depth", depth)
	}
	for k, v := range hdr {
		req.Header[k] = v
	}
	resp, err := c.send(ctx, req)
	if err != nil {
		return err
	}
	if list := hdr.Get("If"); resp.StatusCode == http.StatusFailedDependency && (method == http.MethodDelete || method == "MOVE") && strings.HasPrefix(list, "(") {
		// Apache holds an untagged list against the parent collection too,
		// and so refuses to delete or move a locked file with its token,
		// changing nothing. Tagged with the file it works. It is not sent
		// tagged first: nginx knows a tag only unescaped.
		drain(resp)
		h := hdr.Clone()
		h.Set("If", "<"+req.URL.String()+"> "+list)
		return c.writeMulti(ctx, method, ref, depth, body, h, ok)
	}
	if resp.StatusCode == http.StatusConflict && (method == "MKCOL" || method == "MKCALENDAR") && !strings.HasSuffix(ref, "/") {
		se := statusError(resp, method, ref)
		if se.Condition.Local != "" {
			return se
		}
		// nginx wants the final "/" of a collection. It is not sent first,
		// because Apache answers 400, not 405, to it over a file.
		return c.writeMulti(ctx, method, ref+"/", depth, body, hdr, ok)
	}
	for _, code := range ok {
		if resp.StatusCode == code {
			drain(resp)
			return nil
		}
	}
	if resp.StatusCode == http.StatusMultiStatus {
		defer resp.Body.Close()
		ms, err := parseMultistatus(resp.Body, &c.lim)
		if err != nil {
			return fmt.Errorf("webdav: %s %s: %w", method, ref, err)
		}
		return c.failed(ms, resp.Request.URL, method, ref)
	}
	return c.failure(resp, method, ref)
}

// failure returns the error of resp, an answer that is not a success, and
// closes its body: a *MultiStatusError when a 207 or 424 answer names what
// failed (Apache does so for a locked member or parent), else a
// *StatusError.
func (c *Client) failure(resp *http.Response, method, ref string) error {
	if resp.StatusCode != http.StatusMultiStatus && resp.StatusCode != http.StatusFailedDependency {
		return statusError(resp, method, ref)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(&countReader{r: resp.Body, n: c.lim.body})
	if err != nil {
		return fmt.Errorf("webdav: %s %s: %w", method, ref, err)
	}
	if ms, err := parseMultistatus(bytes.NewReader(b), &c.lim); err == nil {
		if err := c.failed(ms, resp.Request.URL, method, ref); err != nil {
			return err
		}
	}
	return newStatusError(resp.StatusCode, b[:min(len(b), 64<<10)], method, ref)
}

// failed returns a *MultiStatusError for the entries of ms whose status is
// not 2xx, or nil when there are none.
func (c *Client) failed(ms *multistatus, base *url.URL, method, ref string) error {
	me := &MultiStatusError{Method: method, Path: ref}
	max := c.lim.responses
	for _, r := range ms.responses {
		for _, h := range r.hrefs {
			path := ""
			if u, ok := c.resolveHref(base, h); ok {
				path = c.refOf(u)
			}
			if r.status != 0 && r.status/100 != 2 {
				me.Failed = append(me.Failed, PathStatus{Path: path, Href: h, StatusCode: r.status, Condition: r.cond, Description: r.desc})
			}
			for i, pr := range r.props {
				if pr.StatusCode != 0 && pr.StatusCode/100 != 2 {
					cond, desc := r.pcond[i], r.pdesc[i]
					if cond.Local == "" {
						cond = r.cond
					}
					if desc == "" {
						desc = r.desc
					}
					me.Failed = append(me.Failed, PathStatus{Path: path, Href: h, Prop: pr.Name, StatusCode: pr.StatusCode, Condition: cond, Description: desc})
				}
			}
			if max >= 0 && len(me.Failed) > max {
				return fmt.Errorf("webdav: %s %s: %w: more than %d failed entries", method, ref, ErrTooLarge, max)
			}
		}
	}
	if len(me.Failed) == 0 {
		return nil
	}
	return me
}

// MkcolOptions are the optional parts of Mkcol.
type MkcolOptions struct {
	// Props are set on the new collection in the same request (RFC 5689
	// extended MKCOL). Include a DAV:resourcetype property to make a
	// special collection, such as a CardDAV address book. Nil means a
	// plain MKCOL with no body.
	Props []Prop
	// Calendar sends MKCALENDAR (RFC 4791 section 5.3.1) instead of MKCOL,
	// with Props in its body; leave DAV:resourcetype out.
	//
	// Experimental: it is there for net/webdav/caldav, which is Experimental.
	Calendar bool
	// Cond are preconditions, such as the token of a locked parent
	// collection with its LockPath.
	Cond Conditions
}

// Mkdir creates the collection p with MKCOL. It returns an error
// matching ErrExists when something is there already, and ErrNotFound
// when the parent collection is missing.
func (c *Client) Mkdir(ctx context.Context, p string) error {
	return c.Mkcol(ctx, p, nil)
}

// Mkcol creates the collection p with MKCOL or MKCALENDAR, setting
// properties in the same request. Errors as Mkdir; a server that refuses
// one of the properties returns a *MultiStatusError or a *StatusError.
func (c *Client) Mkcol(ctx context.Context, p string, opt *MkcolOptions) error {
	var o MkcolOptions
	if opt != nil {
		o = *opt
	}
	method := "MKCOL"
	if o.Calendar {
		method = "MKCALENDAR"
	}
	var body []byte
	// Without properties no body is sent: Cyrus 3.8 fails on an empty
	// mkcalendar element.
	if len(o.Props) > 0 {
		var w davxml.Writer
		if o.Calendar {
			w.Start(xml.Name{Space: davxml.NSCalDAV, Local: "mkcalendar"})
		} else {
			w.Start(davxml.DAV("mkcol"))
		}
		w.Start(davxml.DAV("set"))
		w.Start(davxml.DAV("prop"))
		for _, pr := range o.Props {
			w.Start(pr.Name)
			w.Raw(pr.Value)
			w.End()
		}
		w.End()
		w.End()
		w.End()
		body = w.Bytes()
	}
	hdr := http.Header{}
	if err := c.setConditions(hdr, &o.Cond); err != nil {
		return err
	}
	return c.writeMulti(ctx, method, p, "", body, hdr, []int{200, 201, 204})
}

// Get starts downloading p. The Resource holds what the response headers
// say: Path, ETag, Size (-1 when unknown), Modified and ContentType.
// The caller closes the body; ctx bounds the whole download. The resource
// is asked for as stored (Accept-Encoding: identity): a compressed answer
// has another ETag (Apache appends "-gzip") that If-Match would refuse.
//
// Experimental: it may take options, such as for a conditional GET.
func (c *Client) Get(ctx context.Context, p string) (io.ReadCloser, *Resource, error) {
	req, err := c.request(ctx, http.MethodGet, p, nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Accept-Encoding", "identity")
	resp, err := c.send(ctx, req)
	if err != nil {
		return nil, nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, nil, statusError(resp, http.MethodGet, p)
	}
	return resp.Body, c.headerResource(resp), nil
}

func (c *Client) headerResource(resp *http.Response) *Resource {
	r := &Resource{
		Path:        c.refOf(resp.Request.URL),
		Href:        resp.Request.URL.String(),
		Size:        resp.ContentLength,
		ETag:        resp.Header.Get("ETag"),
		ContentType: resp.Header.Get("Content-Type"),
		c:           c,
		base:        resp.Request.URL,
	}
	if t, err := http.ParseTime(resp.Header.Get("Last-Modified")); err == nil {
		r.Modified = t
	}
	return r
}

// GetRange reads n bytes of p from byte offset off (n <= 0: to the end)
// with a Range request. A non-empty etag, as Resource.ETag has it, makes a
// resource that changed fail with ErrPreconditionFailed: it is sent as
// If-Match and compared with the ETag of the answer, because some servers
// (Radicale, Xandikos) ignore If-Match on GET. A weak ETag, as Apache
// gives for a file just written, cannot be sent and is only compared. It
// returns ErrNoRange when the server sends the whole resource instead, and
// a *StatusError with status 416 when off is at or past the end. The
// caller closes the body.
//
// Experimental: its arguments may move into options, and n == 0 may come
// to mean no bytes.
func (c *Client) GetRange(ctx context.Context, p string, off, n int64, etag string) (io.ReadCloser, error) {
	rc, _, err := c.getRange(ctx, p, off, n, etag, weakETag(etag))
	return rc, err
}

func weakETag(etag string) bool { return strings.HasPrefix(etag, "W/") }

// opaqueETag is etag without W/ and quotes, for comparing: WsgiDAV sends
// getetag without the quotes of its ETag header.
func opaqueETag(etag string) string {
	return strings.Trim(strings.TrimPrefix(etag, "W/"), `"`)
}

// ifMatch sends etag as If-Match. A weak one would never match.
func ifMatch(h http.Header, etag string) {
	if etag != "" && !weakETag(etag) {
		h.Set("If-Match", etag)
	}
}

// changed returns an error matching ErrPreconditionFailed when the answer
// to a GET of p is of another version than etag. An answer without an
// ETag is refused only if need is true: GetRange needs one for a weak
// etag, which it can only compare.
func changed(resp *http.Response, p, etag string, need bool) error {
	got := resp.Header.Get("ETag")
	if etag == "" || got == "" && !need || got != "" && opaqueETag(got) == opaqueETag(etag) {
		return nil
	}
	drain(resp)
	return fmt.Errorf("webdav: GET %s: %w: ETag %s, not %s", p, ErrPreconditionFailed, printable(got), printable(etag))
}

// getRange is GetRange that also returns the answer's ETag, with need as
// changed takes it.
func (c *Client) getRange(ctx context.Context, p string, off, n int64, etag string, need bool) (io.ReadCloser, string, error) {
	if off < 0 {
		return nil, "", errors.New("webdav: GetRange: negative offset")
	}
	req, err := c.request(ctx, http.MethodGet, p, nil)
	if err != nil {
		return nil, "", err
	}
	if n > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", off, off+n-1))
	} else {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", off))
	}
	req.Header.Set("Accept-Encoding", "identity")
	ifMatch(req.Header, etag)
	resp, err := c.send(ctx, req)
	if err != nil {
		return nil, "", err
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		return nil, "", statusError(resp, http.MethodGet, p)
	}
	if err := changed(resp, p, etag, need); err != nil {
		return nil, "", err
	}
	if resp.StatusCode == http.StatusOK {
		drain(resp)
		return nil, "", fmt.Errorf("webdav: GET %s: %w", p, ErrNoRange)
	}
	start, ok := contentRangeStart(resp.Header.Get("Content-Range"))
	if !ok || start != off {
		drain(resp)
		return nil, "", fmt.Errorf("webdav: GET %s: %w: Content-Range %q for offset %d", p, ErrBadResponse, resp.Header.Get("Content-Range"), off)
	}
	got := resp.Header.Get("ETag")
	if n > 0 {
		return readCloser{io.LimitReader(resp.Body, n), resp.Body}, got, nil
	}
	return resp.Body, got, nil
}

type readCloser struct {
	io.Reader
	io.Closer
}

// contentRangeStart reads the first byte position of "bytes a-b/len".
func contentRangeStart(s string) (int64, bool) {
	s, ok := strings.CutPrefix(strings.TrimSpace(s), "bytes ")
	if !ok {
		return 0, false
	}
	a, _, ok := strings.Cut(strings.TrimSpace(s), "-")
	if !ok {
		return 0, false
	}
	n, err := strconv.ParseInt(a, 10, 64)
	return n, err == nil && n >= 0
}

// PutOptions are the optional parts of Put.
type PutOptions struct {
	// ContentType is the Content-Type to send. Empty means none.
	ContentType string
	// Size is the body length in bytes. Zero means unknown, unless the
	// body is a *bytes.Buffer, *bytes.Reader or *strings.Reader, whose
	// length is used; an unknown length is sent chunked, which some
	// servers refuse.
	Size int64
	// Cond are the preconditions, such as IfMatch for a safe update or
	// IfNoneMatch for a create.
	Cond Conditions
}

// Put uploads body to p, creating or replacing it. It returns the new
// ETag, or "" when the server sent none (it may have changed the data;
// Stat or Get to learn the ETag). A nil body uploads an empty resource.
// Put does not close body. When body is not one of the types PutOptions.Size
// names, a redirect cannot be followed and comes back as a *StatusError.
func (c *Client) Put(ctx context.Context, p string, body io.Reader, opt *PutOptions) (string, error) {
	var o PutOptions
	if opt != nil {
		o = *opt
	}
	u, err := c.url(p)
	if err != nil {
		return "", err
	}
	switch body.(type) {
	case nil, *bytes.Buffer, *bytes.Reader, *strings.Reader:
	default:
		body = struct{ io.Reader }{body} // keep net/http from closing it
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, u.String(), body)
	if err != nil {
		return "", fmt.Errorf("webdav: PUT %s: %w", p, err)
	}
	req.URL = u
	if body == nil {
		req.Body, req.ContentLength = http.NoBody, 0
		req.GetBody = func() (io.ReadCloser, error) { return http.NoBody, nil }
	} else if o.Size > 0 {
		req.ContentLength = o.Size
	}
	if o.ContentType != "" {
		req.Header.Set("Content-Type", o.ContentType)
	}
	if err := c.setConditions(req.Header, &o.Cond); err != nil {
		closeBody(req)
		return "", err
	}
	resp, err := c.send(ctx, req)
	if err != nil {
		return "", err
	}
	switch resp.StatusCode {
	case http.StatusOK, http.StatusCreated, http.StatusNoContent:
		drain(resp)
		return resp.Header.Get("ETag"), nil
	}
	return "", c.failure(resp, http.MethodPut, p)
}

// Delete removes p; a collection is removed with all its members. cond
// may be nil. When some members could not be removed the error is a
// *MultiStatusError naming them.
func (c *Client) Delete(ctx context.Context, p string, cond *Conditions) error {
	hdr := http.Header{}
	if err := c.setConditions(hdr, cond); err != nil {
		return err
	}
	return c.writeMulti(ctx, http.MethodDelete, p, "", nil, hdr, []int{200, 202, 204})
}

// CopyOptions are the optional parts of Copy and Move.
type CopyOptions struct {
	// NoOverwrite refuses to replace an existing destination (Overwrite:
	// F); the server then answers 412, ErrPreconditionFailed. False
	// replaces it, the WebDAV default.
	NoOverwrite bool
	// Shallow copies a collection without its members (Depth: 0). Move
	// ignores it.
	Shallow bool
	// Cond are preconditions on the source.
	Cond Conditions
}

// Copy copies src to dst, a collection with all its members unless
// opt.Shallow. opt may be nil. Failures on some members come back as a
// *MultiStatusError.
func (c *Client) Copy(ctx context.Context, src, dst string, opt *CopyOptions) error {
	return c.copyMove(ctx, "COPY", src, dst, opt)
}

// Move moves src to dst. opt may be nil. Failures on some members come
// back as a *MultiStatusError.
func (c *Client) Move(ctx context.Context, src, dst string, opt *CopyOptions) error {
	return c.copyMove(ctx, "MOVE", src, dst, opt)
}

func (c *Client) copyMove(ctx context.Context, method, src, dst string, opt *CopyOptions) error {
	var o CopyOptions
	if opt != nil {
		o = *opt
	}
	du, err := c.url(dst)
	if err != nil {
		return err
	}
	hdr := http.Header{}
	hdr.Set("Destination", du.String())
	if o.NoOverwrite {
		hdr.Set("Overwrite", "F")
	} else {
		hdr.Set("Overwrite", "T")
	}
	depth := ""
	if method == "COPY" {
		depth = "infinity"
		if o.Shallow {
			depth = "0"
		}
	}
	if err := c.setConditions(hdr, &o.Cond); err != nil {
		return err
	}
	return c.writeMulti(ctx, method, src, depth, nil, hdr, []int{200, 201, 204})
}

// Report sends a REPORT with depth d and the XML body (a complete
// document) and returns the members of its 207 answer, as PropFind
// does. It is the building block for the caldav and carddav packages
// and for reports this package does not know.
func (c *Client) Report(ctx context.Context, p string, d Depth, body []byte) ([]*Resource, error) {
	ms, base, err := c.multi(ctx, "REPORT", p, d.header(), body, nil)
	if err != nil {
		return nil, err
	}
	return c.resources(ms, base)
}
