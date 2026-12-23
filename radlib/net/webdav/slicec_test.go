package webdav

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"git.radon.win/radon/radgo/radlib/net/webdav/internal/davtest"
)

func davClient(t *testing.T, s *davtest.Server, endpoint string, o *Options) *Client {
	t.Helper()
	return newTest(t, endpoint, s.ServeHTTP, nil, o)
}

func TestSyncAgainstFake(t *testing.T) {
	s := davtest.New()
	s.Mkcol("/files/notes/")
	s.Put("/files/notes/a.md", []byte("a"), "text/markdown")
	s.Put("/files/notes/b.md", []byte("b"), "text/markdown")
	c := davClient(t, s, "https://dav.example.com/files/", nil)
	res, err := c.Sync(ctx, "notes/", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Changed) != 2 || len(res.Removed) != 0 || res.Truncated || res.Token == "" || res.Changed[0].ETag == "" {
		t.Fatalf("initial %+v", res)
	}
	if err := c.Delete(ctx, "notes/a.md", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Put(ctx, "notes/c.md", strings.NewReader("c"), nil); err != nil {
		t.Fatal(err)
	}
	res2, err := c.Sync(ctx, "notes/", res.Token, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res2.Changed) != 1 || res2.Changed[0].Path != "/files/notes/c.md" || fmt.Sprint(res2.Removed) != "[/files/notes/a.md]" {
		t.Fatalf("incremental %+v", res2)
	}
	// Truncation: the client calls again until it clears.
	s.Lock()
	s.Faults.SyncLimit = 1
	s.Unlock()
	tok, n, rounds := "", 0, 0
	for {
		r, err := c.Sync(ctx, "notes/", tok, nil)
		if err != nil {
			t.Fatal(err)
		}
		n += len(r.Changed)
		tok = r.Token
		rounds++
		if !r.Truncated {
			break
		}
	}
	if n != 2 || rounds != 3 {
		t.Errorf("truncated sync: %d changes in %d rounds", n, rounds)
	}
	s.Lock()
	s.Faults.ExpireTokens = true
	s.Unlock()
	if _, err := c.Sync(ctx, "notes/", res.Token, nil); !errors.Is(err, ErrSyncTokenInvalid) {
		t.Errorf("expired: %v", err)
	}
	s.Lock()
	s.Faults.ExpireTokens, s.Faults.Gone410 = false, true
	s.Unlock()
	if _, err := c.Sync(ctx, "notes/", res.Token, nil); !errors.Is(err, ErrSyncTokenInvalid) || errors.Is(err, ErrNotFound) {
		t.Errorf("410: %v", err)
	}
	s.Lock()
	s.Faults.Gone410, s.Faults.NoSync = false, true
	s.Unlock()
	if _, err := c.Sync(ctx, "notes/", "", nil); !errors.Is(err, ErrNotDAV) {
		t.Errorf("no sync: %v", err)
	}
}

// RFC 6578 section 3.8, the initial and the truncated answers, hosts
// kept. Source: RFC 6578 (IETF Trust, code components under the
// Simplified BSD License).
const rfc6578Initial = `<?xml version="1.0" encoding="utf-8" ?>
<D:multistatus xmlns:D="DAV:">
  <D:response>
    <D:href>http://webdav.example.com/home/cyrusdaboo/test.doc</D:href>
    <D:propstat><D:prop><D:getetag>"00001-abcd1"</D:getetag><R:bigbox xmlns:R="urn:ns.example.com:boxschema"><R:BoxType>Box type A</R:BoxType></R:bigbox></D:prop>
      <D:status>HTTP/1.1 200 OK</D:status></D:propstat>
    <D:propstat><D:prop><R:author xmlns:R="urn:ns.example.com:boxschema"/></D:prop>
      <D:status>HTTP/1.1 404 Not Found</D:status></D:propstat>
  </D:response>
  <D:response>
    <D:href>http://webdav.example.com/home/cyrusdaboo/vcard.vcf</D:href>
    <D:propstat><D:prop><D:getetag>"00002-abcd1"</D:getetag></D:prop>
      <D:status>HTTP/1.1 200 OK</D:status></D:propstat>
  </D:response>
  <D:response>
    <D:href>http://webdav.example.com/home/cyrusdaboo/old.doc</D:href>
    <D:status>HTTP/1.1 404 Not Found</D:status>
  </D:response>
  <D:response>
    <D:href>http://webdav.example.com/home/cyrusdaboo/</D:href>
    <D:status>HTTP/1.1 507 Insufficient Storage</D:status>
    <D:error><D:number-of-matches-within-limits/></D:error>
  </D:response>
  <D:sync-token>http://example.com/ns/sync/1233</D:sync-token>
</D:multistatus>`

func TestRFC6578(t *testing.T) {
	var s seen
	c := newTest(t, "http://webdav.example.com/home/cyrusdaboo/", multistatus207(rfc6578Initial), &s, nil)
	res, err := c.Sync(ctx, "", "http://example.com/ns/sync/1232", &SyncOptions{Limit: 10, Props: []xml.Name{{Space: NS, Local: "getetag"}}})
	if err != nil {
		t.Fatal(err)
	}
	r, body := s.last()
	want := `<?xml version="1.0" encoding="utf-8"?>` + "\n" + `<D:sync-collection xmlns:D="DAV:"><D:sync-token>http://example.com/ns/sync/1232</D:sync-token><D:sync-level>1</D:sync-level><D:limit><D:nresults>10</D:nresults></D:limit><D:prop><D:getetag/></D:prop></D:sync-collection>`
	if body != want || r.Method != "REPORT" || r.Header.Get("Depth") != "0" {
		t.Errorf("request %s %q\n%s", r.Method, r.Header.Get("Depth"), body)
	}
	if res.Token != "http://example.com/ns/sync/1233" || !res.Truncated || len(res.Changed) != 2 || fmt.Sprint(res.Removed) != "[/home/cyrusdaboo/old.doc]" {
		t.Errorf("%+v", res)
	}
	if res.Changed[0].ETag != `"00001-abcd1"` {
		t.Error(res.Changed[0].ETag)
	}
}

func TestLockAgainstFake(t *testing.T) {
	s := davtest.New()
	s.Put("/files/doc.txt", []byte("v1"), "text/plain")
	c := davClient(t, s, "https://dav.example.com/files/", nil)
	other := davClient(t, s, "https://dav.example.com/files/", nil)
	l, err := c.Lock(ctx, "doc.txt", &LockOptions{Owner: "radgo test <me>", Timeout: 2 * time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if l.Token == "" || l.Path != "/files/doc.txt" || l.Timeout != 2*time.Minute || l.Depth != Depth0 {
		t.Fatalf("%+v", l)
	}
	if _, err := other.Put(ctx, "doc.txt", strings.NewReader("x"), nil); !errors.Is(err, ErrLocked) {
		t.Errorf("unlocked write: %v", err)
	}
	if _, err := c.Put(ctx, "doc.txt", strings.NewReader("v2"), &PutOptions{Cond: Conditions{LockToken: l.Token}}); err != nil {
		t.Errorf("write with token: %v", err)
	}
	l.Timeout = 5 * time.Minute
	if err := c.RefreshLock(ctx, l); err != nil || l.Timeout != 5*time.Minute {
		t.Errorf("refresh %v %v", err, l.Timeout)
	}
	bad := *l
	bad.Token = "urn:uuid:nope"
	if err := c.RefreshLock(ctx, &bad); !errors.Is(err, ErrPreconditionFailed) {
		t.Errorf("refresh with a wrong token: %v", err)
	}
	if err := c.Unlock(ctx, l); err != nil {
		t.Fatal(err)
	}
	if _, err := other.Put(ctx, "doc.txt", strings.NewReader("x"), nil); err != nil {
		t.Errorf("after unlock: %v", err)
	}
	dl, err := c.Lock(ctx, "/files/", &LockOptions{Depth: DepthInfinity})
	if err != nil || dl.Depth != DepthInfinity {
		t.Fatalf("depth infinity %v %+v", err, dl)
	}
	if err := other.Mkdir(ctx, "sub/"); !errors.Is(err, ErrLocked) {
		t.Errorf("mkcol in locked dir: %v", err)
	}
}

// RFC 4918 section 9.10.7, the LOCK answer.
const rfc4918Lock = `<?xml version="1.0" encoding="utf-8" ?>
<D:prop xmlns:D="DAV:">
  <D:lockdiscovery>
    <D:activelock>
      <D:locktype><D:write/></D:locktype>
      <D:lockscope><D:exclusive/></D:lockscope>
      <D:depth>infinity</D:depth>
      <D:owner><D:href>http://example.org/~ejw/contact.html</D:href></D:owner>
      <D:timeout>Second-604800</D:timeout>
      <D:locktoken><D:href>urn:uuid:e71d4fae-5dec-22d6-fea5-00a0c91e6be4</D:href></D:locktoken>
      <D:lockroot><D:href>http://example.com/workspace/webdav/proposal.doc</D:href></D:lockroot>
    </D:activelock>
  </D:lockdiscovery>
</D:prop>`

func TestRFC4918Lock(t *testing.T) {
	var s seen
	c := newTest(t, "http://example.com/workspace/webdav/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Lock-Token", "<urn:uuid:e71d4fae-5dec-22d6-fea5-00a0c91e6be4>")
		io.WriteString(w, rfc4918Lock)
	}, &s, nil)
	l, err := c.Lock(ctx, "proposal.doc", &LockOptions{Owner: "ejw", Depth: DepthInfinity, Timeout: -1})
	if err != nil {
		t.Fatal(err)
	}
	r, body := s.last()
	if r.Header.Get("Timeout") != "Infinite" || r.Header.Get("Depth") != "infinity" || !strings.Contains(body, "<D:owner>ejw</D:owner>") || !strings.Contains(body, "<D:exclusive/>") {
		t.Errorf("request %v %s", r.Header, body)
	}
	if l.Token != "urn:uuid:e71d4fae-5dec-22d6-fea5-00a0c91e6be4" || l.Timeout != 604800*time.Second || l.Depth != DepthInfinity {
		t.Errorf("%+v", l)
	}
}

// A lock whose answer body is broken keeps the token from the header.
func TestLockBadBody(t *testing.T) {
	for _, hdr := range []string{"<urn:uuid:1>", ""} {
		c := newTest(t, "https://dav.example.com/", func(w http.ResponseWriter, r *http.Request) {
			if hdr != "" {
				w.Header().Set("Lock-Token", hdr)
			}
			io.WriteString(w, "<D:prop xmlns:D=\"DAV:\"><D:lockdiscovery>")
		}, nil, nil)
		l, err := c.Lock(ctx, "a", nil)
		if hdr == "" {
			if err == nil {
				t.Errorf("no token: %+v", l)
			}
			continue
		}
		if err != nil || l.Token != "urn:uuid:1" || l.Timeout != 0 || l.Path != "/a" {
			t.Errorf("%+v %v", l, err)
		}
	}
}

func TestQuotaAndPrincipal(t *testing.T) {
	s := davtest.New()
	s.Put("/files/a", []byte("12345"), "")
	c := davClient(t, s, "https://dav.example.com/", nil)
	used, avail, err := c.Quota(ctx, "/files/")
	if err != nil || used != 5 || avail != 1<<30 {
		t.Errorf("quota %d %d %v", used, avail, err)
	}
	p, err := c.CurrentUserPrincipal(ctx)
	if err != nil || p != "/principals/me/" {
		t.Errorf("principal %q %v", p, err)
	}
}

type fakeResolver struct {
	srv map[string][]*net.SRV
	txt map[string][]string
}

func (f *fakeResolver) LookupSRV(_ context.Context, service, proto, name string) (string, []*net.SRV, error) {
	if r, ok := f.srv["_"+service+"._"+proto+"."+name]; ok {
		return "", r, nil
	}
	return "", nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

func (f *fakeResolver) LookupTXT(_ context.Context, name string) ([]string, error) {
	return f.txt[name], nil
}

func TestDiscoverService(t *testing.T) {
	s := davtest.New()
	s.User, s.Password = "me", "pw"
	var hits seen
	hc := fakeClient(s.ServeHTTP, &hits)
	res := &fakeResolver{
		srv: map[string][]*net.SRV{"_caldavs._tcp.example.com": {{Target: "dav.example.com.", Port: 443}}},
		txt: map[string][]string{"_caldavs._tcp.example.com": {"path=/principals/"}},
	}
	opt := &Options{Client: hc, Username: "me", Password: "pw", resolver: res}
	c, err := DiscoverService(ctx, "caldav", "me@example.com", opt)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Endpoint().String(); got != "https://dav.example.com/principals/" {
		t.Errorf("SRV endpoint %s", got)
	}
	// A cross-site SRV target is skipped; the well-known URL is used.
	res.srv["_caldavs._tcp.example.com"][0].Target = "evil.example.net."
	hits = seen{}
	c, err = DiscoverService(ctx, "caldav", "me@example.com", opt)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Endpoint().String(); got != "https://example.com/" {
		t.Errorf("well-known endpoint %s", got)
	}
	for _, r := range hits.reqs {
		if r.URL.Host == "evil.example.net" {
			t.Error("contacted the cross-site SRV target")
		}
	}
	if _, err := DiscoverService(ctx, "imap", "x", nil); err == nil {
		t.Error("unknown service accepted")
	}
	// A well-known redirect to another site is refused.
	s.Lock()
	s.Faults.Redirect = map[string]string{"/.well-known/carddav": "https://other.example.org/"}
	s.Unlock()
	if _, err := DiscoverService(ctx, "carddav", "https://example.com/.well-known/carddav", opt); err == nil {
		t.Error("cross-site redirect accepted")
	}
	// With LimitAuthToEndpoint so is one out of the start URL's path, whether
	// or not the server wants a password there. The error is not
	// ErrUnauthorized: the password may be right.
	for _, user := range []string{"me", ""} {
		s.Lock()
		s.User = user
		s.Faults.Redirect = map[string]string{"/.well-known/carddav": "/principals/"}
		s.Unlock()
		for _, limit := range []bool{false, true} {
			opt.LimitAuthToEndpoint = limit
			c, err := DiscoverService(ctx, "carddav", "https://example.com/.well-known/carddav", opt)
			if limit != (err != nil) || errors.Is(err, ErrUnauthorized) {
				t.Errorf("user %q, limit %v: %v, %v", user, limit, c, err)
			}
		}
	}
	s.Lock()
	s.User = "me"
	s.Unlock()
	for _, host := range []string{"example.com", "bücher.example"} {
		if _, err := DiscoverService(ctx, "carddav", "https://"+host+"/principals/", opt); err != nil {
			t.Error(err)
		}
	}
	// A RoundTripper that leaves Response.Request nil.
	opt.Client = &http.Client{Transport: rtFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 401, Header: http.Header{}, Body: http.NoBody}, nil
	})}
	if _, err := DiscoverService(ctx, "carddav", "https://example.com/", opt); !errors.Is(err, ErrUnauthorized) {
		t.Errorf("no Response.Request: %v", err)
	}
}

