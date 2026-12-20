// Package davtest is an in-memory WebDAV, CalDAV and CardDAV server for
// the tests of net/webdav and its caldav and carddav packages. It is a
// test double, not a conforming server: it implements what the clients
// use (class 1 and 2, sync-collection, MKCALENDAR, extended MKCOL,
// calendar and address book queries and multigets) and fault hooks for
// the cases real servers get wrong.
package davtest

import (
	"bytes"
	"encoding/xml"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/encoding/ics"
	"git.radon.win/radon/radgo/radlib/encoding/vcard"
)

// Faults switch on misbehaviour. Set them under Server.Lock or before
// requests start.
type Faults struct {
	// SyncLimit makes sync-collection return at most this many changes,
	// then a 507 for the collection itself (RFC 6578 truncation).
	SyncLimit int
	// ExpireTokens makes any non-empty sync token fail with 403
	// DAV:valid-sync-token; Gone410 makes it a plain 410 instead (Google).
	ExpireTokens, Gone410 bool
	// NoSync refuses sync-collection with 403 DAV:supported-report.
	NoSync bool
	// ForeignHref adds a response with this href to every PROPFIND and
	// REPORT answer.
	ForeignHref string
	// Padding adds this many bytes of XML comment to every multistatus.
	Padding int
	// Redirect maps a request path to a Location answered with 301 for
	// every method.
	Redirect map[string]string
	// NoETagOnPut leaves out the ETag header after PUT.
	NoETagOnPut bool
	// NoRange ignores Range headers on GET.
	NoRange bool
	// RawHrefs writes hrefs without percent-escaping.
	RawHrefs bool
}

// Server is the fake server. Create it with New. It is safe for
// concurrent use; its handler serves one request at a time.
type Server struct {
	mu sync.Mutex
	// User and Password, when User is set, are required with Basic auth.
	User, Password string
	// Principal, CalendarHome and AddressBookHome are the paths New
	// creates.
	Principal, CalendarHome, AddressBookHome string
	// QuotaAvailable is reported as DAV:quota-available-bytes.
	QuotaAvailable int64
	// Faults switch on misbehaviour.
	Faults Faults
	// Requests counts requests served, by method.
	Requests map[string]int

	nodes   map[string]*node
	seq     int64
	changes []change
	locks   map[string]*lock
}

type node struct {
	coll     bool
	types    []xml.Name // resourcetype children besides DAV:collection
	data     []byte
	ctype    string
	etag     string
	mod      time.Time
	dead     map[xml.Name][]byte
	readOnly bool
}

type change struct {
	path    string
	seq     int64
	deleted bool
}

// New returns a server with "/", the principal "/principals/me/", the
// home sets "/calendars/me/" and "/addressbooks/me/", and a files
// collection "/files/".
func New() *Server {
	s := &Server{
		Principal: "/principals/me/", CalendarHome: "/calendars/me/", AddressBookHome: "/addressbooks/me/",
		QuotaAvailable: 1 << 30,
		Requests:       map[string]int{},
		nodes:          map[string]*node{},
		locks:          map[string]*lock{},
	}
	for _, p := range []string{"/", "/principals/", "/principals/me/", "/calendars/", "/calendars/me/", "/addressbooks/", "/addressbooks/me/", "/files/"} {
		s.nodes[p] = &node{coll: true, mod: time.Unix(0, 0).UTC(), dead: map[xml.Name][]byte{}}
	}
	return s
}

// Lock and Unlock guard Faults and the other fields for a test that
// changes them while requests run.
func (s *Server) Lock()   { s.mu.Lock() }
func (s *Server) Unlock() { s.mu.Unlock() }

// Put stores a resource directly, creating parents, and returns its
// ETag.
func (s *Server) Put(path string, data []byte, ctype string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mkparents(path)
	return s.store(path, data, ctype)
}

// Mkcol creates a collection directly with extra resource types, such
// as {urn:ietf:params:xml:ns:caldav, calendar}.
func (s *Server) Mkcol(path string, types ...xml.Name) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mkparents(strings.TrimSuffix(path, "/"))
	s.nodes[dirPath(path)] = &node{coll: true, types: types, mod: time.Now().UTC(), dead: map[xml.Name][]byte{}}
	s.record(dirPath(path), false)
}

// SetProp sets a dead property directly; value is inner XML.
func (s *Server) SetProp(path string, name xml.Name, value string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n := s.find(path); n != nil {
		n.dead[name] = []byte(value)
	}
}

