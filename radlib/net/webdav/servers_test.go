package webdav

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// The answers below are as real servers sent them: Apache mod_dav 2.4.58,
// Cyrus 3.8.2, Radicale 3.9.4, Xandikos 0.2.10, nginx 1.24 and SabreDAV
// 1.8.12.

func answer(code int, ctype, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", ctype)
		w.WriteHeader(code)
		io.WriteString(w, body)
	}
}

func TestCyrusRawQueryInHref(t *testing.T) {
	// Cyrus escapes "#" and "%" in an href but not "?".
	const listing = `<?xml version="1.0" encoding="utf-8"?>
<multistatus xmlns="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav">
<response><href>/dav/calendars/user/me/raw/</href><propstat><prop><getetag>"1798198939-4-4"</getetag><resourcetype><collection/><C:calendar/></resourcetype></prop><status>HTTP/1.1 200 OK</status></propstat></response><response><href>/dav/calendars/user/me/raw/q?x.ics</href><propstat><prop><getetag>"6d17"</getetag><resourcetype/></prop><status>HTTP/1.1 200 OK</status></propstat></response><response><href>/dav/calendars/user/me/raw/h%23x.ics</href><propstat><prop><getetag>"95dd"</getetag><resourcetype/></prop><status>HTTP/1.1 200 OK</status></propstat></response><response><href>/dav/calendars/user/me/raw/p%2541.ics</href><propstat><prop><getetag>"28e9"</getetag><resourcetype/></prop><status>HTTP/1.1 200 OK</status></propstat></response></multistatus>`
	var s seen
	c := newTest(t, "https://dav.example.com/dav/", answer(207, "application/xml; charset=utf-8", listing), &s, nil)
	rs, err := c.List(ctx, "calendars/user/me/raw/")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range rs {
		got = append(got, strings.TrimPrefix(r.Path, "/dav/calendars/user/me/raw/"))
	}
	if want := []string{"h#x.ics", "p%41.ics", "q?x.ics"}; !slices.Equal(got, want) {
		t.Fatalf("paths %q, want %q", got, want)
	}
	// Written back, the name is the same resource, not "q" with a query.
	c.Delete(ctx, rs[2].Path, nil)
	if r, _ := s.last(); r.URL.EscapedPath() != "/dav/calendars/user/me/raw/q%3Fx.ics" || r.URL.RawQuery != "" {
		t.Errorf("DELETE %s ? %s", r.URL.EscapedPath(), r.URL.RawQuery)
	}
}