func TestFS(t *testing.T) {
	s := davtest.New()
	s.Put("/files/root/a.txt", []byte("hello, world"), "text/plain")
	s.Put("/files/root/dir/b b.txt", []byte(strings.Repeat("b", 3000)), "text/plain")
	s.Mkcol("/files/root/empty/")
	var zbuf bytes.Buffer
	zw := zip.NewWriter(&zbuf)
	w, _ := zw.Create("inside.txt")
	io.WriteString(w, "zipped")
	zw.Close()
	s.Put("/files/root/z.zip", zbuf.Bytes(), "application/zip")
	c := davClient(t, s, "https://dav.example.com/files/", nil)
	fsys := c.FS("root")
	defer fsys.Close()
	if err := fstest.TestFS(fsys, "a.txt", "dir/b b.txt", "empty", "z.zip"); err != nil {
		t.Fatal(err)
	}
	f, err := fsys.Open("z.zip")
	if err != nil {
		t.Fatal(err)
	}
	st, _ := f.Stat()
	zr, err := zip.NewReader(f.(io.ReaderAt), st.Size())
	if err != nil {
		t.Fatal(err)
	}
	rc, _ := zr.File[0].Open()
	b, _ := io.ReadAll(rc)
	if string(b) != "zipped" {
		t.Errorf("zip member %q", b)
	}
	// A file that changes mid-read fails instead of mixing versions.
	s.Put("/files/root/z.zip", []byte("changed"), "")
	if _, err := f.(io.ReaderAt).ReadAt(make([]byte, 4), 2); !errors.Is(err, ErrPreconditionFailed) {
		t.Errorf("changed file: %v", err)
	}
	f.Close()
	sub, _ := fsys.Sub("dir")
	if b, err := fs.ReadFile(sub, "b b.txt"); err != nil || len(b) != 3000 {
		t.Errorf("sub %d %v", len(b), err)
	}
	if _, err := fsys.Open("missing"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing: %v", err)
	}
	if _, err := fsys.Open("../x"); !errors.Is(err, fs.ErrInvalid) {
		t.Errorf("invalid: %v", err)
	}
	// Without Range support, Seek and ReadAt still work.
	s.Lock()
	s.Faults.NoRange = true
	s.Unlock()
	f, _ = fsys.Open("a.txt")
	buf := make([]byte, 5)
	if n, err := f.(io.ReaderAt).ReadAt(buf, 7); err != nil || string(buf[:n]) != "world" {
		t.Errorf("no-range ReadAt %q %v", buf[:n], err)
	}
	f.Close()
	fsys.Close()
	if _, err := fsys.Stat("a.txt"); !errors.Is(err, fs.ErrClosed) {
		t.Errorf("after Close: %v", err)
	}
}