// SetReadOnly marks a resource read-only in current-user-privilege-set
// and refuses writes to it and into it (PUT, DELETE, PROPPATCH, MKCOL,
// COPY and MOVE) with 403.
func (s *Server) SetReadOnly(path string, ro bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n := s.find(path); n != nil {
		n.readOnly = ro
	}
}

// Data returns a stored resource's body, or nil.
func (s *Server) Data(path string) []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n := s.find(path); n != nil && !n.coll {
		return append([]byte(nil), n.data...)
	}
	return nil
}

// Exists reports whether path exists.
func (s *Server) Exists(path string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.find(path) != nil
}

func dirPath(p string) string {
	if !strings.HasSuffix(p, "/") {
		return p + "/"
	}
	return p
}

func parentOf(p string) string {
	p = strings.TrimSuffix(p, "/")
	i := strings.LastIndexByte(p, '/')
	if i < 0 {
		return "/"
	}
	return p[:i+1]
}

func (s *Server) find(p string) *node {
	if n, ok := s.nodes[p]; ok {
		return n
	}
	if strings.HasSuffix(p, "/") {
		if n, ok := s.nodes[strings.TrimSuffix(p, "/")]; ok && !n.coll {
			return nil
		}
		return nil
	}
	if n, ok := s.nodes[p+"/"]; ok {
		return n
	}
	return nil
}

// key returns the map key for an existing path.
func (s *Server) key(p string) string {
	if _, ok := s.nodes[p]; ok {
		return p
	}
	return dirPath(p)
}

func (s *Server) mkparents(p string) {
	for d := parentOf(p); ; d = parentOf(d) {
		if _, ok := s.nodes[d]; !ok {
			s.nodes[d] = &node{coll: true, mod: time.Now().UTC(), dead: map[xml.Name][]byte{}}
		}
		if d == "/" {
			return
		}
	}
}

func (s *Server) record(p string, deleted bool) {
	s.seq++
	s.changes = append(s.changes, change{path: p, seq: s.seq, deleted: deleted})
}

func (s *Server) store(p string, data []byte, ctype string) string {
	s.record(p, false)
	n := s.nodes[p]
	if n == nil {
		n = &node{dead: map[xml.Name][]byte{}}
		s.nodes[p] = n
	}
	n.data = append([]byte(nil), data...)
	n.ctype = ctype
	n.etag = `"e` + strconv.FormatInt(s.seq, 10) + `"`
	n.mod = time.Unix(1700000000+s.seq, 0).UTC()
	return n.etag
}