func TestServerStatuses(t *testing.T) {
	const (
		xmlType = "application/xml; charset=utf-8"
		// Radicale, to MKCALENDAR (409) and Cyrus (403) over something.
		radExists = "<?xml version='1.0' encoding='utf-8'?>\n<error xmlns=\"DAV:\"><resource-must-be-null /></error>"
		cyrExists = `<?xml version="1.0" encoding="utf-8"?>` + "\n" + `<D:error xmlns:D="DAV:"><D:resource-must-be-null/></D:error>`
		// Radicale, to a PUT with a UID that another object has.
		radUID = "<?xml version='1.0' encoding='utf-8'?>\n<error xmlns=\"DAV:\" xmlns:C=\"urn:ietf:params:xml:ns:caldav\"><C:no-uid-conflict /></error>"
		// Apache, to MKCOL or COPY without a parent: no DAV:error.
		apacheParent = "<!DOCTYPE HTML PUBLIC \"-//IETF//DTD HTML 2.0//EN\">\n<html><head>\n<title>409 Conflict</title>\n</head></html>\n"
		// SabreDAV, to MKCOL without a parent.
		sabreParent = `<?xml version="1.0" encoding="utf-8"?>
<d:error xmlns:d="DAV:" xmlns:s="http://sabredav.org/ns">
  <s:exception>Sabre\DAV\Exception\Conflict</s:exception>
  <s:message>Parent node does not exist</s:message>
  <s:sabredav-version>1.8.12</s:sabredav-version>
</d:error>
`
	)
	mkcol := func(c *Client) error { return c.Mkcol(ctx, "x/", &MkcolOptions{Calendar: true}) }
	put := func(c *Client) error { _, err := c.Put(ctx, "x/y.ics", strings.NewReader("z"), nil); return err }
	copyTo := func(c *Client) error { return c.Copy(ctx, "a", "no/b", nil) }
	move := func(c *Client) error { return c.Move(ctx, "a", "no/b", nil) }
	lock := func(c *Client) error { _, err := c.Lock(ctx, "no/b", nil); return err }
	all := []error{ErrExists, ErrNotFound, ErrPreconditionFailed, ErrForbidden}
	for _, tt := range []struct {
		name  string
		code  int
		ctype string
		body  string
		do    func(*Client) error
		want  error
	}{
		{"radicale exists", 409, xmlType, radExists, mkcol, ErrExists},
		{"cyrus exists", 403, xmlType, cyrExists, mkcol, ErrExists},
		{"radicale uid conflict", 409, xmlType, radUID, put, nil},
		{"mkcol no parent", 409, "text/html", apacheParent, mkcol, ErrNotFound},
		{"put no parent", 409, "text/html", apacheParent, put, ErrNotFound},
		{"copy no parent", 409, "text/html", apacheParent, copyTo, ErrNotFound},
		{"move no parent", 409, "text/html", apacheParent, move, ErrNotFound},
		{"lock no parent", 409, "text/html", apacheParent, lock, ErrNotFound},
		{"sabre no parent", 409, xmlType, sabreParent, mkcol, ErrNotFound},
	} {
		c := newTest(t, "https://dav.example.com/", answer(tt.code, tt.ctype, tt.body), nil, nil)
		err := tt.do(c)
		var se *StatusError
		if !errors.As(err, &se) || se.StatusCode != tt.code {
			t.Errorf("%s: %v", tt.name, err)
			continue
		}
		for _, e := range all {
			if errors.Is(err, e) != (e == tt.want) {
				t.Errorf("%s: errors.Is(%v, %v) = %v", tt.name, err, e, e != tt.want)
			}
		}
	}
}

// SabreDAV puts its own elements before the DAV condition.
func TestSabreCondition(t *testing.T) {
	// Recorded: SabreDAV 1.8.12 to a sync-collection REPORT.
	const noReport = `<?xml version="1.0" encoding="utf-8"?>
<d:error xmlns:d="DAV:" xmlns:s="http://sabredav.org/ns">
  <s:exception>Sabre\DAV\Exception\ReportNotSupported</s:exception>
  <s:message/>
  <s:sabredav-version>1.8.12</s:sabredav-version>
  <d:supported-report/>
</d:error>
`
	// Not recorded (1.8.12 has no sync): the same form with the condition
	// of RFC 6578.
	const badToken = `<?xml version="1.0" encoding="utf-8"?>
<d:error xmlns:d="DAV:" xmlns:s="http://sabredav.org/ns">
  <s:exception>Sabre\DAV\Exception\InvalidSyncToken</s:exception>
  <s:message>Invalid or unknown sync token</s:message>
  <s:sabredav-version>2.1.0</s:sabredav-version>
  <d:valid-sync-token/>
</d:error>
`
	for _, tt := range []struct {
		code       int
		body, cond string
		want       error
	}{
		{403, noReport, "supported-report", ErrNotDAV},
		{409, noReport, "supported-report", ErrNotDAV},
		{403, badToken, "valid-sync-token", ErrSyncTokenInvalid},
	} {
		c := newTest(t, "https://dav.example.com/", answer(tt.code, "application/xml; charset=utf-8", tt.body), nil, nil)
		_, err := c.Sync(ctx, "c/", "t", nil)
		var se *StatusError
		if !errors.As(err, &se) || !errors.Is(err, tt.want) || se.Condition != (xml.Name{Space: "DAV:", Local: tt.cond}) {
			t.Errorf("%d %s: %v", tt.code, tt.cond, err)
		}
	}
}