func TestFSTimeout(t *testing.T) {
	block := make(chan struct{})
	defer close(block)
	c := newTest(t, "https://dav.example.com/", func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-block:
		case <-r.Context().Done():
		}
	}, nil, &Options{FSTimeout: 50 * time.Millisecond})
	start := time.Now()
	if _, err := c.FS("").Stat("x"); err == nil || time.Since(start) > 5*time.Second {
		t.Errorf("timeout: %v after %v", err, time.Since(start))
	}
}

func TestFSShortBody(t *testing.T) {
	c := newTest(t, "https://dav.example.com/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "PROPFIND" {
			multistatus207(`<D:multistatus xmlns:D="DAV:"><D:response><D:href>/f</D:href><D:propstat><D:prop><D:resourcetype/><D:getcontentlength>100</D:getcontentlength><D:getetag>"1"</D:getetag></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response></D:multistatus>`)(w, r)
			return
		}
		if r.Header.Get("Range") != "" {
			w.Header().Set("Content-Range", "bytes 0-49/100")
			w.WriteHeader(206)
		}
		io.WriteString(w, "only ten b")
	}, nil, nil)
	f, err := c.FS("").Open("f")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if n, err := f.(io.ReaderAt).ReadAt(make([]byte, 50), 0); n != 10 || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("ReadAt %d %v", n, err)
	}
	if b, err := io.ReadAll(f); len(b) != 10 || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("Read %d %v", len(b), err)
	}
}