func (s *Server) children(p string) []string {
	var out []string
	for k := range s.nodes {
		if k != p && strings.HasPrefix(k, p) && !strings.Contains(strings.TrimSuffix(k[len(p):], "/"), "/") {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

func (s *Server) subtree(p string) []string {
	var out []string
	for k := range s.nodes {
		if k == p || (strings.HasSuffix(p, "/") && strings.HasPrefix(k, p)) {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

func (s *Server) href(p string) string {
	if s.Faults.RawHrefs {
		return p
	}
	return (&url.URL{Path: p}).EscapedPath()
}

// ServeHTTP serves one request.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Requests[r.Method]++
	if s.User != "" {
		u, p, ok := r.BasicAuth()
		if !ok || u != s.User || p != s.Password {
			w.Header().Set("WWW-Authenticate", `Basic realm="davtest"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
	}
	p := r.URL.Path
	if loc, ok := s.Faults.Redirect[p]; ok {
		w.Header().Set("Location", loc)
		w.WriteHeader(http.StatusMovedPermanently)
		return
	}
	if p == "/.well-known/caldav" || p == "/.well-known/carddav" {
		w.Header().Set("Location", "/")
		w.WriteHeader(http.StatusMovedPermanently)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 16<<20))
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	switch r.Method {
	case "OPTIONS":
		w.Header().Set("DAV", "1, 2, calendar-access, addressbook")
		w.Header().Set("Allow", "OPTIONS, GET, HEAD, PUT, DELETE, PROPFIND, PROPPATCH, MKCOL, MKCALENDAR, COPY, MOVE, LOCK, UNLOCK, REPORT")
	case "PROPFIND":
		s.propfind(w, r, p, body)
	case "PROPPATCH":
		s.proppatch(w, r, p, body)
	case "GET", "HEAD":
		s.get(w, r, p)
	case "PUT":
		s.put(w, r, p, body)
	case "DELETE":
		s.delete(w, r, p)
	case "MKCOL", "MKCALENDAR":
		s.mkcol(w, r, p, body)
	case "COPY", "MOVE":
		s.copyMove(w, r, p)
	case "LOCK":
		s.lock(w, r, p, body)
	case "UNLOCK":
		s.unlock(w, r, p)
	case "REPORT":
		s.report(w, r, p, body)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func davError(w http.ResponseWriter, code int, cond xml.Name) {
	w.Header().Set("Content-Type", `application/xml; charset="utf-8"`)
	w.WriteHeader(code)
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="utf-8"?>` + "\n<D:error" + rootNS + ">")
	empty(&b, cond)
	b.WriteString("</D:error>")
	io.WriteString(w, b.String())
}

func (s *Server) multistatus(w http.ResponseWriter, inner string) {
	w.Header().Set("Content-Type", `application/xml; charset="utf-8"`)
	w.WriteHeader(http.StatusMultiStatus)
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="utf-8"?>` + "\n<D:multistatus" + rootNS + ">")
	b.WriteString(inner)
	if s.Faults.ForeignHref != "" {
		b.WriteString("<D:response><D:href>" + xmlEsc(s.Faults.ForeignHref) + "</D:href><D:propstat><D:prop><D:getetag>\"x\"</D:getetag></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>")
	}
	if s.Faults.Padding > 0 {
		b.WriteString("<!--" + strings.Repeat("p", s.Faults.Padding) + "-->")
	}
	b.WriteString("</D:multistatus>")
	io.WriteString(w, b.String())
}

func xmlEsc(s string) string {
	var b bytes.Buffer
	xml.EscapeText(&b, []byte(s))
	return b.String()
}

// livePropNames are returned for allprop.
var livePropNames = []xml.Name{
	dav("resourcetype"), dav("getetag"), dav("getcontentlength"), dav("getcontenttype"),
	dav("getlastmodified"), dav("displayname"),
}

// prop returns the inner XML of property name on node n at path p, and
// whether it exists.
func (s *Server) prop(p string, n *node, name xml.Name) (string, bool) {
	if v, ok := n.dead[name]; ok {
		return string(v), true
	}
	switch name {
	case dav("resourcetype"):
		var b strings.Builder
		if n.coll {
			b.WriteString("<D:collection/>")
		}
		for _, t := range n.types {
			empty(&b, t)
		}
		return b.String(), true
	case dav("getetag"):
		return xmlEsc(n.etag), !n.coll
	case dav("getcontentlength"):
		return strconv.Itoa(len(n.data)), !n.coll
	case cal("calendar-data"), card("address-data"):
		return xmlEsc(string(n.data)), !n.coll
	case dav("getcontenttype"):
		return xmlEsc(n.ctype), !n.coll && n.ctype != ""
	case dav("getlastmodified"):
		return n.mod.Format(http.TimeFormat), true
	case dav("sync-token"):
		return s.token(), n.coll
	case xml.Name{Space: "http://calendarserver.org/ns/", Local: "getctag"}:
		return "ctag-" + strconv.FormatInt(s.maxSeq(p), 10), n.coll
	case dav("current-user-principal"):
		return "<D:href>" + s.href(s.Principal) + "</D:href>", true
	case cal("calendar-home-set"):
		return "<D:href>" + s.href(s.CalendarHome) + "</D:href>", p == s.Principal
	case card("addressbook-home-set"):
		return "<D:href>" + s.href(s.AddressBookHome) + "</D:href>", p == s.Principal
	case dav("current-user-privilege-set"):
		v := "<D:privilege><D:read/></D:privilege>"
		if !n.readOnly {
			v += "<D:privilege><D:write/></D:privilege><D:privilege><D:write-content/></D:privilege><D:privilege><D:bind/></D:privilege><D:privilege><D:unbind/></D:privilege>"
		}
		return v, true
	case dav("quota-used-bytes"):
		return strconv.FormatInt(s.used(p), 10), n.coll
	case dav("quota-available-bytes"):
		return strconv.FormatInt(s.QuotaAvailable, 10), n.coll
	case dav("supportedlock"):
		return "<D:lockentry><D:lockscope><D:exclusive/></D:lockscope><D:locktype><D:write/></D:locktype></D:lockentry>", true
	case dav("lockdiscovery"):
		if l := s.covering(p); l != nil {
			return l.discovery(s), true
		}
		return "", true
	}
	return "", false
}

func (s *Server) token() string { return "urn:davtest:sync:" + strconv.FormatInt(s.seq, 10) }

func (s *Server) maxSeq(p string) int64 {
	var m int64
	for _, c := range s.changes {
		if strings.HasPrefix(c.path, p) && c.seq > m {
			m = c.seq
		}
	}
	return m
}

func (s *Server) used(p string) int64 {
	var n int64
	for _, k := range s.subtree(p) {
		n += int64(len(s.nodes[k].data))
	}
	return n
}

// response writes one DAV:response for path p with the asked props (nil:
// allprop).
func (s *Server) response(p string, n *node, names []xml.Name) string {
	var b strings.Builder
	b.WriteString("<D:response><D:href>" + xmlEsc(s.href(p)) + "</D:href>")
	if names == nil {
		names = append([]xml.Name(nil), livePropNames...)
		var dead []xml.Name
		for k := range n.dead {
			dead = append(dead, k)
		}
		sort.Slice(dead, func(i, j int) bool { return dead[i].Space+dead[i].Local < dead[j].Space+dead[j].Local })
		names = append(names, dead...)
	}
	var found, missing strings.Builder
	for _, name := range names {
		v, ok := s.prop(p, n, name)
		if !ok {
			empty(&missing, name)
			continue
		}
		open(&found, name)
		found.WriteString(v)
		closeTag(&found, name)
	}
	if found.Len() > 0 {
		b.WriteString("<D:propstat><D:prop>" + found.String() + "</D:prop><D:status>" + statusLine(200) + "</D:status></D:propstat>")
	}
	if missing.Len() > 0 {
		b.WriteString("<D:propstat><D:prop>" + missing.String() + "</D:prop><D:status>" + statusLine(404) + "</D:status></D:propstat>")
	}
	b.WriteString("</D:response>")
	return b.String()
}

// propNames reads the DAV:prop list of a propfind-like element; nil for
// allprop or no body.
func propNames(e *elem) []xml.Name {
	if e == nil {
		return nil
	}
	pr := e.child("DAV:", "prop")
	if pr == nil {
		return nil
	}
	out := []xml.Name{}
	for _, c := range pr.Children {
		out = append(out, c.XMLName)
	}
	return out
}

func (s *Server) propfind(w http.ResponseWriter, r *http.Request, p string, body []byte) {
	n := s.find(p)
	if n == nil {
		http.Error(w, "not found", 404)
		return
	}
	p = s.key(p)
	depth := r.Header.Get("Depth")
	if depth == "infinity" || depth == "" {
		davError(w, http.StatusForbidden, dav("propfind-finite-depth"))
		return
	}
	var names []xml.Name
	if len(bytes.TrimSpace(body)) > 0 {
		e, err := parse(body)
		if err != nil || e.XMLName != dav("propfind") {
			http.Error(w, "bad propfind", 400)
			return
		}
		names = propNames(e)
	}
	var b strings.Builder
	b.WriteString(s.response(p, n, names))
	if depth == "1" && n.coll {
		for _, k := range s.children(p) {
			b.WriteString(s.response(k, s.nodes[k], names))
		}
	}
	s.multistatus(w, b.String())
}

var protected = map[xml.Name]bool{
	dav("getetag"): true, dav("getcontentlength"): true, dav("resourcetype"): true,
	dav("getlastmodified"): true, dav("lockdiscovery"): true, dav("supportedlock"): true,
	dav("sync-token"): true, dav("current-user-principal"): true, dav("current-user-privilege-set"): true,
}

func (s *Server) proppatch(w http.ResponseWriter, r *http.Request, p string, body []byte) {
	n := s.find(p)
	if n == nil {
		http.Error(w, "not found", 404)
		return
	}
	p = s.key(p)
	if n.readOnly {
		davError(w, http.StatusForbidden, dav("need-privileges"))
		return
	}
	if !s.lockOK(w, r, p) {
		return
	}
	e, err := parse(body)
	if err != nil || e.XMLName != dav("propertyupdate") {
		http.Error(w, "bad propertyupdate", 400)
		return
	}
	type op struct {
		name   xml.Name
		value  []byte
		remove bool
	}
	var ops []op
	for _, c := range e.Children {
		pr := c.child("DAV:", "prop")
		if pr == nil {
			continue
		}
		for _, x := range pr.Children {
			ops = append(ops, op{x.XMLName, x.Inner, c.XMLName.Local == "remove"})
		}
	}
	bad := false
	for _, o := range ops {
		if protected[o.name] {
			bad = true
		}
	}
	var b strings.Builder
	b.WriteString("<D:response><D:href>" + xmlEsc(s.href(p)) + "</D:href>")
	for _, o := range ops {
		code := 200
		if bad {
			code = 424
			if protected[o.name] {
				code = 403
			}
		} else if o.remove {
			delete(n.dead, o.name)
		} else {
			n.dead[o.name] = o.value
		}
		b.WriteString("<D:propstat><D:prop>")
		empty(&b, o.name)
		b.WriteString("</D:prop><D:status>" + statusLine(code) + "</D:status>")
		if code == 403 {
			b.WriteString("<D:error><D:cannot-modify-protected-property/></D:error>")
		}
		b.WriteString("</D:propstat>")
	}
	b.WriteString("</D:response>")
	if !bad {
		s.record(p, false)
	}
	s.multistatus(w, b.String())
}

func (s *Server) get(w http.ResponseWriter, r *http.Request, p string) {
	n := s.find(p)
	if n == nil {
		http.Error(w, "not found", 404)
		return
	}
	if n.coll {
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, "<html>collection</html>")
		return
	}
	if n.ctype != "" {
		w.Header().Set("Content-Type", n.ctype)
	}
	w.Header().Set("ETag", n.etag)
	if s.Faults.NoRange {
		r.Header.Del("Range")
	}
	http.ServeContent(w, r, "", n.mod, bytes.NewReader(n.data))
}

func etagMatch(h, etag string) bool {
	for _, t := range strings.Split(h, ",") {
		t = strings.TrimSpace(t)
		if t == "*" || (t == etag && !strings.HasPrefix(t, "W/")) {
			return true
		}
	}
	return false
}

func (s *Server) preconditions(w http.ResponseWriter, r *http.Request, n *node) bool {
	if im := r.Header.Get("If-Match"); im != "" && (n == nil || n.coll || !etagMatch(im, n.etag)) {
		w.WriteHeader(http.StatusPreconditionFailed)
		return false
	}
	if inm := r.Header.Get("If-None-Match"); inm != "" && n != nil && (inm == "*" || etagMatch(inm, n.etag)) {
		w.WriteHeader(http.StatusPreconditionFailed)
		return false
	}
	return true
}

func (s *Server) put(w http.ResponseWriter, r *http.Request, p string, body []byte) {
	if strings.HasSuffix(p, "/") {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	n := s.find(p)
	if n != nil && n.coll {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	parent := s.nodes[parentOf(p)]
	if parent == nil || !parent.coll {
		w.WriteHeader(http.StatusConflict)
		return
	}
	if parent.readOnly || (n != nil && n.readOnly) {
		davError(w, http.StatusForbidden, dav("need-privileges"))
		return
	}
	if !s.preconditions(w, r, n) || !s.lockOK(w, r, p) || (n == nil && !s.bindOK(w, r, p)) {
		return
	}
	for _, t := range parent.types {
		switch t {
		case cal("calendar"):
			if cs, err := ics.Parse(body, nil); err != nil || len(cs) != 1 || cs[0].Name != "VCALENDAR" {
				davError(w, http.StatusForbidden, cal("valid-calendar-data"))
				return
			}
		case card("addressbook"):
			if cs, err := vcard.Parse(body, nil); err != nil || len(cs) != 1 {
				davError(w, http.StatusForbidden, card("valid-address-data"))
				return
			}
		}
	}
	etag := s.store(p, body, r.Header.Get("Content-Type"))
	if !s.Faults.NoETagOnPut {
		w.Header().Set("ETag", etag)
	}
	if n == nil {
		w.WriteHeader(http.StatusCreated)
	} else {
		w.WriteHeader(http.StatusNoContent)
	}
}

// readOnlyIn reports whether p or anything below it is read-only.
func (s *Server) readOnlyIn(p string) bool {
	for _, k := range s.subtree(p) {
		if s.nodes[k].readOnly {
			return true
		}
	}
	return false
}

func (s *Server) remove(p string) {
	for _, k := range s.subtree(p) {
		delete(s.nodes, k)
		delete(s.locks, k)
		s.record(k, true)
	}
}

func (s *Server) delete(w http.ResponseWriter, r *http.Request, p string) {
	n := s.find(p)
	if n == nil {
		http.Error(w, "not found", 404)
		return
	}
	p = s.key(p)
	if !s.preconditions(w, r, n) || !s.subtreeOK(w, r, p) || !s.bindOK(w, r, p) {
		return
	}
	if (s.nodes[parentOf(p)] != nil && s.nodes[parentOf(p)].readOnly) || s.readOnlyIn(p) {
		davError(w, http.StatusForbidden, dav("need-privileges"))
		return
	}
	s.remove(p)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) mkcol(w http.ResponseWriter, r *http.Request, p string, body []byte) {
	if s.find(p) != nil {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	p = dirPath(p)
	parent := s.nodes[parentOf(p)]
	if parent == nil || !parent.coll {
		w.WriteHeader(http.StatusConflict)
		return
	}
	if parent.readOnly {
		davError(w, http.StatusForbidden, dav("need-privileges"))
		return
	}
	if !s.bindOK(w, r, p) {
		return
	}
	n := &node{coll: true, mod: time.Now().UTC(), dead: map[xml.Name][]byte{}}
	if r.Method == "MKCALENDAR" {
		n.types = []xml.Name{cal("calendar")}
	}
	if len(bytes.TrimSpace(body)) > 0 {
		e, err := parse(body)
		if err != nil || (e.XMLName != dav("mkcol") && e.XMLName != cal("mkcalendar")) {
			w.WriteHeader(http.StatusUnsupportedMediaType)
			return
		}
		if set := e.child("DAV:", "set"); set != nil {
			if pr := set.child("DAV:", "prop"); pr != nil {
				for _, x := range pr.Children {
					if x.XMLName == dav("resourcetype") {
						for _, t := range x.Children {
							if t.XMLName != dav("collection") {
								n.types = append(n.types, t.XMLName)
							}
						}
						continue
					}
					n.dead[x.XMLName] = x.Inner
				}
			}
		}
	}
	s.nodes[p] = n
	s.record(p, false)
	w.WriteHeader(http.StatusCreated)
}

func (s *Server) copyMove(w http.ResponseWriter, r *http.Request, p string) {
	n := s.find(p)
	if n == nil {
		http.Error(w, "not found", 404)
		return
	}
	p = s.key(p)
	du, err := url.Parse(r.Header.Get("Destination"))
	if err != nil || du.Path == "" {
		http.Error(w, "bad destination", 400)
		return
	}
	dst := du.Path
	if n.coll {
		dst = dirPath(dst)
	} else {
		dst = strings.TrimSuffix(dst, "/")
	}
	if dst == p || strings.HasPrefix(dst, p) && n.coll || strings.HasPrefix(p, dirPath(dst)) {
		w.WriteHeader(http.StatusForbidden) // onto itself, a member or an ancestor
		return
	}
	if !s.preconditions(w, r, n) {
		return
	}
	if r.Method == "MOVE" && (!s.subtreeOK(w, r, p) || !s.bindOK(w, r, p)) {
		return
	}
	parent := s.nodes[parentOf(dst)]
	if parent == nil || !parent.coll {
		w.WriteHeader(http.StatusConflict)
		return
	}
	if parent.readOnly || (r.Method == "MOVE" && (s.readOnlyIn(p) || s.nodes[parentOf(p)] != nil && s.nodes[parentOf(p)].readOnly)) ||
		(s.find(dst) != nil && s.readOnlyIn(s.key(dst))) {
		davError(w, http.StatusForbidden, dav("need-privileges"))
		return
	}
	if !s.bindOK(w, r, dst) {
		return
	}
	existed := s.find(dst) != nil
	if existed {
		if r.Header.Get("Overwrite") == "F" {
			w.WriteHeader(http.StatusPreconditionFailed)
			return
		}
		if !s.subtreeOK(w, r, s.key(dst)) {
			return
		}
		s.remove(s.key(dst))
	}
	src := []string{p}
	if n.coll && (r.Method == "MOVE" || r.Header.Get("Depth") != "0") {
		src = s.subtree(p)
	}
	for _, k := range src {
		o := s.nodes[k]
		c := *o
		c.data = append([]byte(nil), o.data...)
		c.dead = map[xml.Name][]byte{}
		for dk, dv := range o.dead {
			c.dead[dk] = dv
		}
		nk := dst + strings.TrimPrefix(k, p)
		s.nodes[nk] = &c
		s.record(nk, false)
		if !c.coll {
			c.etag = `"e` + strconv.FormatInt(s.seq, 10) + `"`
		}
	}
	if r.Method == "MOVE" {
		s.remove(p)
	}
	if existed {
		w.WriteHeader(http.StatusNoContent)
	} else {
		w.WriteHeader(http.StatusCreated)
	}
}