// Apache with DEFLATE gives a compressed answer the ETag "...-gzip", which
// If-Match then refuses, so Get asks for the file as stored.
func TestGetAsStored(t *testing.T) {
	var s seen
	c := newTest(t, "https://dav.example.com/", answer(200, "text/plain", "x"), &s, nil)
	body, _, err := c.Get(ctx, "f")
	if err != nil {
		t.Fatal(err)
	}
	body.Close()
	if r, _ := s.last(); r.Header.Get("Accept-Encoding") != "identity" {
		t.Errorf("Accept-Encoding %q", r.Header.Get("Accept-Encoding"))
	}
}

// The sentinels are plain errors: their type is not part of the API.
func TestSentinelTypes(t *testing.T) {
	for _, p := range []any{&ErrNotFound, &ErrExists, &ErrUnauthorized, &ErrForbidden} {
		if k := reflect.TypeOf(p).Elem(); k != reflect.TypeFor[error]() {
			t.Errorf("sentinel of type %v", k)
		}
	}
}

// The token moves past a member the server refuses, so Sync must name it.
func TestSyncRefusedMember(t *testing.T) {
	const body = `<D:multistatus xmlns:D="DAV:"><D:response><D:href>/c/a</D:href><D:status>HTTP/1.1 403 Forbidden</D:status></D:response><D:response><D:href>/c/b</D:href><D:status>HTTP/1.1 404 Not Found</D:status></D:response><D:sync-token>urn:t2</D:sync-token></D:multistatus>`
	c := newTest(t, "https://dav.example.com/", multistatus207(body), nil, nil)
	res, err := c.Sync(ctx, "c/", "urn:t1", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Changed) != 1 || res.Changed[0].Path != "/c/a" || res.Changed[0].StatusCode != 403 || !slices.Equal(res.Removed, []string{"/c/b"}) {
		t.Errorf("%+v", res)
	}
}

// nginx lists no ETag, so two first ReadAt calls that overlap both go out
// without If-Match and can get different versions.
func TestFSOverlappingFirstReads(t *testing.T) {
	const list = `<D:multistatus xmlns:D="DAV:"><D:response><D:href>/f</D:href><D:propstat><D:prop><D:resourcetype/><D:getcontentlength>10</D:getcontentlength></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response></D:multistatus>`
	for name, ranged := range map[string]bool{"ranges": true, "whole": false} {
		var n atomic.Int32
		// Ranged, each call makes one request, else two: hold each round
		// until both calls are in it.
		var rounds [2]sync.WaitGroup
		rounds[0].Add(2)
		rounds[1].Add(2)
		c := newTest(t, "https://dav.example.com/", func(w http.ResponseWriter, r *http.Request) {
			if r.Method == "PROPFIND" {
				multistatus207(list)(w, r)
				return
			}
			i := n.Add(1)
			if i <= 4 {
				rounds[(i-1)/2].Done()
				rounds[(i-1)/2].Wait()
			}
			newETagServer(`"`+strconv.Itoa(int(i))+`"`, "0123456789", false, ranged).ServeHTTP(w, r)
		}, nil, nil)
		fsys := c.FS("")
		f, err := fsys.Open("f")
		if err != nil {
			t.Fatal(err)
		}
		errs := make(chan error)
		for range 2 {
			go func() {
				_, err := f.(io.ReaderAt).ReadAt(make([]byte, 3), 2)
				errs <- err
			}()
		}
		failed := 0
		for range 2 {
			if err := <-errs; errors.Is(err, ErrPreconditionFailed) {
				failed++
			} else if err != nil {
				t.Errorf("%s: %v", name, err)
			}
		}
		if failed != 1 {
			t.Errorf("%s: %d of 2 reads failed, want 1", name, failed)
		}
		f.Close()
		fsys.Close()
	}
}