// An empty root is the endpoint, not the server root.
func TestFSEndpointRoot(t *testing.T) {
	s := davtest.New()
	s.Put("/files/a.txt", []byte("endpoint"), "text/plain")
	s.Put("/a.txt", []byte("server root"), "text/plain")
	c := davClient(t, s, "https://dav.example.com/files/", nil)
	fsys := c.FS("")
	defer fsys.Close()
	b, err := fs.ReadFile(fsys, "a.txt")
	if err != nil || string(b) != "endpoint" {
		t.Fatalf("ReadFile = %q, %v", b, err)
	}
	if err := fstest.TestFS(fsys, "a.txt"); err != nil {
		t.Fatal(err)
	}
}

// Members whose names hold control characters are left out of ReadDir.
func TestFSControlNames(t *testing.T) {
	s := davtest.New()
	s.Put("/files/ok.txt", []byte("1"), "text/plain")
	s.Put("/files/\x1b]0;x\a", []byte("2"), "text/plain")
	s.Put("/files/\u0085", []byte("3"), "text/plain")
	s.Put("/files/txt.\u202eexe", []byte("4"), "text/plain")
	s.Put("/files/a\u00a0b", []byte("5"), "text/plain")
	s.Put("/files/x\u2028y", []byte("6"), "text/plain")
	c := davClient(t, s, "https://dav.example.com/files/", nil)
	fsys := c.FS("")
	defer fsys.Close()
	es, err := fs.ReadDir(fsys, ".")
	if err != nil || len(es) != 2 || es[0].Name() != "a\u00a0b" || es[1].Name() != "ok.txt" {
		t.Fatalf("%v %v", es, err)
	}
}

// A server that leaves the status line out of a propstat still reports
// its quota; one that says 404 does not.
func TestQuotaStatus(t *testing.T) {
	for _, tc := range []struct {
		status string
		want   int64
	}{{"", 7}, {"<D:status>HTTP/1.1 200 OK</D:status>", 7}, {"<D:status>HTTP/1.1 404 Not Found</D:status>", -1}} {
		c := newTest(t, "https://dav.example.com/", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(207)
			io.WriteString(w, `<D:multistatus xmlns:D="DAV:"><D:response><D:href>/a/</D:href><D:propstat><D:prop>`+
				`<D:quota-used-bytes>7</D:quota-used-bytes><D:quota-available-bytes>7</D:quota-available-bytes></D:prop>`+tc.status+`</D:propstat></D:response></D:multistatus>`)
		}, nil, nil)
		used, avail, err := c.Quota(ctx, "/a/")
		if err != nil || used != tc.want || avail != tc.want {
			t.Errorf("status %q: quota %d %d %v, want %d", tc.status, used, avail, err, tc.want)
		}
	}
}