// A weak ETag in the listing and none on GET: GetRange cannot tell the
// version and refuses, the FS reads on.
func TestFSNoETagOnGet(t *testing.T) {
	const list = `<D:multistatus xmlns:D="DAV:"><D:response><D:href>/f</D:href><D:propstat><D:prop><D:resourcetype/><D:getcontentlength>10</D:getcontentlength><D:getetag>W/"1"</D:getetag></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response></D:multistatus>`
	for name, ranged := range map[string]bool{"ranges": true, "whole": false} {
		s := newETagServer("", "0123456789", false, ranged)
		c := newTest(t, "https://dav.example.com/", func(w http.ResponseWriter, r *http.Request) {
			if r.Method == "PROPFIND" {
				multistatus207(list)(w, r)
				return
			}
			s.ServeHTTP(w, r)
		}, nil, nil)
		fsys := c.FS("")
		if b, err := fs.ReadFile(fsys, "f"); err != nil || string(b) != "0123456789" {
			t.Errorf("%s: ReadFile %q %v", name, b, err)
		}
		f, err := fsys.Open("f")
		if err != nil {
			t.Fatal(err)
		}
		p := make([]byte, 3)
		if _, err := f.(io.ReaderAt).ReadAt(p, 2); err != nil || string(p) != "234" {
			t.Errorf("%s: ReadAt %q %v", name, p, err)
		}
		f.Close()
		fsys.Close()
	}
}

// Xandikos 0.2.10 refuses a write with 207 and an href that is no URL.
func TestXandikosRefusals(t *testing.T) {
	refusal := func(status, cond string) string {
		return `<ns0:multistatus xmlns:ns0="DAV:" xmlns:ns1="urn:ietf:params:xml:ns:caldav"><ns0:response><ns0:href>http%3A//127.0.0.1%3A18110/user/calendars/c/</ns0:href><ns0:status>HTTP/1.1 ` + status + `</ns0:status><ns0:error>` + cond + `</ns0:error></ns0:response></ns0:multistatus>`
	}
	for _, tt := range []struct {
		body string
		do   func(*Client) error
		want error
	}{
		{refusal("403 Forbidden", "<ns0:resource-must-be-null />"), func(c *Client) error { return c.Mkcol(ctx, "c/", &MkcolOptions{Calendar: true}) }, ErrExists},
		{refusal("412 Precondition Failed", "<ns1:no-uid-conflict />"), func(c *Client) error {
			_, err := c.Put(ctx, "c/b.ics", strings.NewReader("x"), nil)
			return err
		}, ErrPreconditionFailed},
	} {
		c := newTest(t, "http://127.0.0.1:18110/user/", answer(207, `text/xml; charset="utf-8"`, tt.body), nil, nil)
		err := tt.do(c)
		var me *MultiStatusError
		if !errors.As(err, &me) || !errors.Is(err, tt.want) || len(me.Failed) != 1 || me.Failed[0].Condition.Local == "" {
			t.Errorf("%v: %v", tt.want, err)
		}
	}
}

func TestApacheLockedMultistatus(t *testing.T) {
	// PUT or MKCOL into a collection locked with Depth infinity: 207.
	const put207 = `<?xml version="1.0" encoding="utf-8"?>
<D:multistatus xmlns:D="DAV:">
<D:response>
<D:href>/r1/new</D:href>
<D:status>HTTP/1.1 424 Failed Dependency</D:status>
<D:responsedescription>An error occurred on another resource, preventing the requested operation on this resource.</D:responsedescription>
</D:response>
<D:response>
<D:href>/r1</D:href>
<D:status>HTTP/1.1 423 Locked</D:status>
<D:responsedescription>This resource is locked and an "If:" header was not supplied to allow access to the resource.</D:responsedescription>
</D:response>
</D:multistatus>
`
	// DELETE of a collection with a locked member: 424 and the same shape.
	const del424 = `<?xml version="1.0" encoding="utf-8"?>
<D:multistatus xmlns:D="DAV:">
<D:response>
<D:href>/r1/f</D:href>
<D:status>HTTP/1.1 423 Locked</D:status>
</D:response>
</D:multistatus>
`
	for name, do := range map[string]func(*Client) error{
		"put":    func(c *Client) error { _, err := c.Put(ctx, "r1/new", strings.NewReader("x"), nil); return err },
		"mkcol":  func(c *Client) error { return c.Mkdir(ctx, "r1/sub/") },
		"lock":   func(c *Client) error { _, err := c.Lock(ctx, "r1/", &LockOptions{Depth: DepthInfinity}); return err },
		"delete": func(c *Client) error { return c.Delete(ctx, "r1/", nil) },
	} {
		code, body := 207, put207
		if name == "delete" {
			code, body = 424, del424
		}
		c := newTest(t, "https://dav.example.com/", answer(code, `text/xml; charset="utf-8"`, body), nil, nil)
		err := do(c)
		var me *MultiStatusError
		if !errors.As(err, &me) || !errors.Is(err, ErrLocked) || len(me.Failed) == 0 {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A 424 without a multistatus stays a StatusError.
	c := newTest(t, "https://dav.example.com/", answer(424, "text/plain", "no"), nil, nil)
	var se *StatusError
	if err := c.Delete(ctx, "r1/", nil); !errors.As(err, &se) || se.StatusCode != 424 || se.Body != "no" {
		t.Errorf("plain 424: %v", err)
	}
}

func TestCyrusMissingCollection(t *testing.T) {
	const missing = `<?xml version="1.0" encoding="utf-8"?>
<multistatus xmlns="DAV:">
<response><href>/dav/drive/user/me/nope</href><status>HTTP/1.1 404 Not Found</status></response></multistatus>`
	c := newTest(t, "https://dav.example.com/dav/drive/user/me/", answer(207, "application/xml; charset=utf-8", missing), nil, nil)
	if rs, err := c.List(ctx, "nope/"); !errors.Is(err, ErrNotFound) {
		t.Errorf("List: %v %v", rs, err)
	}
	if rs, err := c.PropFind(ctx, "nope", Depth0, nil); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("PropFind: %v %v", rs, err)
	}
	if _, err := c.Stat(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Stat: %v", err)
	}
}

// etagServer serves one file. match says whether it honors If-Match, as
// Apache does; Radicale and Xandikos ignore it on GET. It ignores Range
// unless ranged.
type etagServer struct {
	etag   atomic.Value // string; "" sends none
	body   atomic.Value // string
	match  bool
	ranged bool
}

func (s *etagServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	etag, body := s.etag.Load().(string), s.body.Load().(string)
	if im := r.Header.Get("If-Match"); s.match && im != "" && (im != etag || strings.HasPrefix(im, "W/")) {
		w.WriteHeader(412)
		return
	}
	if etag != "" {
		w.Header().Set("ETag", etag)
	}
	if rg := r.Header.Get("Range"); s.ranged && rg != "" {
		a, b := parseRange(rg, len(body))
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", a, b-1, len(body)))
		w.WriteHeader(206)
		io.WriteString(w, body[a:b])
		return
	}
	io.WriteString(w, body)
}

func newETagServer(etag, body string, match, ranged bool) *etagServer {
	s := &etagServer{match: match, ranged: ranged}
	s.etag.Store(etag)
	s.body.Store(body)
	return s
}

func readRange(c *Client, etag string) (string, error) {
	rc, err := c.GetRange(ctx, "f", 2, 3, etag)
	if err != nil {
		return "", err
	}
	defer rc.Close()
	b, err := io.ReadAll(rc)
	return string(b), err
}

func TestGetRangeETags(t *testing.T) {
	// Apache: an ETag is weak for a second after the write, then strong.
	// Sent as If-Match the weak one would always fail.
	s := newETagServer(`W/"3-66"`, "0123456789", true, true)
	c := newTest(t, "https://dav.example.com/", s.ServeHTTP, nil, nil)
	for _, now := range []string{`W/"3-66"`, `"3-66"`} {
		s.etag.Store(now)
		if got, err := readRange(c, `W/"3-66"`); err != nil || got != "234" {
			t.Errorf("weak %s: %q %v", now, got, err)
		}
	}
	for _, now := range []string{`"3-67"`, `W/"3-67"`, ""} {
		s.etag.Store(now)
		if got, err := readRange(c, `W/"3-66"`); !errors.Is(err, ErrPreconditionFailed) {
			t.Errorf("weak, now %q: %q %v", now, got, err)
		}
	}
	// WsgiDAV's getetag has no quotes, its ETag header has.
	s.match = false
	s.etag.Store(`"1-2-3"`)
	if got, err := readRange(c, `1-2-3`); err != nil || got != "234" {
		t.Errorf("unquoted: %q %v", got, err)
	}
	// A server that ignores If-Match, with and without Range.
	for _, ranged := range []bool{true, false} {
		s.ranged = ranged
		s.etag.Store(`"new"`)
		if got, err := readRange(c, `"old"`); !errors.Is(err, ErrPreconditionFailed) {
			t.Errorf("ignored If-Match, ranged %v: %q %v", ranged, got, err)
		}
	}
	if _, err := readRange(c, `"new"`); !errors.Is(err, ErrNoRange) {
		t.Errorf("same version without Range: %v", err)
	}
}

// A file that changes between two reads must fail, not mix two versions.
func TestFSChangedFile(t *testing.T) {
	for _, tt := range []struct {
		name          string
		listed, sent  string // getetag of the listing, ETag of GET
		match, ranged bool
	}{
		{"apache weak", `W/"1"`, `W/"1"`, true, true},
		{"radicale ignores If-Match and Range", `"1"`, `"1"`, false, false},
		{"xandikos without quotes listed", `1`, `"1"`, false, true},
		{"nginx lists no ETag", "", `"1"`, true, true},
	} {
		prop := ""
		if tt.listed != "" {
			prop = "<D:getetag>" + tt.listed + "</D:getetag>"
		}
		list := `<D:multistatus xmlns:D="DAV:"><D:response><D:href>/f</D:href><D:propstat><D:prop><D:resourcetype/><D:getcontentlength>10</D:getcontentlength>` + prop + `</D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response></D:multistatus>`
		s := newETagServer(tt.sent, "0123456789", tt.match, tt.ranged)
		c := newTest(t, "https://dav.example.com/", func(w http.ResponseWriter, r *http.Request) {
			if r.Method == "PROPFIND" {
				multistatus207(list)(w, r)
				return
			}
			s.ServeHTTP(w, r)
		}, nil, nil)
		fsys := c.FS("")
		defer fsys.Close()
		f, err := fsys.Open("f")
		if err != nil {
			t.Fatal(err)
		}
		at := f.(io.ReaderAt)
		p := make([]byte, 3)
		if _, err := at.ReadAt(p, 2); err != nil || string(p) != "234" {
			t.Errorf("%s: first read %q %v", tt.name, p, err)
			continue
		}
		s.etag.Store(`"2"`)
		s.body.Store("abcdefghij")
		if _, err := at.ReadAt(p, 5); !errors.Is(err, ErrPreconditionFailed) {
			t.Errorf("%s: ReadAt after a change: %q %v", tt.name, p, err)
		}
		if _, err := f.Read(p); !errors.Is(err, ErrPreconditionFailed) {
			t.Errorf("%s: Read after a change: %q %v", tt.name, p, err)
		}
		f.Close()
	}
}

// nginx answers 409 to an MKCOL without the final "/". Apache answers 400
// to one with it over a file, so it is tried without first.
func TestMkcolSlash(t *testing.T) {
	for _, tt := range []struct {
		path string
		sent []string
	}{
		{"e", []string{"/e", "/e/"}},
		{"f g#", []string{"/f%20g%23", "/f%20g%23/"}},
		{"e/", []string{"/e/"}},
	} {
		var sent []string
		c := newTest(t, "https://dav.example.com/", func(w http.ResponseWriter, r *http.Request) {
			sent = append(sent, r.URL.EscapedPath())
			if !strings.HasSuffix(r.URL.Path, "/") || tt.path == "e/" {
				w.WriteHeader(409)
				return
			}
			w.WriteHeader(201)
		}, nil, nil)
		err := c.Mkdir(ctx, tt.path)
		if tt.path == "e/" != errors.Is(err, ErrNotFound) || !slices.Equal(sent, tt.sent) {
			t.Errorf("Mkdir(%q): %v, sent %q", tt.path, err, sent)
		}
	}
}

// Apache 2.4.58 answers 424 to DELETE and MOVE of a locked file with an
// untagged list, and does them with a tagged one. nginx 1.24 needs the
// untagged one for a name that is escaped in a URL, so that goes first.
func TestLockTagOnApache(t *testing.T) {
	const refused = `<?xml version="1.0" encoding="utf-8"?>
<D:multistatus xmlns:D="DAV:">
<D:response>
<D:href>/dir</D:href>
<D:status>HTTP/1.1 412 Precondition Failed</D:status>
<D:responsedescription>A validation error has occurred on the parent resource, preventing the operation on the resource specified by the Request-URI. The error was: The precondition(s) specified by the "If:" header did not match this resource.</D:responsedescription>
</D:response>
</D:multistatus>
`
	const tagged = `<https://dav.example.com/dir/a%20b> (<urn:uuid:1>)`
	var sent []string
	wrong := false
	c := newTest(t, "https://dav.example.com/dir/", func(w http.ResponseWriter, r *http.Request) {
		sent = append(sent, r.Header.Get("If"))
		if wrong || !strings.HasPrefix(r.Header.Get("If"), "<") {
			answer(424, `text/xml; charset="utf-8"`, refused)(w, r)
			return
		}
		w.WriteHeader(204)
	}, nil, nil)
	cond := Conditions{LockToken: "urn:uuid:1"}
	for name, do := range map[string]func() error{
		"delete": func() error { return c.Delete(ctx, "a b", &cond) },
		"move":   func() error { return c.Move(ctx, "a b", "c", &CopyOptions{Cond: cond}) },
	} {
		sent = nil
		if err := do(); err != nil || !slices.Equal(sent, []string{"(<urn:uuid:1>)", tagged}) {
			t.Errorf("%s: %v, sent %q", name, err, sent)
		}
	}
	// A wrong token: tried once tagged, then the refusal comes back.
	wrong, sent = true, nil
	if err := c.Delete(ctx, "a b", &cond); !errors.Is(err, ErrPreconditionFailed) || len(sent) != 2 {
		t.Errorf("wrong token: %v, sent %q", err, sent)
	}
}

func TestLockPath(t *testing.T) {
	var s seen
	c := newTest(t, "https://dav.example.com/dir/", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(201) }, &s, nil)
	// Apache 2.4.58 refuses a new member of a locked collection (412)
	// unless the token is tagged with the collection.
	cond := Conditions{LockToken: "opaquelocktoken:1", LockPath: "/dir/a b#/"}
	const want = `<https://dav.example.com/dir/a%20b%23/> (<opaquelocktoken:1>)`
	for name, do := range map[string]func(){
		"put":    func() { c.Put(ctx, "a b#/new", strings.NewReader("x"), &PutOptions{Cond: cond}) },
		"delete": func() { c.Delete(ctx, "a b#/new", &cond) },
		"copy":   func() { c.Copy(ctx, "x", "a b#/new", &CopyOptions{Cond: cond}) },
		"lock":   func() { c.Lock(ctx, "a b#/new", &LockOptions{Cond: cond}) },
		"mkcol":  func() { c.Mkcol(ctx, "a b#/new", &MkcolOptions{Cond: cond}) },
		"props":  func() { c.PropPatch(ctx, "a b#/new", nil, []xml.Name{{Local: "x"}}, &cond) },
	} {
		do()
		if r, _ := s.last(); r.Header.Get("If") != want {
			t.Errorf("%s: If %q, want %q", name, r.Header.Get("If"), want)
		}
	}
}

func TestStatusErrorEndpoint(t *testing.T) {
	err := &StatusError{Method: "PROPFIND", StatusCode: 401}
	if got := err.Error(); got != "webdav: PROPFIND: 401 Unauthorized" {
		t.Error(got)
	}
}

// parseRange reads "bytes=a-" or "bytes=a-b" as a slice of n bytes.
func parseRange(s string, n int) (int, int) {
	a, b, _ := strings.Cut(strings.TrimPrefix(s, "bytes="), "-")
	lo, _ := strconv.Atoi(a)
	hi := n
	if v, err := strconv.Atoi(b); err == nil {
		hi = min(v+1, n)
	}
	return lo, hi
}
